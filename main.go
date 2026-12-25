package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type PingInput struct{}

type PingOutput struct {
	Pong string `json:"pong" jsonschema:"pong response"`
}

func Ping(ctx context.Context, req *mcp.CallToolRequest, input PingInput) (
	*mcp.CallToolResult,
	PingOutput,
	error,
) {
	return nil, PingOutput{Pong: "pong"}, nil
}

func main() {
	// stdout carries MCP messages, so logs go to stderr.
	audit := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch args := os.Args[1:]; {
	case len(args) == 0:
		err = runBroker(ctx, audit)
	case len(args) == 1 && args[0] == "gateway":
		err = runGateway(ctx, audit.With("component", "gateway"))
	default:
		err = errors.New("usage: sandnix-mcp-server [gateway]")
	}
	if err != nil {
		audit.Error("exit", "error", err.Error())
		os.Exit(1)
	}
}

// runBroker serves the tools on stdin and stdout.
func runBroker(ctx context.Context, audit *slog.Logger) error {
	policy, err := LoadPolicy(os.Getenv("SANDNIX_POLICY_FILE"))
	if err != nil {
		return err
	}
	token, err := LoadToken(os.Getenv("SANDNIX_TOKEN_FILE"))
	if err != nil {
		return err
	}
	broker := &Broker{Policy: policy, Token: token, Oracle: mockOracle{}, Audit: audit}
	if socket := os.Getenv("SANDNIX_WORKLOAD_SOCKET"); socket != "" {
		broker.Workload = socketWorkload{socket}
	}
	return broker.NewServer().Run(ctx, &mcp.StdioTransport{})
}
