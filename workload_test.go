package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeSupervisor answers each connection with reply(command).
func fakeSupervisor(t *testing.T, reply func(string) string) socketWorkload {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			command, _ := io.ReadAll(conn)
			io.WriteString(conn, reply(string(command)))
			conn.Close()
		}
	}()
	return socketWorkload{path}
}

func TestSocketWorkload(t *testing.T) {
	big := strings.Repeat("a", maxOutputBytes)
	for _, tt := range []struct {
		name, reply string
		want        ExecOutput
		wantErr     bool
	}{
		{name: "output", reply: "hi\n\n0", want: ExecOutput{Output: "hi\n"}},
		{name: "no output", reply: "\n3", want: ExecOutput{ExitCode: 3}},
		{name: "output that looks like a code", reply: "\n0\n0\n137", want: ExecOutput{Output: "\n0\n0", ExitCode: 137}},
		{name: "exactly the limit", reply: big + "\n0", want: ExecOutput{Output: big}},
		{name: "one over the limit", reply: big + "b\n0", want: ExecOutput{Output: big, Truncated: true}},
		{name: "far over the limit", reply: big + big + "\n7", want: ExecOutput{Output: big, ExitCode: 7, Truncated: true}},
		{name: "invalid UTF-8", reply: "\xff\n0", want: ExecOutput{Output: "\uFFFD"}},
		{name: "cut off", reply: "partial", wantErr: true},
		{name: "nothing", reply: "", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fakeSupervisor(t, func(string) string { return tt.reply }).Exec(context.Background(), "x")
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("got code %d, truncated %v, %d bytes, error %v", got.ExitCode, got.Truncated, len(got.Output), err)
			}
		})
	}
}

func TestWorkloadExecTool(t *testing.T) {
	ctx := context.Background()
	echo := fakeSupervisor(t, func(command string) string { return command + "\n0" })
	call := func(broker *Broker, command string) (string, bool) {
		t.Helper()
		server, client := mcp.NewInMemoryTransports()
		if _, err := broker.NewServer().Connect(ctx, server, nil); err != nil {
			t.Fatal(err)
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, client, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer cs.Close()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "workload_exec", Arguments: map[string]any{"command": command}})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}
	var audit bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&audit, nil))
	allowed := Policy{AllowedTools: []string{"workload_exec"}}

	if text, isError := call(&Broker{Policy: allowed, Workload: echo, Audit: log}, "echo "+canary); isError || !strings.Contains(text, canary) {
		t.Errorf("allowed: %q", text)
	}
	if !strings.Contains(audit.String(), "commandSha256") || strings.Contains(audit.String(), canary) {
		t.Errorf("audit log must hold the digest, not the command: %s", audit.String())
	}
	if text, isError := call(&Broker{Policy: Policy{AllowedTools: []string{"ping"}}, Workload: echo, Audit: log}, "id"); !isError || !strings.Contains(text, "not in the allowlist") {
		t.Errorf("not allowed: %q", text)
	}
	if text, isError := call(&Broker{Policy: allowed, Audit: log}, "id"); !isError || !strings.Contains(text, "no workload") {
		t.Errorf("no workload: %q", text)
	}
	for _, bad := range []string{"", "a\x00b", strings.Repeat("a", maxCommandBytes+1)} {
		if text, isError := call(&Broker{Policy: allowed, Workload: echo, Audit: log}, bad); !isError {
			t.Errorf("bad command of %d bytes ran: %q", len(bad), text)
		}
	}
}
