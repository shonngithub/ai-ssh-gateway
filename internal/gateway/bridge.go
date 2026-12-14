package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type RemoteDiscovery struct {
	Session *mcp.ClientSession
}

func Connect(ctx context.Context, endpoint, token string) (*mcp.ClientSession, error) {
	target, err := url.Parse(endpoint)
	if err != nil || target.User != nil || target.Path != "/mcp" || target.RawQuery != "" || target.Fragment != "" {
		return nil, errors.New("ASG_URL must be an MCP endpoint ending in /mcp")
	}
	ip := net.ParseIP(target.Hostname())
	local := strings.EqualFold(target.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
	if target.Hostname() == "" || (target.Scheme != "https" && (target.Scheme != "http" || !local)) {
		return nil, errors.New("ASG_URL requires HTTPS except on loopback")
	}
	if !ValidToken(token) {
		return nil, errors.New("ASG_TOKEN must contain 64 lowercase hexadecimal digits")
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "asg-stdio", Version: Version}, nil)
	return client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: endpoint,
		HTTPClient: &http.Client{
			Transport: bearerTransport{token: token},
			Timeout:   15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil)
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	request := r.Clone(r.Context())
	request.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(request)
}

func (r RemoteDiscovery) List(ctx context.Context) (Devices, error) {
	var devices Devices
	err := r.call(ctx, "list_servers", nil, &devices)
	return devices, err
}

func (r RemoteDiscovery) Status(ctx context.Context) (Authorization, error) {
	var status Authorization
	err := r.call(ctx, "get_authorization_status", nil, &status)
	return status, err
}

func (r RemoteDiscovery) call(ctx context.Context, name string, input, destination any) error {
	result, err := r.Session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
	if err != nil || result.IsError {
		return errors.New("gateway tool call failed")
	}
	payload, err := json.Marshal(result.StructuredContent)
	if err != nil || result.StructuredContent == nil || json.Unmarshal(payload, destination) != nil {
		return errors.New("gateway returned invalid tool output")
	}
	return nil
}

func (r RemoteDiscovery) Exec(ctx context.Context, input ExecInput) (TaskResult, error) {
	var task TaskResult
	err := r.call(ctx, "ssh_exec", input, &task)
	return task, err
}

func (r RemoteDiscovery) Result(ctx context.Context, input ResultInput) (TaskResult, error) {
	var task TaskResult
	err := r.call(ctx, "get_task_result", input, &task)
	return task, err
}
