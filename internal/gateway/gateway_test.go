package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProtectedMCPDiscovery(t *testing.T) {
	core, err := Open(t.TempDir(), bytes.Repeat([]byte{34}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	_, token, err := core.saveClient("", clientInput{Name: "discovery", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	web := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("admin UI"))
	})
	handler, err := core.Handler(GenerateToken(), web)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, authorization, origin string
		want                        int
	}{
		{name: "missing token", want: http.StatusUnauthorized},
		{name: "wrong token", authorization: "Bearer " + strings.Repeat("bd", 32), want: http.StatusUnauthorized},
		{name: "browser origin", authorization: "Bearer " + token, origin: "https://example.test", want: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			req.Header.Set("Authorization", test.authorization)
			req.Header.Set("Origin", test.origin)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)
			if recorder.Code != test.want {
				t.Fatalf("got HTTP %d, want %d", recorder.Code, test.want)
			}
		})
	}

	server := httptest.NewServer(handler)
	defer server.Close()
	index, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	index.Body.Close()
	if index.StatusCode != http.StatusOK {
		t.Fatalf("web UI returned HTTP %d", index.StatusCode)
	}
	ctx := context.Background()
	session, err := Connect(ctx, server.URL+"/mcp", token)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	remote := RemoteDiscovery{Session: session}
	devices, err := remote.List(ctx)
	if err != nil || devices.Servers == nil || len(devices.Servers) != 0 {
		t.Fatalf("list_servers returned %+v, %v", devices, err)
	}
	status, err := remote.Status(ctx)
	if err != nil || status.Status != "LOCKED" || status.RemainingSeconds != 0 {
		t.Fatalf("get_authorization_status returned %+v, %v", status, err)
	}
}

func TestBridgeRejectsInsecureEndpoint(t *testing.T) {
	_, err := Connect(context.Background(), "http://example.test/mcp", strings.Repeat("ac", 32))
	if err == nil {
		t.Fatal("bridge accepted plaintext HTTP to a remote host")
	}
}
