//go:build windows && desktop

package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ai-ssh-gateway/internal/gateway"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

//go:embed web
var assets embed.FS

//go:embed tray.png
var icon []byte

const address = "127.0.0.1:18822"

type DesktopStatus struct {
	Running       bool   `json:"running"`
	Endpoint      string `json:"endpoint"`
	Authorization string `json:"authorization"`
	Error         string `json:"error"`
}

type DesktopGateway struct {
	app    *application.App
	window *application.WebviewWindow

	server     *http.Server
	core       *gateway.Core
	adminToken string

	status DesktopStatus
}

func (d *DesktopGateway) Status() DesktopStatus {
	return d.status
}

type AdminResponse struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

func (d *DesktopGateway) Admin(ctx context.Context, method, path, body string) (AdminResponse, error) {
	if !d.status.Running || !strings.HasPrefix(path, "/admin/v1/") || len(body) > 96<<10 {
		return AdminResponse{}, errors.New("管理服务不可用")
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://"+address+path, strings.NewReader(body))
	if err != nil {
		return AdminResponse{}, err
	}
	request.Header.Set("Authorization", "Bearer "+d.adminToken)
	request.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return AdminResponse{}, errors.New("无法访问本机管理服务")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	return AdminResponse{response.StatusCode, string(data)}, err
}

func (d *DesktopGateway) HideToTray() {
	d.window.Hide()
}

func (d *DesktopGateway) start() {
	d.status = DesktopStatus{Endpoint: "http://" + address + "/mcp", Authorization: "LOCKED"}
	directory, err := os.UserConfigDir()
	if err != nil {
		d.status.Error = "无法读取 Windows 用户配置目录"
		return
	}
	directory = filepath.Join(directory, "AI-SSH-Gateway-Lite")
	key, err := gateway.DesktopKey(directory)
	if err != nil {
		d.status.Error = "无法加载凭据库密钥：" + err.Error()
		return
	}
	defer clear(key)
	d.core, err = gateway.Open(directory, key)
	if err != nil {
		d.status.Error = "无法打开凭据库：" + err.Error()
		return
	}
	d.adminToken = gateway.GenerateToken()
	handler, err := d.core.Handler(d.adminToken, nil)
	if err != nil {
		d.status.Error = "无法初始化本机 MCP 服务"
		return
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		d.status.Error = "无法监听本机端口 18822。请检查是否已运行独立服务，关闭后重新启动桌面版。"
		return
	}

	d.server = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      135 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	d.status.Running = true
	go func() {
		if err := d.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("MCP listener stopped: %v", err)
		}
	}()
}

func (d *DesktopGateway) stop() {
	if d.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := d.server.Shutdown(ctx); err != nil {
			_ = d.server.Close()
		}
	}
	if d.core != nil {
		_ = d.core.Close()
	}
}

func (d *DesktopGateway) notifyApprovals(ctx context.Context, notifier *notifications.NotificationService) {
	if !d.status.Running {
		return
	}
	var revision uint64
	seen := map[string]bool{}
	for ctx.Err() == nil {
		snapshot := d.core.WaitApprovals(ctx, revision)
		revision = snapshot.Revision
		current := make(map[string]bool, len(snapshot.Items))
		for _, item := range snapshot.Items {
			current[item.TaskID] = true
			if seen[item.TaskID] || ctx.Err() != nil {
				continue
			}
			if err := notifier.SendNotification(notifications.NotificationOptions{
				ID: item.TaskID, Title: "AI SSH Gateway Lite · 待审批",
				Body: fmt.Sprintf("%s 有一项诊断待审批。请打开网关查看命令。", item.Device),
			}); err != nil {
				log.Printf("approval notification: %v", err)
			}
		}
		seen = current
	}
}

func main() {
	web, err := fs.Sub(assets, "web")
	if err != nil {
		log.Fatal(err)
	}

	desktop := &DesktopGateway{}
	notifier := notifications.New()
	watchContext, stopWatch := context.WithCancel(context.Background())
	defer stopWatch()
	app := application.New(application.Options{
		Name:       "AI SSH Gateway Lite",
		Icon:       icon,
		Assets:     application.AssetOptions{Handler: application.BundledAssetFileServer(web)},
		Services:   []application.Service{application.NewService(desktop), application.NewService(notifier)},
		OnShutdown: func() { stopWatch(); desktop.stop() },
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.ai-ssh-gateway.lite",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				desktop.window.Show().Focus()
			},
		},
	})
	desktop.app = app
	desktop.window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "AI SSH Gateway Lite", Width: 960, Height: 700, MinWidth: 620, MinHeight: 550,
	})
	tray := app.SystemTray.New()
	tray.SetIcon(icon)
	tray.SetTooltip("AI SSH Gateway Lite")
	menu := app.NewMenu()
	show := func() { desktop.window.Show().Focus() }
	menu.Add("打开网关").OnClick(func(*application.Context) { show() })
	menu.Add("退出").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(show)
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go desktop.notifyApprovals(watchContext, notifier)
	})
	desktop.start()
	defer desktop.stop()
	if err := app.Run(); err != nil {
		log.Print(err)
	}
}
