package gateway

import (
	"context"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

var (
	errNotFound  = errors.New("资源不存在")
	errForbidden = errors.New("客户端未授权访问该资源")
	errInput     = errors.New("输入无效")
	errBusy      = errors.New("诊断任务已满，请稍后重试")
	errInternal  = errors.New("网关操作失败")
)

type DeviceConfig struct {
	Device
	Host            string `json:"host"`
	Port            int    `json:"port"`
	User            string `json:"user"`
	Note            string `json:"note"`
	Fingerprint     string `json:"fingerprint"`
	RequireApproval bool   `json:"require_approval"`
	Enabled         bool   `json:"enabled"`
}

type Secret struct {
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

type DeviceInput struct {
	DeviceConfig
	Secret *Secret `json:"secret,omitempty"`
}

type ClientConfig struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Devices  []string `json:"devices"`
	Enabled  bool     `json:"enabled"`
	Created  string   `json:"created"`
	LastUsed string   `json:"last_used,omitempty"`
}

type ClientView struct {
	ClientConfig
	Authorization Authorization `json:"authorization"`
}

type Audit struct {
	Time         string `json:"time"`
	Event        string `json:"event"`
	Client       string `json:"client,omitempty"`
	Device       string `json:"device,omitempty"`
	Command      string `json:"command,omitempty"`
	Result       string `json:"result,omitempty"`
	TaskID       string `json:"task_id,omitempty"`
	Milliseconds int64  `json:"milliseconds,omitempty"`
}

type grant struct {
	ctx      context.Context
	deadline time.Time
	cancel   context.CancelFunc
	devices  []string
	revoked  bool
	approved map[diagnosticApproval]bool
}

type Core struct {
	db               *sql.DB
	lock             *os.File
	vault            cipher.AEAD
	mu               sync.Mutex
	grants           map[string]*grant
	pending          map[string]*pendingDiagnostic
	approvalChanged  chan struct{}
	approvalRevision uint64
	approvalWait     time.Duration
	active           sync.WaitGroup
	slots            chan struct{}
	closed           bool
}

func OpenWithKeyFile(dir, keyFile string) (*Core, error) {
	key, err := keyFromFile(keyFile)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return Open(dir, key)
}

func Open(dir string, key []byte) (*Core, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	vault, err := vaultCipher(key)
	if err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "gateway.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	release := true
	defer func() {
		if release {
			_ = lock.Close()
		}
	}()
	if err := lockFile(lock); err != nil {
		return nil, errors.New("gateway data directory is already in use or cannot be locked")
	}
	databasePath := filepath.Join(dir, "gateway.db")
	file, err := os.OpenFile(databasePath, os.O_CREATE|os.O_RDONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	core := &Core{db: db, lock: lock, vault: vault, grants: map[string]*grant{}, pending: map[string]*pendingDiagnostic{}, slots: make(chan struct{}, 5)}
	if err := core.init(); err != nil {
		_ = db.Close()
		return nil, err
	}
	release = false
	return core, nil
}

func (c *Core) init() error {
	if _, err := c.db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		return err
	}
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 2 {
		return errors.New("database schema requires a newer gateway")
	}
	if version == 0 {
		_, err := tx.Exec(
			"CREATE TABLE settings (key TEXT PRIMARY KEY, value BLOB NOT NULL);" +
				"CREATE TABLE devices (alias TEXT PRIMARY KEY, config TEXT NOT NULL, secret BLOB NOT NULL);" +
				"CREATE TABLE clients (id TEXT PRIMARY KEY, digest BLOB NOT NULL UNIQUE, config TEXT NOT NULL, last_used TEXT NOT NULL DEFAULT '');" +
				"CREATE TABLE tasks (id TEXT PRIMARY KEY, client TEXT NOT NULL, ts INTEGER NOT NULL, result TEXT NOT NULL);" +
				"CREATE INDEX task_age ON tasks(ts);" +
				"CREATE TABLE audit (ts INTEGER NOT NULL, payload TEXT NOT NULL);" +
				"CREATE INDEX audit_age ON audit(ts);" +
				"PRAGMA user_version=1;",
		)
		if err != nil {
			return err
		}
		aad := []byte("asg:v1:vault-check")
		if _, err := tx.Exec("INSERT INTO settings VALUES ('vault-check', ?)", c.vault.Seal(nil, nil, aad, aad)); err != nil {
			return err
		}
	}
	var check []byte
	if err := tx.QueryRow("SELECT value FROM settings WHERE key='vault-check'").Scan(&check); err != nil {
		return err
	}
	if _, err := c.vault.Open(nil, nil, check, []byte("asg:v1:vault-check")); err != nil {
		return errors.New("vault key does not match the database")
	}
	if version < 2 {
		if _, err := tx.Exec("ALTER TABLE clients ADD COLUMN token_cipher BLOB; PRAGMA user_version=2;"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("UPDATE tasks SET result=json_set(result,'$.status',CASE json_extract(result,'$.status') WHEN 'RUNNING' THEN 'UNKNOWN' ELSE 'EXPIRED' END) WHERE json_extract(result,'$.status') IN ('RUNNING','PENDING_APPROVAL')"); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *Core) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.approvalsChanged()
	for id := range c.grants {
		c.revoke(id)
	}
	c.mu.Unlock()
	c.active.Wait()
	return errors.Join(c.db.Close(), c.lock.Close())
}

func (c *Core) record(tx interface {
	Exec(string, ...any) (sql.Result, error)
}, item Audit) error {
	now := time.Now()
	item.Time = now.UTC().Format(time.RFC3339Nano)
	payload, err := json.Marshal(item)
	if err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO audit VALUES (?, ?)", now.Unix(), payload); err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, -30).Unix()
	if _, err := tx.Exec("DELETE FROM audit WHERE ts < ?", cutoff); err != nil {
		return err
	}
	_, err = tx.Exec("DELETE FROM tasks WHERE (ts < ? OR rowid <= (SELECT COALESCE(MAX(rowid),0)-500 FROM tasks)) AND json_extract(result,'$.status') NOT IN ('RUNNING','PENDING_APPROVAL')", cutoff)
	return err
}

func (c *Core) change(event Audit, apply func(*sql.Tx) error) error {
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := apply(tx); err != nil {
		return err
	}
	if err := c.record(tx, event); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *Core) loadDevice(alias string) (DeviceConfig, []byte, error) {
	var config DeviceConfig
	var raw, secret []byte
	err := c.db.QueryRow("SELECT config, secret FROM devices WHERE alias=?", alias).Scan(&raw, &secret)
	if errors.Is(err, sql.ErrNoRows) {
		return config, nil, errNotFound
	}
	if err == nil {
		err = json.Unmarshal(raw, &config)
	}
	return config, secret, err
}

func (c *Core) loadClients() ([]ClientConfig, error) {
	rows, err := c.db.Query("SELECT config, last_used FROM clients ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ClientConfig{}
	for rows.Next() {
		var item ClientConfig
		var raw []byte
		var last string
		if err := rows.Scan(&raw, &last); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		item.LastUsed = last
		items = append(items, item)
	}
	return items, rows.Err()
}

func listJSON[T any](db *sql.DB, query string, args ...any) ([]T, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []T{}
	for rows.Next() {
		var raw []byte
		var item T
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type identityKey struct{}
type identity struct{ digest [32]byte }

func (c *Core) client(ctx context.Context) (ClientConfig, error) {
	identity, ok := ctx.Value(identityKey{}).(identity)
	if !ok || c.closed {
		return ClientConfig{}, errForbidden
	}
	return c.findClient("SELECT config FROM clients WHERE digest=?", identity.digest[:])
}

func (c *Core) findClient(query string, param any) (ClientConfig, error) {
	var config ClientConfig
	var raw []byte
	err := c.db.QueryRow(query, param).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return config, errNotFound
	}
	if err == nil {
		err = json.Unmarshal(raw, &config)
	}
	return config, err
}

func (c *Core) authenticate(ctx context.Context, token string) (context.Context, bool) {
	if !ValidToken(token) {
		return ctx, false
	}
	digest := sha256.Sum256([]byte(token))
	ctx = context.WithValue(ctx, identityKey{}, identity{digest: digest})
	c.mu.Lock()
	defer c.mu.Unlock()
	client, err := c.client(ctx)
	if err != nil || !client.Enabled {
		return ctx, false
	}
	_, err = c.db.Exec("UPDATE clients SET last_used=? WHERE id=?", time.Now().UTC().Format(time.RFC3339), client.ID)
	return ctx, err == nil
}

func (c *Core) List(ctx context.Context) (Devices, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	client, err := c.client(ctx)
	if err != nil || !client.Enabled {
		return Devices{}, errForbidden
	}
	items, err := listJSON[DeviceConfig](c.db, "SELECT config FROM devices ORDER BY alias")
	if err != nil {
		return Devices{}, errInternal
	}
	visible := Devices{Servers: []Device{}}
	for _, item := range items {
		if item.Enabled && slices.Contains(client.Devices, item.Alias) {
			visible.Servers = append(visible.Servers, item.Device)
		}
	}
	return visible, nil
}

func (c *Core) authorization(id string) Authorization {
	result := Authorization{Status: "LOCKED", Devices: []string{}}
	window := c.grants[id]
	if window == nil {
		return result
	}
	if window.revoked {
		result.Status = "REVOKED"
		return result
	}
	remaining := time.Until(window.deadline)
	if remaining <= 0 {
		result.Status = "EXPIRED"
		return result
	}
	result.Status = "AUTHORIZED"
	result.RemainingSeconds = int((remaining + time.Second - 1) / time.Second)
	result.Devices = slices.Clone(window.devices)
	return result
}

func (c *Core) Status(ctx context.Context) (Authorization, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	client, err := c.client(ctx)
	if err != nil || !client.Enabled {
		return Authorization{}, errForbidden
	}
	return c.authorization(client.ID), nil
}

func (c *Core) revoke(id string) {
	if window := c.grants[id]; window != nil {
		window.revoked = true
		window.cancel()
	}
}

func (c *Core) revokeDevice(alias string) {
	for id, window := range c.grants {
		if slices.Contains(window.devices, alias) {
			c.revoke(id)
		}
	}
}

func vaultAAD(alias string) []byte {
	return fmt.Appendf(nil, "asg:v1:device:%s", alias)
}
