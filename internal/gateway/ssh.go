package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

var errSSH = errors.New("SSH 连接失败")

func validAddress(host string, port int) bool {
	return len(host) > 0 && len(host) <= 253 && port > 0 && port <= 65535 &&
		strings.Trim(host, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-:") == "" &&
		(!strings.Contains(host, ":") || net.ParseIP(host) != nil)
}

func validFingerprint(fp string) bool {
	text, ok := strings.CutPrefix(fp, "SHA256:")
	value, err := base64.RawStdEncoding.Strict().DecodeString(text)
	return ok && err == nil && len(value) == 32
}

func probeHost(ctx context.Context, host string, port int) (string, error) {
	var fingerprint string
	config := &ssh.ClientConfig{User: "asg-host-key-probe", HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fingerprint = ssh.FingerprintSHA256(key)
		return errors.New("host-key probe complete")
	}}
	conn, err := dialSSH(ctx, host, port, config)
	if conn != nil {
		conn.close()
	}
	if fingerprint != "" {
		return fingerprint, nil
	}
	return "", err
}

func sshAuth(secret Secret) (ssh.AuthMethod, error) {
	if secret.Password != "" && secret.PrivateKey == "" && secret.Passphrase == "" {
		return ssh.Password(secret.Password), nil
	}
	if secret.Password != "" || secret.PrivateKey == "" {
		return nil, errInput
	}
	var signer ssh.Signer
	var err error
	if secret.Passphrase != "" {
		signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(secret.PrivateKey), []byte(secret.Passphrase))
	} else {
		signer, err = ssh.ParsePrivateKey([]byte(secret.PrivateKey))
	}
	if err != nil {
		return nil, errInput
	}
	return ssh.PublicKeys(signer), nil
}

type sshConnection struct {
	*ssh.Client
	stop func() bool
}

func (s sshConnection) close() {
	s.stop()
	_ = s.Close()
}

func dialSSH(ctx context.Context, host string, port int, config *ssh.ClientConfig) (*sshConnection, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	socket, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%w：无法建立 TCP 连接", errSSH)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = socket.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	conn, channels, requests, err := ssh.NewClientConn(socket, addr, config)
	if err != nil {
		stop()
		_ = socket.Close()
		return nil, fmt.Errorf("%w：握手或认证未完成", errSSH)
	}
	return &sshConnection{ssh.NewClient(conn, channels, requests), stop}, nil
}

func connectDevice(ctx context.Context, device DeviceConfig, secret Secret) (*sshConnection, error) {
	method, err := sshAuth(secret)
	if err != nil {
		return nil, errInternal
	}
	mismatch := false
	config := &ssh.ClientConfig{
		User: device.User, Auth: []ssh.AuthMethod{method},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if ssh.FingerprintSHA256(key) != device.Fingerprint {
				mismatch = true
				return errors.New("host key mismatch")
			}
			return nil
		},
	}
	conn, err := dialSSH(ctx, device.Host, device.Port, config)
	if err != nil && mismatch {
		return nil, fmt.Errorf("%w：Host Key 指纹与登记值不一致", errSSH)
	}
	return conn, err
}

func testSSH(ctx context.Context, device DeviceConfig, secret Secret) error {
	conn, err := connectDevice(ctx, device, secret)
	if err == nil {
		conn.close()
	}
	return err
}

type boundedOutput struct {
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	available := b.limit - b.buffer.Len()
	if len(p) > available {
		b.truncated = true
		_, _ = b.buffer.Write(p[:available])
	} else {
		_, _ = b.buffer.Write(p)
	}
	return len(p), nil
}

func (b *boundedOutput) safeOutput(secret Secret) string {
	if b.truncated {
		return ""
	}
	output := strings.ToValidUTF8(b.buffer.String(), "�")
	for _, value := range []string{secret.Password, secret.Passphrase, secret.PrivateKey} {
		if value != "" {
			output = strings.ReplaceAll(output, value, "[REDACTED]")
		}
	}
	for _, line := range strings.Split(secret.PrivateKey, "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= 16 {
			output = strings.ReplaceAll(output, line, "[REDACTED]")
		}
	}
	// Redaction can expand repeated short secrets.
	if len(output) > b.limit {
		b.truncated = true
		return ""
	}
	return output
}

func runDiagnostic(ctx context.Context, result TaskResult, device DeviceConfig, secret Secret, command string) TaskResult {
	conn, err := connectDevice(ctx, device, secret)
	if err != nil {
		result.Status = "FAILED"
		if ctx.Err() != nil {
			result.Status = "CANCELLED"
		}
		result.Message = err.Error()
		return result
	}
	defer conn.close()
	session, err := conn.NewSession()
	if err != nil || ctx.Err() != nil {
		result.Status = "FAILED"
		if ctx.Err() != nil {
			result.Status = "CANCELLED"
		}
		return result
	}
	defer session.Close()
	out, diagnostic := &boundedOutput{limit: 48 << 10}, &boundedOutput{limit: 16 << 10}
	session.Stdout, session.Stderr = out, diagnostic
	err = session.Run(command)
	switch {
	case err == nil:
		code := 0
		result.Status, result.ExitCode = "SUCCESS", &code
	case ctx.Err() != nil:
		result.Status = "UNKNOWN"
		result.Message = "连接已取消，无法确认远程诊断是否已退出"
	default:
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			code := exit.ExitStatus()
			result.Status, result.ExitCode = "FAILED", &code
		} else {
			result.Status = "UNKNOWN"
		}
	}
	result.Stdout, result.Stderr = out.safeOutput(secret), diagnostic.safeOutput(secret)
	result.Truncated = out.truncated || diagnostic.truncated
	return result
}
