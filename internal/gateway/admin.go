package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var identifier = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,47}$")

type adminState struct {
	Version   string         `json:"version"`
	Devices   []DeviceConfig `json:"devices"`
	Clients   []ClientView   `json:"clients"`
	Audit     []Audit        `json:"audit"`
	Approvals []ApprovalView `json:"approvals"`
}

type clientInput struct {
	Name    string   `json:"name"`
	Devices []string `json:"devices"`
	Enabled bool     `json:"enabled"`
}

type grantInput struct {
	Minutes int      `json:"minutes"`
	Devices []string `json:"devices"`
}

func (c *Core) admin() http.Handler {
	mux := http.NewServeMux()
	route(mux, "GET /admin/v1/state", func(_ *http.Request) (adminState, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		devices, err := listJSON[DeviceConfig](c.db, "SELECT config FROM devices ORDER BY alias")
		if err != nil {
			return adminState{}, err
		}
		clients, err := c.loadClients()
		if err != nil {
			return adminState{}, err
		}
		views := []ClientView{}
		for _, entry := range clients {
			views = append(views, ClientView{entry, c.authorization(entry.ID)})
		}
		audit, err := listJSON[Audit](c.db, "SELECT payload FROM audit WHERE ts >= ? ORDER BY rowid DESC LIMIT 250", time.Now().AddDate(0, 0, -30).Unix())
		return adminState{Version, devices, views, audit, c.approvals()}, err
	})
	route(mux, "POST /admin/v1/host-key", func(r *http.Request) (map[string]string, error) {
		input, err := requestJSON[DeviceConfig](r)
		if err != nil {
			return nil, err
		}
		if !validAddress(input.Host, input.Port) {
			return nil, errInput
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		fingerprint, err := probeHost(ctx, input.Host, input.Port)
		return map[string]string{"fingerprint": fingerprint}, err
	})
	route(mux, "PUT /admin/v1/devices/{alias}", func(r *http.Request) (DeviceConfig, error) {
		input, err := requestJSON[DeviceInput](r)
		if err != nil {
			return DeviceConfig{}, err
		}
		input.Alias = r.PathValue("alias")
		return c.saveDevice(input)
	})
	route(mux, "DELETE /admin/v1/devices/{alias}", func(r *http.Request) (bool, error) {
		alias := r.PathValue("alias")
		c.mu.Lock()
		defer c.mu.Unlock()
		clients, err := c.loadClients()
		if err != nil {
			return false, err
		}
		err = c.change(Audit{Event: "DEVICE_DELETE", Device: alias}, func(tx *sql.Tx) error {
			for _, client := range clients {
				if !slices.Contains(client.Devices, alias) {
					continue
				}
				client.Devices = slices.DeleteFunc(client.Devices, func(value string) bool { return value == alias })
				client.LastUsed = ""
				raw, err := json.Marshal(client)
				if err != nil {
					return err
				}
				if _, err := tx.Exec("UPDATE clients SET config=? WHERE id=?", raw, client.ID); err != nil {
					return err
				}
			}
			result, err := tx.Exec("DELETE FROM devices WHERE alias=?", alias)
			return requiredChange(result, err)
		})
		if err == nil {
			c.revokeDevice(alias)
		}
		return err == nil, err
	})
	route(mux, "POST /admin/v1/devices/{alias}/test", func(r *http.Request) (bool, error) {
		c.mu.Lock()
		device, encrypted, err := c.loadDevice(r.PathValue("alias"))
		c.mu.Unlock()
		if err != nil {
			return false, err
		}
		secret, err := c.decrypt(device.Alias, encrypted)
		if err != nil {
			return false, err
		}
		return c.testDevice(r.Context(), device, secret, "DEVICE_TEST")
	})
	route(mux, "POST /admin/v1/device-test", func(r *http.Request) (bool, error) {
		input, err := requestJSON[DeviceInput](r)
		if err != nil {
			return false, err
		}
		device := input.DeviceConfig
		if device.Port == 0 {
			device.Port = 22
		}
		if !validDeviceConnection(device) {
			return false, errInput
		}
		var secret Secret
		if input.Secret != nil {
			secret = *input.Secret
			if _, err := sshAuth(secret); err != nil {
				return false, invalidDeviceSecret()
			}
		} else {
			c.mu.Lock()
			saved, encrypted, err := c.loadDevice(device.Alias)
			c.mu.Unlock()
			if errors.Is(err, errNotFound) || (err == nil && !sameDeviceConnection(saved, device)) {
				return false, replacementSecretRequired()
			}
			if err != nil {
				return false, err
			}
			secret, err = c.decrypt(device.Alias, encrypted)
			if err != nil {
				return false, err
			}
		}
		return c.testDevice(r.Context(), device, secret, "DEVICE_TEST_DRAFT")
	})
	route(mux, "POST /admin/v1/clients", func(r *http.Request) (map[string]any, error) {
		input, err := requestJSON[clientInput](r)
		if err != nil {
			return nil, err
		}
		client, token, err := c.saveClient("", input)
		return map[string]any{"client": client, "token": token}, err
	})
	route(mux, "PUT /admin/v1/clients/{id}", func(r *http.Request) (ClientConfig, error) {
		input, err := requestJSON[clientInput](r)
		if err != nil {
			return ClientConfig{}, err
		}
		client, _, err := c.saveClient(r.PathValue("id"), input)
		return client, err
	})
	route(mux, "POST /admin/v1/clients/{id}/rotate", func(r *http.Request) (map[string]string, error) {
		id := r.PathValue("id")
		token := GenerateToken()
		digest := sha256.Sum256([]byte(token))
		c.mu.Lock()
		defer c.mu.Unlock()
		err := c.change(Audit{Event: "TOKEN_ROTATE", Client: id}, func(tx *sql.Tx) error {
			result, err := tx.Exec("UPDATE clients SET digest=?, token_cipher=? WHERE id=?", digest[:], c.sealClientToken(id, token), id)
			return requiredChange(result, err)
		})
		if err == nil {
			c.revoke(id)
		}
		return map[string]string{"token": token}, err
	})
	route(mux, "POST /admin/v1/clients/{id}/token", func(r *http.Request) (map[string]string, error) {
		id := r.PathValue("id")
		c.mu.Lock()
		defer c.mu.Unlock()
		var encrypted []byte
		err := c.db.QueryRow("SELECT token_cipher FROM clients WHERE id=?", id).Scan(&encrypted)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errNotFound
		}
		if err != nil || len(encrypted) == 0 {
			return map[string]string{"token": ""}, err
		}
		raw, err := c.vault.Open(nil, nil, encrypted, clientTokenAAD(id))
		if err != nil {
			return nil, errInternal
		}
		defer clear(raw)
		if err := c.record(c.db, Audit{Event: "TOKEN_VIEW", Client: id}); err != nil {
			return nil, err
		}
		return map[string]string{"token": string(raw)}, nil
	})
	route(mux, "PUT /admin/v1/clients/{id}/token", func(r *http.Request) (map[string]string, error) {
		input, err := requestJSON[struct {
			Token string `json:"token"`
		}](r)
		if err != nil {
			return nil, err
		}
		if !ValidToken(input.Token) {
			return nil, errInput
		}
		id := r.PathValue("id")
		digest := sha256.Sum256([]byte(input.Token))
		c.mu.Lock()
		defer c.mu.Unlock()
		err = c.change(Audit{Event: "TOKEN_RESTORE", Client: id}, func(tx *sql.Tx) error {
			result, err := tx.Exec("UPDATE clients SET token_cipher=? WHERE id=? AND digest=?",
				c.sealClientToken(id, input.Token), id, digest[:])
			err = requiredChange(result, err)
			if errors.Is(err, errNotFound) {
				return errors.Join(errInput, errors.New("Token 与该客户端当前配置不匹配。"))
			}
			return err
		})
		return map[string]string{"token": input.Token}, err
	})
	route(mux, "DELETE /admin/v1/clients/{id}", func(r *http.Request) (bool, error) {
		id := r.PathValue("id")
		c.mu.Lock()
		defer c.mu.Unlock()
		err := c.change(Audit{Event: "CLIENT_DELETE", Client: id}, func(tx *sql.Tx) error {
			result, err := tx.Exec("DELETE FROM clients WHERE id=?", id)
			return requiredChange(result, err)
		})
		if err == nil {
			c.revoke(id)
			delete(c.grants, id)
		}
		return err == nil, err
	})
	route(mux, "PUT /admin/v1/grants/{id}", func(r *http.Request) (Authorization, error) {
		input, err := requestJSON[grantInput](r)
		if err != nil {
			return Authorization{}, err
		}
		return c.authorize(r.PathValue("id"), input)
	})
	route(mux, "DELETE /admin/v1/grants/{id}", func(r *http.Request) (Authorization, error) {
		id := r.PathValue("id")
		c.mu.Lock()
		defer c.mu.Unlock()
		if _, err := c.findClient("SELECT config FROM clients WHERE id=?", id); err != nil {
			return Authorization{}, err
		}
		c.revoke(id)
		return c.authorization(id), c.record(c.db, Audit{Event: "REVOKE", Client: id})
	})
	route(mux, "POST /admin/v1/approvals/{id}", func(r *http.Request) (TaskResult, error) {
		input, err := requestJSON[struct {
			Decision string `json:"decision"`
		}](r)
		if err != nil || (input.Decision != "approve" && input.Decision != "deny") {
			return TaskResult{}, errInput
		}
		return c.decide(r.PathValue("id"), input.Decision == "approve")
	})
	route(mux, "GET /admin/v1/approval-events", func(r *http.Request) (ApprovalSnapshot, error) {
		revision, err := strconv.ParseUint(r.URL.Query().Get("revision"), 10, 64)
		if err != nil {
			return ApprovalSnapshot{}, errInput
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		return c.WaitApprovals(ctx, revision), nil
	})
	route(mux, "GET /admin/v1/tasks/{id}", func(r *http.Request) (TaskResult, error) {
		var result TaskResult
		var raw []byte
		err := c.db.QueryRow("SELECT result FROM tasks WHERE id=? AND ts>=?", r.PathValue("id"),
			time.Now().AddDate(0, 0, -30).Unix()).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return result, errNotFound
		}
		if err == nil {
			err = json.Unmarshal(raw, &result)
		}
		return result, err
	})
	return mux
}

func adminOnly(actualToken string, next http.Handler) http.Handler {
	expected := sha256.Sum256([]byte(actualToken))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Host != r.Host || (u.Scheme != "https" && u.Scheme != "http") {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		actual := sha256.Sum256([]byte(token))
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") ||
			subtle.ConstantTimeCompare(expected[:], actual[:]) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 96<<10)
		next.ServeHTTP(w, r)
	})
}

func requestJSON[T any](r *http.Request) (T, error) {
	var payload T
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&payload) != nil || d.Decode(new(any)) != io.EOF {
		return payload, errInput
	}
	return payload, nil
}

func route[T any](mux *http.ServeMux, pattern string, action func(*http.Request) (T, error)) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		success, err := action(r)
		w.Header().Set("Content-Type", "application/json")
		if err == nil {
			_ = json.NewEncoder(w).Encode(success)
			return
		}
		status := http.StatusInternalServerError
		message := errInternal.Error()
		switch {
		case errors.Is(err, errInput):
			status, message = http.StatusBadRequest, err.Error()
		case errors.Is(err, errNotFound):
			status, message = http.StatusNotFound, errNotFound.Error()
		case errors.Is(err, errForbidden):
			status, message = http.StatusForbidden, errForbidden.Error()
		case errors.Is(err, errBusy):
			status, message = http.StatusTooManyRequests, errBusy.Error()
		case errors.Is(err, errSSH):
			status, message = http.StatusBadGateway, err.Error()
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
	})
}

func requiredChange(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return errNotFound
	}
	return err
}

func (c *Core) testDevice(ctx context.Context, device DeviceConfig, secret Secret, event string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	err := testSSH(ctx, device, secret)
	status := "SUCCESS"
	if err != nil {
		status = "FAILED"
	}
	if auditErr := c.record(c.db, Audit{Event: event, Device: device.Alias, Result: status}); auditErr != nil {
		return false, auditErr
	}
	return err == nil, err
}

func validDeviceConnection(device DeviceConfig) bool {
	return identifier.MatchString(device.Alias) && len(device.User) > 0 && len(device.User) <= 80 &&
		validAddress(device.Host, device.Port) && validFingerprint(device.Fingerprint)
}

func sameDeviceConnection(a, b DeviceConfig) bool {
	return a.Host == b.Host && a.Port == b.Port && a.User == b.User && a.Fingerprint == b.Fingerprint
}

func replacementSecretRequired() error {
	return errors.Join(errInput, errors.New("新增设备或更改连接信息时，请重新提供凭据。"))
}

func invalidDeviceSecret() error {
	return errors.Join(errInput, errors.New("请填写密码，或填写有效的私钥及其口令。"))
}

func (c *Core) saveDevice(input DeviceInput) (DeviceConfig, error) {
	config := input.DeviceConfig
	if config.Port == 0 {
		config.Port = 22
	}
	if !validDeviceConnection(config) || len(config.Name) == 0 || len(config.Name) > 120 || len(config.Note) > 512 ||
		!slices.Contains([]string{"linux", "dsm", "openwrt", "wsl", "windows"}, config.Platform) {
		return DeviceConfig{}, errInput
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	previous, encrypted, err := c.loadDevice(config.Alias)
	if err != nil && !errors.Is(err, errNotFound) {
		return DeviceConfig{}, err
	}
	if input.Secret == nil {
		if len(encrypted) == 0 || !sameDeviceConnection(previous, config) {
			return DeviceConfig{}, replacementSecretRequired()
		}
	} else {
		if _, err := sshAuth(*input.Secret); err != nil {
			return DeviceConfig{}, invalidDeviceSecret()
		}
		cleartext, err := json.Marshal(input.Secret)
		if err != nil {
			return DeviceConfig{}, err
		}
		encrypted = c.vault.Seal(nil, nil, cleartext, vaultAAD(config.Alias))
		clear(cleartext)
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return DeviceConfig{}, err
	}
	err = c.change(Audit{Event: "DEVICE_SAVE", Device: config.Alias}, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO devices VALUES (?,?,?) ON CONFLICT(alias) DO UPDATE SET config=excluded.config, secret=excluded.secret", config.Alias, raw, encrypted)
		return err
	})
	if err == nil {
		c.revokeDevice(config.Alias)
	}
	return config, err
}

func (c *Core) saveClient(id string, input clientInput) (ClientConfig, string, error) {
	if strings.TrimSpace(input.Name) == "" || len(input.Name) > 120 || len(input.Devices) > 100 {
		return ClientConfig{}, "", errInput
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	scope := []string{}
	for _, alias := range input.Devices {
		if _, _, err := c.loadDevice(alias); err != nil {
			return ClientConfig{}, "", err
		}
		if !slices.Contains(scope, alias) {
			scope = append(scope, alias)
		}
	}
	var config ClientConfig
	var token string
	isNew := id == ""
	if isNew {
		config = ClientConfig{ID: "client_" + GenerateToken()[:24], Created: time.Now().UTC().Format(time.RFC3339)}
		token = GenerateToken()
	} else {
		var err error
		config, err = c.findClient("SELECT config FROM clients WHERE id=?", id)
		if err != nil {
			return ClientConfig{}, "", err
		}
	}
	config.Name, config.Devices, config.Enabled = input.Name, scope, input.Enabled
	raw, err := json.Marshal(config)
	if err != nil {
		return config, "", err
	}
	err = c.change(Audit{Event: "CLIENT_SAVE", Client: config.ID}, func(tx *sql.Tx) error {
		if isNew {
			digest := sha256.Sum256([]byte(token))
			_, err := tx.Exec("INSERT INTO clients(id,digest,config,token_cipher) VALUES (?,?,?,?)", config.ID, digest[:], raw,
				c.sealClientToken(config.ID, token))
			return err
		}
		_, err := tx.Exec("UPDATE clients SET config=? WHERE id=?", raw, config.ID)
		return err
	})
	if err == nil {
		c.revoke(config.ID)
	}
	return config, token, err
}

func clientTokenAAD(id string) []byte {
	return []byte("asg:v1:client-token:" + id)
}

func (c *Core) sealClientToken(id, token string) []byte {
	raw := []byte(token)
	defer clear(raw)
	return c.vault.Seal(nil, nil, raw, clientTokenAAD(id))
}

func (c *Core) authorize(id string, input grantInput) (Authorization, error) {
	if input.Minutes == 0 {
		input.Minutes = 5
	}
	if !slices.Contains([]int{1, 5, 10, 30}, input.Minutes) {
		return Authorization{}, errInput
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	client, err := c.findClient("SELECT config FROM clients WHERE id=?", id)
	if err != nil {
		return Authorization{}, err
	}
	if !client.Enabled {
		return Authorization{}, errForbidden
	}
	aliases := input.Devices
	if aliases == nil {
		aliases = client.Devices
	}
	scope := []string{}
	for _, alias := range aliases {
		if !slices.Contains(client.Devices, alias) {
			return Authorization{}, errForbidden
		}
		config, _, err := c.loadDevice(alias)
		if err != nil || !config.Enabled {
			if input.Devices != nil {
				return Authorization{}, errForbidden
			}
			continue
		}
		if !slices.Contains(scope, alias) {
			scope = append(scope, alias)
		}
	}
	if len(scope) == 0 {
		return Authorization{}, errors.Join(errInput, errors.New("请选择至少一台已启用的授权设备。"))
	}
	if err := c.record(c.db, Audit{Event: "AUTHORIZE", Client: id, Device: strings.Join(scope, ",")}); err != nil {
		return Authorization{}, err
	}
	c.revoke(id)
	deadline := time.Now().Add(time.Duration(input.Minutes) * time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	c.grants[id] = &grant{ctx: ctx, deadline: deadline, cancel: cancel, devices: scope}
	return c.authorization(id), nil
}
