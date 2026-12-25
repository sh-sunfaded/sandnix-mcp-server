package main

import (
	"context"
	"log"
	"log/slog"
	"os"
	"time"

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
	// stdout carries MCP messages, so the audit log goes to stderr.
	audit := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	var approver Approver = denyApprover{}
	if dir := os.Getenv("SANDNIX_APPROVAL_DIR"); dir != "" {
		approver = &fileApprover{
			Dir:     dir,
			Timeout: time.Duration(policy.ApprovalTimeoutSeconds) * time.Second,
			Poll:    500 * time.Millisecond,
			Audit:   audit,
		}
	}
	broker := &Broker{
		Policy:   policy,
		Approver: approver,
		Token:    token,
		Oracle:   mockOracle{},
		Audit:    audit,
	}

	if err := broker.NewServer().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
