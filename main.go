package main

import (
	"context"
	"log"
	"log/slog"
	"os"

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
	policy, err := LoadPolicy(os.Getenv("SANDNIX_POLICY_FILE"))
	if err != nil {
		log.Fatal(err)
	}
	token, err := LoadToken(os.Getenv("SANDNIX_TOKEN_FILE"))
	if err != nil {
		log.Fatal(err)
	}
	broker := &Broker{
		Policy:   policy,
		Approver: denyApprover{},
		Token:    token,
		Oracle:   mockOracle{},
		// stdout carries MCP messages, so the audit log goes to stderr.
		Audit: slog.New(slog.NewJSONHandler(os.Stderr, nil)),
	}

	if err := broker.NewServer().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
