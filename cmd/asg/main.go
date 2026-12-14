package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"

	"ai-ssh-gateway/internal/gateway"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	if len(args) == 1 && args[0] == "generate-token" {
		_, err := fmt.Println(gateway.GenerateToken())
		return err
	}
	if len(args) != 2 || args[0] != "mcp" || args[1] != "stdio" {
		return errors.New("usage: asg generate-token | asg mcp stdio")
	}
	endpoint := os.Getenv("ASG_URL")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:18822/mcp"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	session, err := gateway.Connect(ctx, endpoint, os.Getenv("ASG_TOKEN"))
	if err != nil {
		return err
	}
	defer session.Close()
	return gateway.MCPServer(gateway.RemoteDiscovery{Session: session}).Run(ctx, &mcp.StdioTransport{})
}
