package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Broker holds what the tools need. The zero Policy denies every call.
type Broker struct {
	Policy Policy
	// Workload is nil if no workload is connected.
	Workload Workload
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

func (b *Broker) stopInstance(ctx context.Context, _ *mcp.CallToolRequest, in StopInstanceInput) (*mcp.CallToolResult, StopInstanceOutput, error) {
	if err := b.checkOracle(in.Compartment); err != nil {
		return nil, StopInstanceOutput{}, err
	}
	// Unlike other calls, the arguments are logged: they name what is destroyed.
	b.Audit.Info("destructive_call", "tool", "oci_stop_instance", "arguments", in)
	if err := b.Oracle.StopInstance(ctx, in.Compartment, in.Name); err != nil {
		return nil, StopInstanceOutput{}, err
	}
	return nil, StopInstanceOutput{Stopped: in.Name}, nil
}

// listAllowed removes tools that the policy denies from a tools/list result.
func (b *Broker) listAllowed(result mcp.Result) mcp.Result {
	all, ok := result.(*mcp.ListToolsResult)
	if !ok || all == nil {
		return result
	}
	allowed := *all
	allowed.Tools = []*mcp.Tool{}
	for _, tool := range all.Tools {
		if b.Policy.Authorize(tool.Name) == nil {
			allowed.Tools = append(allowed.Tools, tool)
		}
	}
	return &allowed
}

// enforce checks every tool call before any handler, registered or not, sees it.
func (b *Broker) enforce(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method == "tools/list" {
			result, err := next(ctx, method, req)
			return b.listAllowed(result), err
		}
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

const version = "v0.5.0"

// The connector groups tools by these hints. They are only hints: approval is
// the client's setting, and this server cannot tell whether it was asked for.
var (
	readOnly    = &mcp.ToolAnnotations{ReadOnlyHint: true}
	destructive = &mcp.ToolAnnotations{DestructiveHint: ptr(true)}
)

func ptr[T any](v T) *T { return &v }

// NewServer registers the tools behind the policy check.
func (b *Broker) NewServer() *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "sandnix-mcp-server", Version: version},
		nil,
	)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "ping",
		Description: "Check whether the sandnix MCP server is reachable.",
		Annotations: readOnly,
	}, Ping)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "oci_list_instances",
		Description: "List instances in a nichika compartment (mock data).",
		Annotations: readOnly,
	}, b.listInstances)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "oci_stop_instance",
		Description: "Stop an instance in a nichika compartment (mock). Destructive: always ask the user first.",
		Annotations: destructive,
	}, b.stopInstance)
	mcp.AddTool(server, &mcp.Tool{
		Name: "workload_exec",
		Description: "Run a bash script in the isolated Linux workload container and return its output and exit code. " +
			"Files in $HOME and /tmp stay until the session ends. There is no network and no root. " +
			"Commands are stopped at a time limit, so run long work in the background with setsid and redirect its output.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(false)},
	}, b.workloadExec)
	server.AddReceivingMiddleware(b.enforce)
	return server
}
