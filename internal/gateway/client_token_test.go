package gateway

import (
	"bytes"
	"context"
	"net/http/httptest"
	"testing"
)

func TestLegacyTokenRestoreAndReveal(t *testing.T) {
	dir, key := t.TempDir(), bytes.Repeat([]byte{41}, 32)
	core, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	client, token, err := core.saveClient("", clientInput{Name: "fixture", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.db.Exec("ALTER TABLE clients DROP COLUMN token_cipher; PRAGMA user_version=1;"); err != nil {
		t.Fatal(err)
	}
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}
	admin := GenerateToken()
	for pass := range 2 {
		core, err := Open(dir, key)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = core.Close() })
		handler, err := core.Handler(admin, nil)
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		path := "/admin/v1/clients/" + client.ID + "/token"
		var result map[string]string
		httpJSON(t, server.URL, "POST", path, token, nil, 401, nil)
		httpJSON(t, server.URL, "POST", path, admin, nil, 200, &result)
		if pass == 0 {
			if result["token"] != "" {
				t.Fatal("migrated digest unexpectedly revealed a token")
			}
			httpJSON(t, server.URL, "PUT", path, admin, map[string]string{"token": GenerateToken()}, 400, nil)
			httpJSON(t, server.URL, "PUT", path, admin, map[string]string{"token": token}, 200, &result)
		}
		if result["token"] != token {
			t.Fatal("restored client token differs from the original")
		}
		if _, ok := core.authenticate(context.Background(), token); !ok {
			t.Fatal("original client configuration stopped working")
		}
		server.Close()
		if err := core.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
