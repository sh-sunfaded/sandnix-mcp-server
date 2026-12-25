package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Broker holds what the tools need. The zero Policy denies every call.
type Broker struct {
	Policy   Policy
	Approver Approver
	Token    *Token
	Oracle   OracleAdapter
	Audit    *slog.Logger
}

type ListInstancesInput struct {
	Compartment string `json:"compartment" jsonschema:"compartment name"`
}

type ListInstancesOutput struct {
	Instances []Instance `json:"instances"`
}

type StopInstanceInput struct {
	Compartment string `json:"compartment" jsonschema:"compartment name"`
	Name        string `json:"name" jsonschema:"instance name"`
}

func (in StopInstanceInput) compartment() string { return in.Compartment }

type StopInstanceOutput struct {
	Stopped string `json:"stopped"`
}

// checkOracle guards every Oracle Cloud call.
func (b *Broker) checkOracle(compartment string) error {
	if err := b.Policy.AuthorizeCompartment(compartment); err != nil {
		return err
	}
	return b.Token.Check(time.Now())
}

func (b *Broker) listInstances(ctx context.Context, _ *mcp.CallToolRequest, in ListInstancesInput) (*mcp.CallToolResult, ListInstancesOutput, error) {
	if err := b.checkOracle(in.Compartment); err != nil {
		return nil, ListInstancesOutput{}, err
	}
	instances, err := b.Oracle.ListInstances(ctx, in.Compartment)
	return nil, ListInstancesOutput{Instances: instances}, err
}

// stopInstance must be registered with [addDestructiveTool].
func (b *Broker) stopInstance(ctx context.Context, _ *mcp.CallToolRequest, in StopInstanceInput) (*mcp.CallToolResult, StopInstanceOutput, error) {
	if err := b.Oracle.StopInstance(ctx, in.Compartment, in.Name); err != nil {
		return nil, StopInstanceOutput{}, err
	}
	return nil, StopInstanceOutput{Stopped: in.Name}, nil
}

// addDestructiveTool registers a tool that runs only after a human approved
// the parsed arguments, which are exactly the ones the handler receives.
func addDestructiveTool[In interface{ compartment() string }, Out any](b *Broker, server *mcp.Server, tool *mcp.Tool, handler mcp.ToolHandlerFor[In, Out]) {
	mcp.AddTool(server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var zero Out
		// Do not ask a human about a call that cannot succeed.
		if err := b.checkOracle(in.compartment()); err != nil {
			return nil, zero, err
		}
		if err := b.Approver.Approve(ctx, tool.Name, in); err != nil {
			return nil, zero, fmt.Errorf("not approved: %w", err)
		}
		// The token may have expired, or the caller left, during the wait.
		if err := b.checkOracle(in.compartment()); err != nil {
			return nil, zero, err
		}
		if err := ctx.Err(); err != nil {
			return nil, zero, err
		}
		return handler(ctx, req, in)
	})
}

// enforce checks every tool call before any handler, registered or not, sees it.
func (b *Broker) enforce(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		tool := ""
		if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && params != nil {
			tool = params.Name
		}
		if err := b.Policy.Authorize(tool); err != nil {
			b.Audit.Info("tool_call", "tool", tool, "decision", "deny", "reason", err.Error())
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: "denied by policy: " + err.Error()}},
			}, nil
		}
		// Arguments are not logged: they come from the agent and may hold secrets.
		b.Audit.Info("tool_call", "tool", tool, "decision", "allow")
		result, err := next(ctx, method, req)
		failed := err != nil
		if r, ok := result.(*mcp.CallToolResult); ok && r != nil && r.IsError {
			failed = true
		}
		b.Audit.Info("tool_result", "tool", tool, "failed", failed)
		return result, err
	}
}

// NewServer registers the tools behind the policy check.
func (b *Broker) NewServer() *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "sandnix-mcp-server", Version: "v0.3.0"},
		nil,
	)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "ping",
		Description: "Check whether the sandnix MCP server is reachable.",
	}, Ping)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "oci_list_instances",
		Description: "List instances in a nichika compartment (mock data).",
	}, b.listInstances)
	addDestructiveTool(b, server, &mcp.Tool{
		Name:        "oci_stop_instance",
		Description: "Stop an instance in a nichika compartment (mock). Waits for human approval.",
	}, b.stopInstance)
	server.AddReceivingMiddleware(b.enforce)
	return server
}
