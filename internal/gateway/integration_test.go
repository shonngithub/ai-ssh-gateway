package gateway

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const fixturePassword = "fixture-only-secret-8375"

func fixtureSSH(t *testing.T) (DeviceConfig, *atomic.Int64, Secret) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	passphrase := "fixture-only-passphrase-0641"
	block, err := ssh.MarshalPrivateKeyWithPassphrase(key, "", []byte(passphrase))
	if err != nil {
		t.Fatal(err)
	}
	secret := Secret{PrivateKey: string(pem.EncodeToMemory(block)), Passphrase: passphrase}
	config := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if meta.User() == "fixture" && string(password) == fixturePassword {
			return nil, nil
		}
		return nil, errors.New("fixture authentication failed")
	}, PublicKeyCallback: func(meta ssh.ConnMetadata, public ssh.PublicKey) (*ssh.Permissions, error) {
		if meta.User() == "fixture" && bytes.Equal(public.Marshal(), clientSigner.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, errors.New("fixture key rejected")
	}}
	config.AddHostKey(signer)
	listen, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var executed atomic.Int64
	var workers sync.WaitGroup
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			socket, err := listen.Accept()
			if err != nil {
				return
			}
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer socket.Close()
				_ = socket.SetDeadline(time.Now().Add(5 * time.Second))
				conn, channels, requests, err := ssh.NewServerConn(socket, config)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(requests)
				for next := range channels {
					if next.ChannelType() != "session" {
						_ = next.Reject(ssh.UnknownChannelType, "fixture accepts sessions only")
						continue
					}
					session, inbound, err := next.Accept()
					if err != nil {
						return
					}
					for request := range inbound {
						var input struct{ Command string }
						ok := request.Type == "exec" && ssh.Unmarshal(request.Payload, &input) == nil
						_ = request.Reply(ok, nil)
						if ok {
							executed.Add(1)
							_, _ = fmt.Fprintln(session, "fixture resource status", fixturePassword)
							_, _ = session.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
							break
						}
					}
					_ = session.Close()
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listen.Close()
		<-acceptDone
		workers.Wait()
	})
	cfg := DeviceConfig{Device: Device{"fixture", "Fixture", "linux"}, Host: "127.0.0.1", Port: listen.Addr().(*net.TCPAddr).Port,
		User: "fixture", Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()), Enabled: true}
	return cfg, &executed, secret
}

func TestGatewaySSHApprovalAndIsolation(t *testing.T) {
	cfg, counter, privateKey := fixtureSSH(t)
	dir := t.TempDir()
	key := bytes.Repeat([]byte{27}, 32)
	core, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	duplicate, err := Open(dir, key)
	if err == nil {
		duplicate.Close()
		t.Fatal("a second gateway opened the same data directory")
	}
	admin := GenerateToken()
	handler, err := core.Handler(admin, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	var fingerprint map[string]string
	httpJSON(t, server.URL, "POST", "/admin/v1/host-key", admin, map[string]any{"host": cfg.Host, "port": cfg.Port}, 200, &fingerprint)
	if fingerprint["fingerprint"] != cfg.Fingerprint {
		t.Fatal("captured fingerprint mismatch")
	}
	draft := DeviceInput{cfg, &Secret{Password: fixturePassword}}
	httpJSON(t, server.URL, "POST", "/admin/v1/device-test", admin, draft, 200, nil)
	httpJSON(t, server.URL, "POST", "/admin/v1/devices/fixture/test", admin, nil, 404, nil)
	httpJSON(t, server.URL, "POST", "/admin/v1/device-test", admin, DeviceInput{DeviceConfig: cfg}, 400, nil)
	wrongHostKey := draft
	wrongHostKey.Fingerprint = "SHA256:" + strings.Repeat("A", 43)
	httpJSON(t, server.URL, "POST", "/admin/v1/device-test", admin, wrongHostKey, 502, nil)
	var created DeviceConfig
	httpJSON(t, server.URL, "PUT", "/admin/v1/devices/fixture", admin, DeviceInput{cfg, &Secret{Password: fixturePassword}}, 200, &created)
	httpJSON(t, server.URL, "POST", "/admin/v1/device-test", admin, DeviceInput{DeviceConfig: cfg}, 200, nil)
	wrongHostKey.Secret = nil
	httpJSON(t, server.URL, "POST", "/admin/v1/device-test", admin, wrongHostKey, 400, nil)
	httpJSON(t, server.URL, "POST", "/admin/v1/devices/fixture/test", admin, nil, 200, nil)
	httpJSON(t, server.URL, "PUT", "/admin/v1/devices/fixture", admin, DeviceInput{cfg, &privateKey}, 200, nil)
	httpJSON(t, server.URL, "POST", "/admin/v1/devices/fixture/test", admin, nil, 200, nil)
	httpJSON(t, server.URL, "PUT", "/admin/v1/devices/fixture", admin, DeviceInput{cfg, &Secret{Password: fixturePassword}}, 200, nil)
	newClient := func(name string) (ClientConfig, string) {
		t.Helper()
		var result struct {
			Client ClientConfig
			Token  string
		}
		httpJSON(t, server.URL, "POST", "/admin/v1/clients", admin, clientInput{name, []string{"fixture"}, true}, 200, &result)
		return result.Client, result.Token
	}
	clientA, tokenA := newClient("first")
	clientB, tokenB := newClient("second")
	httpJSON(t, server.URL, "POST", "/admin/v1/device-test", tokenA, draft, 401, nil)
	httpJSON(t, server.URL, "PUT", "/admin/v1/clients/"+clientA.ID, admin, clientInput{"first edited", []string{"fixture"}, true}, 200, nil)
	httpJSON(t, server.URL, "GET", "/admin/v1/state", tokenA, nil, 401, nil)
	httpJSON(t, server.URL, "GET", "/api/v1/authorization", tokenA, nil, 200, nil)
	httpJSON(t, server.URL, "POST", "/mcp", admin, nil, 401, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	first, err := Connect(ctx, server.URL+"/mcp", tokenA)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Connect(ctx, server.URL+"/mcp", tokenB)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	remoteA, remoteB := RemoteDiscovery{first}, RemoteDiscovery{second}
	status, err := remoteA.Status(ctx)
	if err != nil || status.Status != "LOCKED" {
		t.Fatalf("initial status %+v %v", status, err)
	}
	devices, err := remoteA.List(ctx)
	if err != nil || len(devices.Servers) != 1 {
		t.Fatalf("list %+v %v", devices, err)
	}
	denied, err := remoteA.Exec(ctx, ExecInput{Device: "fixture", Command: "uptime"})
	if err != nil || denied.Status != "DENIED" || counter.Load() != 0 {
		t.Fatalf("locked diagnostic %+v %v", denied, err)
	}
	httpJSON(t, server.URL, "PUT", "/admin/v1/grants/"+clientA.ID, admin, grantInput{}, 200, &status)
	if status.Status != "AUTHORIZED" || status.RemainingSeconds < 299 {
		t.Fatalf("default grant %+v", status)
	}
	run, err := remoteA.Exec(ctx, ExecInput{Device: "fixture", Command: "uptime"})
	if err != nil || run.Status != "RUNNING" {
		t.Fatalf("run %+v %v", run, err)
	}
	final := waitTask(t, ctx, remoteA, run.TaskID, "SUCCESS")
	if !strings.Contains(final.Stdout, "[REDACTED]") || strings.Contains(final.Stdout, fixturePassword) {
		t.Fatalf("redaction failed")
	}
	if _, err := remoteB.Result(ctx, ResultInput{run.TaskID}); err == nil {
		t.Fatal("other client read a task")
	}
	for _, input := range []string{"uptime; hostname", "df -h /", "uptime | hostname", " uptime", "hostname\nuptime"} {
		run, err = remoteA.Exec(ctx, ExecInput{Device: "fixture", Command: input})
		if err != nil || run.Status != "RUNNING" {
			t.Fatalf("direct decision for %q: %+v %v", input, run, err)
		}
		waitTask(t, ctx, remoteA, run.TaskID, "SUCCESS")
	}
	if counter.Load() != 6 {
		t.Fatalf("expected 6 SSH commands, got %d", counter.Load())
	}

	cfg.RequireApproval = true
	httpJSON(t, server.URL, "PUT", "/admin/v1/devices/fixture", admin, DeviceInput{DeviceConfig: cfg}, 200, nil)
	httpJSON(t, server.URL, "PUT", "/admin/v1/grants/"+clientA.ID, admin, grantInput{Minutes: 1}, 200, nil)
	read, err := remoteA.Exec(ctx, ExecInput{Device: "fixture", Command: "df -h"})
	if err != nil || read.Status != "RUNNING" {
		t.Fatalf("read-only command should not need approval: %+v %v", read, err)
	}
	waitTask(t, ctx, remoteA, read.TaskID, "SUCCESS")
	run, err = remoteA.Exec(ctx, ExecInput{Device: "fixture", Command: "systemctl restart fixture-app"})
	if err != nil || run.Status != "PENDING_APPROVAL" || counter.Load() != 7 {
		t.Fatalf("pending %+v %v", run, err)
	}
	var approvals ApprovalSnapshot
	httpJSON(t, server.URL, "GET", "/admin/v1/approval-events?revision=999999", admin, nil, 200, &approvals)
	if len(approvals.Items) != 1 || approvals.Items[0].TaskID != run.TaskID || approvals.Items[0].Command != "systemctl restart fixture-app" {
		t.Fatalf("unexpected pending approval update: %+v", approvals)
	}
	duplicateTask, err := remoteA.Exec(ctx, ExecInput{Device: "fixture", Command: "systemctl restart fixture-app"})
	if err != nil || duplicateTask.TaskID != run.TaskID {
		t.Fatalf("identical pending request was not coalesced: %+v %v", duplicateTask, err)
	}
	decision := map[string]string{"decision": "approve"}
	httpJSON(t, server.URL, "POST", "/admin/v1/approvals/"+run.TaskID, tokenA, decision, 401, nil)
	httpJSON(t, server.URL, "POST", "/admin/v1/approvals/"+run.TaskID, admin, decision, 200, nil)
	httpJSON(t, server.URL, "POST", "/admin/v1/approvals/"+run.TaskID, admin, decision, 404, nil)
	waitTask(t, ctx, remoteA, run.TaskID, "SUCCESS")
	reused, err := remoteA.Exec(ctx, ExecInput{Device: "fixture", Command: "systemctl restart fixture-app"})
	if err != nil || reused.Status != "RUNNING" {
		t.Fatalf("approved command not reused: %+v %v", reused, err)
	}
	waitTask(t, ctx, remoteA, reused.TaskID, "SUCCESS")
	pending, err := remoteA.Exec(ctx, ExecInput{Device: "fixture", Command: "mkdir /tmp/asg-fixture-dir"})
	if err != nil || pending.Status != "PENDING_APPROVAL" {
		t.Fatalf("pending %+v %v", pending, err)
	}
	httpJSON(t, server.URL, "DELETE", "/admin/v1/grants/"+clientA.ID, admin, nil, 200, nil)
	httpJSON(t, server.URL, "POST", "/admin/v1/approvals/"+pending.TaskID, admin, decision, 404, nil)
	waitTask(t, ctx, remoteA, pending.TaskID, "CANCELLED")
	if counter.Load() != 9 {
		t.Fatalf("expected 9 SSH commands, got %d", counter.Load())
	}
	core.mu.Lock()
	core.approvalWait = 250 * time.Millisecond
	core.mu.Unlock()
	httpJSON(t, server.URL, "PUT", "/admin/v1/grants/"+clientA.ID, admin, grantInput{Minutes: 5}, 200, nil)
	next, err := remoteA.Exec(ctx, ExecInput{Device: "fixture", Command: "mkdir /tmp/asg-fixture-dir"})
	if err != nil || next.Status != "PENDING_APPROVAL" {
		t.Fatalf("approval leaked into the next grant: %+v %v", next, err)
	}
	if outcome := waitTask(t, ctx, remoteA, next.TaskID, "DENIED"); outcome.Message == "" || counter.Load() != 9 {
		t.Fatalf("expired approval ran or lacked a reason: %+v", outcome)
	}
	httpJSON(t, server.URL, "POST", "/admin/v1/approvals/"+next.TaskID, admin, decision, 404, nil)

	httpJSON(t, server.URL, "POST", "/admin/v1/clients/"+clientB.ID+"/rotate", admin, nil, 200, nil)
	httpJSON(t, server.URL, "POST", "/mcp", tokenB, nil, 401, nil)
	cfg.Fingerprint = "SHA256:" + strings.Repeat("A", 43)
	httpJSON(t, server.URL, "PUT", "/admin/v1/devices/fixture", admin, DeviceInput{cfg, &Secret{Password: fixturePassword}}, 200, nil)
	httpJSON(t, server.URL, "POST", "/admin/v1/devices/fixture/test", admin, nil, 502, nil)
	httpJSON(t, server.URL, "DELETE", "/admin/v1/devices/fixture", admin, nil, 200, nil)
	httpJSON(t, server.URL, "PUT", "/admin/v1/devices/fixture", admin, DeviceInput{cfg, &Secret{Password: fixturePassword}}, 200, nil)
	devices, err = remoteA.List(ctx)
	if err != nil || len(devices.Servers) != 0 {
		t.Fatalf("recreated device inherited previous permission: %+v %v", devices, err)
	}

	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "gateway.db"))
	if err != nil || bytes.Contains(data, []byte(fixturePassword)) || bytes.Contains(data, []byte(tokenA)) ||
		bytes.Contains(data, []byte(privateKey.Passphrase)) || bytes.Contains(data, []byte("BEGIN OPENSSH PRIVATE KEY")) {
		t.Fatal("database contains a plaintext secret or cannot be read")
	}
	if other, err := Open(dir, bytes.Repeat([]byte{4}, 32)); err == nil {
		other.Close()
		t.Fatal("wrong key accepted")
	}
	reopened, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	login, ok := reopened.authenticate(ctx, tokenA)
	if !ok {
		t.Fatal("client configuration not restored")
	}
	status, err = reopened.Status(login)
	if err != nil || status.Status != "LOCKED" {
		t.Fatalf("restart status %+v %v", status, err)
	}
}

func waitTask(t *testing.T, ctx context.Context, remote RemoteDiscovery, id, status string) TaskResult {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		result, err := remote.Result(ctx, ResultInput{id})
		if err != nil {
			t.Fatal(err)
		}
		if result.Status == status {
			return result
		}
		if time.Now().After(deadline) {
			t.Fatalf("task status %s, want %s", result.Status, status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestExpiredGrantPreventsDispatch(t *testing.T) {
	cfg, executions, _ := fixtureSSH(t)
	core, err := Open(t.TempDir(), bytes.Repeat([]byte{31}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	if _, err := core.saveDevice(DeviceInput{cfg, &Secret{Password: fixturePassword}}); err != nil {
		t.Fatal(err)
	}
	client, token, err := core.saveClient("", clientInput{"deadline", []string{cfg.Alias}, true})
	if err != nil {
		t.Fatal(err)
	}
	identity, ok := core.authenticate(context.Background(), token)
	if !ok {
		t.Fatal("fixture client authentication failed")
	}
	deadline := time.Now().Add(-time.Millisecond)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	core.mu.Lock()
	core.grants[client.ID] = &grant{ctx: ctx, deadline: deadline, cancel: cancel, devices: client.Devices}
	core.mu.Unlock()
	auth, err := core.Status(identity)
	if err != nil || auth.Status != "EXPIRED" || auth.RemainingSeconds != 0 {
		t.Fatalf("expired authorization %+v: %v", auth, err)
	}
	task, err := core.Exec(identity, ExecInput{Device: cfg.Alias, Command: "uptime"})
	if err != nil || task.Status != "DENIED" || executions.Load() != 0 {
		t.Fatalf("expired authorization dispatched a task: %+v: %v", task, err)
	}
}

func httpJSON(t *testing.T, base, method, path, token string, item any, code int, target any) {
	t.Helper()
	body, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(method, base+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != code {
		t.Fatalf("%s %s returned %d, want %d", method, path, response.StatusCode, code)
	}
	if target != nil {
		if err := json.NewDecoder(response.Body).Decode(target); err != nil {
			t.Fatal(err)
		}
	}
}
