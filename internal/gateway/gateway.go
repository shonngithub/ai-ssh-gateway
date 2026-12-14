package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/time/rate"
)

const Version = "0.2.8"

type Device struct {
	Alias    string `json:"alias"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

type Devices struct {
	Servers []Device `json:"servers"`
}

type Authorization struct {
	Status           string   `json:"status"`
	Devices          []string `json:"devices"`
	RemainingSeconds int      `json:"remaining_seconds"`
}

type Discovery interface {
	List(context.Context) (Devices, error)
	Status(context.Context) (Authorization, error)
}

func MCPServer(discovery Discovery) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "ai-ssh-gateway", Version: Version}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "list_servers", Description: "List devices visible to this client."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, Devices, error) {
			result, err := discovery.List(ctx)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "get_authorization_status", Description: "Read the current client authorization status."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, Authorization, error) {
			result, err := discovery.Status(ctx)
			return nil, result, err
		})
	if diagnostics, ok := discovery.(interface {
		Exec(context.Context, ExecInput) (TaskResult, error)
		Result(context.Context, ResultInput) (TaskResult, error)
	}); ok {
		mcp.AddTool(server, &mcp.Tool{
			Name:        "ssh_exec",
			Description: "Run one command on an authorized device. Read-only diagnostic commands execute immediately; other commands require administrator approval when the device requires approval.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, input ExecInput) (*mcp.CallToolResult, TaskResult, error) {
			result, err := diagnostics.Exec(ctx, input)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{Name: "get_task_result", Description: "Read a task owned by this client."},
			func(ctx context.Context, _ *mcp.CallToolRequest, input ResultInput) (*mcp.CallToolResult, TaskResult, error) {
				result, err := diagnostics.Result(ctx, input)
				return nil, result, err
			})
	}
	return server
}

func ValidToken(token string) bool {
	return len(token) == 64 && strings.Trim(token, "0123456789abcdef") == ""
}

func (c *Core) Handler(adminToken string, web http.Handler) (http.Handler, error) {
	if !ValidToken(adminToken) {
		return nil, errors.New("ASG_ADMIN_TOKEN must contain 64 lowercase hexadecimal digits")
	}
	server := MCPServer(c)
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
	})
	mux.Handle("/admin/v1/", boundedHTTP(adminOnly(adminToken, c.admin())))
	protected := func(next http.Handler) http.Handler {
		return boundedHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if r.Header.Get("Origin") != "" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if ok {
				ctx, authenticated := c.authenticate(r.Context(), token)
				if authenticated {
					r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
			}
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}))
	}
	mux.Handle("/mcp", protected(transport))
	ai := http.NewServeMux()
	route(ai, "GET /api/v1/servers", func(r *http.Request) (Devices, error) { return c.List(r.Context()) })
	route(ai, "GET /api/v1/authorization", func(r *http.Request) (Authorization, error) { return c.Status(r.Context()) })
	route(ai, "POST /api/v1/tasks", func(r *http.Request) (TaskResult, error) {
		input, err := requestJSON[ExecInput](r)
		if err != nil {
			return TaskResult{}, err
		}
		return c.Exec(r.Context(), input)
	})
	route(ai, "GET /api/v1/tasks/{id}", func(r *http.Request) (TaskResult, error) {
		return c.Result(r.Context(), ResultInput{TaskID: r.PathValue("id")})
	})
	mux.Handle("/api/v1/", protected(ai))
	if web != nil {
		mux.Handle("GET /{$}", web)
		mux.Handle("GET /assets/", web)
	}
	return mux, nil
}

func boundedHTTP(next http.Handler) http.Handler {
	concurrent := make(chan struct{}, 32)
	requests := rate.NewLimiter(40, 80)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requests.Allow() {
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		select {
		case concurrent <- struct{}{}:
			defer func() { <-concurrent }()
			next.ServeHTTP(w, r)
		default:
			http.Error(w, "too many requests", http.StatusTooManyRequests)
		}
	})
}
