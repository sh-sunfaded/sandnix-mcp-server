package main

import (
	"context"
	"log"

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
	server := mcp.NewServer(
		&mcp.Implementation{Name: "sandnix-mcp-server", Version: "v0.1.0"},
		nil,
	)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "ping",
		Description: "Check whether the sandnix MCP server is reachable.",
	}, Ping)

	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
