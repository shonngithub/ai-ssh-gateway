package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"ai-ssh-gateway/internal/gateway"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dataDir := os.Getenv("ASG_DATA_DIR")
	if dataDir == "" {
		return errors.New("ASG_DATA_DIR is required")
	}
	core, err := gateway.OpenWithKeyFile(dataDir, os.Getenv("ASG_MASTER_KEY_FILE"))
	if err != nil {
		return err
	}
	defer core.Close()
	var web http.Handler
	if directory := os.Getenv("ASG_WEB_DIR"); directory != "" {
		web = http.FileServer(http.Dir(directory))
	}
	adminToken := os.Getenv("ASG_ADMIN_TOKEN")
	if path := os.Getenv("ASG_ADMIN_TOKEN_FILE"); path != "" {
		if adminToken != "" {
			return errors.New("provide either ASG_ADMIN_TOKEN_FILE or ASG_ADMIN_TOKEN")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		adminToken = strings.TrimSpace(string(raw))
		clear(raw)
	}
	handler, err := core.Handler(adminToken, web)
	if err != nil {
		return err
	}
	address := os.Getenv("ASG_LISTEN")
	if address == "" {
		address = "127.0.0.1:18822"
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      135 * time.Second,
		IdleTimeout:       30 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	log.Printf("listening on %s", listener.Addr())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
