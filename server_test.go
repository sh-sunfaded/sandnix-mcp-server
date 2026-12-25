package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const canary = "canary-secret-value"

// spyOracle records whether a destructive call reached the adapter.
type spyOracle struct {
	mockOracle
	stopped bool
}

func (s *spyOracle) StopInstance(context.Context, string, string) error {
	s.stopped = true
	return nil
}

type allowApprover struct{}

func (allowApprover) Approve(context.Context, string, any) error { return nil }

func validToken() *Token {
	return &Token{Value: canary, Scope: tokenScope, ExpiresAt: time.Now().Add(time.Hour)}
}

func TestToolCalls(t *testing.T) {
	policy := Policy{
		Version:             1,
		AllowedTools:        []string{"ping", "oci_list_instances", "oci_stop_instance"},
		AllowedCompartments: []string{"nichika"},
	}
	expired := validToken()
	expired.ExpiresAt = time.Now().Add(-time.Second)
	wrongScope := validToken()
	wrongScope.Scope = "operations"

	list := func(c string) map[string]any { return map[string]any{"compartment": c} }
	stop := map[string]any{"compartment": "nichika", "name": "mock-instance-1"}

	tests := []struct {
		name     string
		policy   Policy
		approver Approver
		token    *Token
		tool     string
		args     map[string]any
		wantErr  string // empty means the call must succeed
		stopped  bool
	}{
		{name: "ping", policy: policy, tool: "ping"},
		{name: "empty policy denies ping", tool: "ping", wantErr: "not in the allowlist"},
		{name: "registered but not allowed", policy: Policy{AllowedTools: []string{"ping"}}, token: validToken(), tool: "oci_list_instances", args: list("nichika"), wantErr: "not in the allowlist"},
		{name: "unknown tool", policy: policy, tool: "shell_exec", wantErr: "not in the allowlist"},
		{name: "list", policy: policy, token: validToken(), tool: "oci_list_instances", args: list("nichika")},
		{name: "operations compartment", policy: policy, token: validToken(), tool: "oci_list_instances", args: list("operations"), wantErr: "compartment is not in the allowlist"},
		{name: "no token", policy: policy, tool: "oci_list_instances", args: list("nichika"), wantErr: "no Oracle Cloud token"},
		{name: "expired token", policy: policy, token: expired, tool: "oci_list_instances", args: list("nichika"), wantErr: "expired"},
		{name: "wrong scope", policy: policy, token: wrongScope, tool: "oci_list_instances", args: list("nichika"), wantErr: "wrong scope"},
		{name: "destructive without approval", policy: policy, token: validToken(), tool: "oci_stop_instance", args: stop, wantErr: "human approval is required"},
		{name: "destructive in operations compartment", policy: policy, approver: allowApprover{}, token: validToken(), tool: "oci_stop_instance", args: map[string]any{"compartment": "operations", "name": "x"}, wantErr: "compartment is not in the allowlist"},
		{name: "destructive without token", policy: policy, approver: allowApprover{}, tool: "oci_stop_instance", args: stop, wantErr: "no Oracle Cloud token"},
		{name: "destructive but not allowed", policy: Policy{AllowedTools: []string{"ping"}}, approver: allowApprover{}, token: validToken(), tool: "oci_stop_instance", args: stop, wantErr: "not in the allowlist"},
		{name: "destructive with approval", policy: policy, approver: allowApprover{}, token: validToken(), tool: "oci_stop_instance", args: stop, stopped: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			var audit bytes.Buffer
			oracle := &spyOracle{}
			approver := tt.approver
			if approver == nil {
				approver = denyApprover{}
			}
			b := &Broker{Policy: tt.policy, Approver: approver, Token: tt.token, Oracle: oracle, Audit: slog.New(slog.NewJSONHandler(&audit, nil))}

			serverT, clientT := mcp.NewInMemoryTransports()
			ss, err := b.NewServer().Connect(ctx, serverT, nil)
			if err != nil {
				t.Fatal(err)
			}
			cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientT, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tt.tool, Arguments: tt.args})
			if err != nil {
				t.Fatal(err)
			}
			cs.Close()
			ss.Wait()

			text := ""
			for _, c := range res.Content {
				if tc, ok := c.(*mcp.TextContent); ok {
					text += tc.Text
				}
			}
			if res.IsError != (tt.wantErr != "") || !strings.Contains(text, tt.wantErr) {
				t.Errorf("IsError = %v, text = %q, want error %q", res.IsError, text, tt.wantErr)
			}
			if oracle.stopped != tt.stopped {
				t.Errorf("stopped = %v, want %v", oracle.stopped, tt.stopped)
			}
			if !strings.Contains(audit.String(), tt.tool) {
				t.Errorf("audit log does not mention %q: %s", tt.tool, audit.String())
			}
			if strings.Contains(audit.String()+text, canary) {
				t.Error("token leaked")
			}
		})
	}
}

func TestLoadPolicy(t *testing.T) {
	if p, err := LoadPolicy(""); err != nil || p.Authorize("ping") == nil {
		t.Errorf("missing policy must deny: %v", err)
	}
	for name, content := range map[string]string{
		"typo":        `{"version":1,"allowedTool":["ping"]}`,
		"bad version": `{"version":2}`,
		"negative":    `{"version":1,"approvalTimeoutSeconds":-1}`,
		"not json":    `x`,
	} {
		path := filepath.Join(t.TempDir(), "policy.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadPolicy(path); err == nil {
			t.Errorf("%s: policy was accepted", name)
		}
	}
}

func TestTokenIsNotPrinted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token.json")
	if err := os.WriteFile(path, []byte(canary), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadToken(path)
	if err == nil || strings.Contains(err.Error(), canary) {
		t.Errorf("unexpected error: %v", err)
	}
	tok := validToken()
	if s := fmt.Sprintf("%v %+v %#v %s", tok, *tok, *tok, tok); strings.Contains(s, canary) {
		t.Errorf("token printed: %s", s)
	}
}
