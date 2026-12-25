package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newFileApprover(t *testing.T, timeout time.Duration, audit *bytes.Buffer) *fileApprover {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"requests", "decisions"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return &fileApprover{Dir: dir, Timeout: timeout, Poll: time.Millisecond, Audit: slog.New(slog.NewJSONHandler(audit, nil))}
}

// waitForRequest returns the pending request and its raw content.
func waitForRequest(t *testing.T, a *fileApprover) (approvalRequest, []byte) {
	t.Helper()
	for range 2000 {
		paths, _ := filepath.Glob(filepath.Join(a.Dir, "requests", "*.json"))
		if len(paths) == 1 {
			if data, err := os.ReadFile(paths[0]); err == nil {
				var req approvalRequest
				if err := json.Unmarshal(data, &req); err != nil {
					t.Fatal(err)
				}
				return req, data
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no approval request appeared")
	return approvalRequest{}, nil
}

func decide(t *testing.T, a *fileApprover, id string, seen []byte, decision string) {
	t.Helper()
	sum := sha256.Sum256(seen)
	data, _ := json.Marshal(approvalDecision{RequestSHA256: hex.EncodeToString(sum[:]), Decision: decision, By: "tester"})
	if err := writeFileAtomic(filepath.Join(a.Dir, "decisions", id+".json"), data); err != nil {
		t.Fatal(err)
	}
}

func TestFileApprover(t *testing.T) {
	args := StopInstanceInput{Compartment: "nichika", Name: "mock-instance-1"}
	tests := []struct {
		name    string
		human   func(t *testing.T, a *fileApprover, req approvalRequest, seen []byte)
		timeout time.Duration
		wantErr string
	}{
		{name: "approve", timeout: time.Minute, human: func(t *testing.T, a *fileApprover, req approvalRequest, seen []byte) {
			decide(t, a, req.ID, seen, "approve")
		}},
		{name: "deny", timeout: time.Minute, wantErr: "denied", human: func(t *testing.T, a *fileApprover, req approvalRequest, seen []byte) {
			decide(t, a, req.ID, seen, "deny")
		}},
		{name: "unknown decision", timeout: time.Minute, wantErr: "denied", human: func(t *testing.T, a *fileApprover, req approvalRequest, seen []byte) {
			decide(t, a, req.ID, seen, "")
		}},
		{name: "other content", timeout: time.Minute, wantErr: "does not match", human: func(t *testing.T, a *fileApprover, req approvalRequest, seen []byte) {
			decide(t, a, req.ID, append(seen, ' '), "approve")
		}},
		{name: "malformed", timeout: time.Minute, wantErr: "cannot parse", human: func(t *testing.T, a *fileApprover, req approvalRequest, _ []byte) {
			if err := writeFileAtomic(filepath.Join(a.Dir, "decisions", req.ID+".json"), []byte("approve")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "decision for another request", timeout: 2 * time.Second, wantErr: "timed out", human: func(t *testing.T, a *fileApprover, _ approvalRequest, seen []byte) {
			decide(t, a, "0000000000000000", seen, "approve")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var audit bytes.Buffer
			a := newFileApprover(t, tt.timeout, &audit)
			done := make(chan error, 1)
			go func() { done <- a.Approve(context.Background(), "oci_stop_instance", args) }()
			req, seen := waitForRequest(t, a)
			if !strings.Contains(string(seen), `"arguments":{"compartment":"nichika","name":"mock-instance-1"}`) {
				t.Errorf("request does not show the arguments: %s", seen)
			}
			if err := a.Approve(context.Background(), "oci_stop_instance", args); err == nil || !strings.Contains(err.Error(), "already waiting") {
				t.Errorf("second request: %v", err)
			}
			tt.human(t, a, req, seen)
			err := <-done
			if (err == nil) != (tt.wantErr == "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
			if left, _ := filepath.Glob(filepath.Join(a.Dir, "requests", "*")); len(left) != 0 {
				t.Errorf("requests left behind: %v", left)
			}
			if !strings.Contains(audit.String(), "approval_requested") || !strings.Contains(audit.String(), "approval_result") {
				t.Errorf("audit log is incomplete: %s", audit.String())
			}
		})
	}
}

// TestDisconnectWithdrawsRequest checks that a late approval has no effect
// once the agent has gone.
func TestDisconnectWithdrawsRequest(t *testing.T) {
	ctx := context.Background()
	var audit bytes.Buffer
	a := newFileApprover(t, time.Minute, &audit)
	oracle := &spyOracle{}
	b := &Broker{
		Policy:   Policy{AllowedTools: []string{"oci_stop_instance"}, AllowedCompartments: []string{"nichika"}},
		Approver: a, Token: validToken(), Oracle: oracle, Audit: a.Audit,
	}
	serverT, clientT := mcp.NewInMemoryTransports()
	ss, err := b.NewServer().Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A raw connection, because the client's Close waits for its calls.
	conn, err := clientT.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"oci_stop_instance","arguments":{"compartment":"nichika","name":"x"}}}`,
	} {
		msg, err := jsonrpc.DecodeMessage([]byte(m))
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.Write(ctx, msg); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(m, `"id":1`) {
			if _, err := conn.Read(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	waitForRequest(t, a)
	conn.Close()

	done := make(chan struct{})
	go func() { ss.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the server kept waiting for approval after the client left")
	}
	if oracle.stopped {
		t.Error("instance was stopped")
	}
	if left, _ := filepath.Glob(filepath.Join(a.Dir, "requests", "*")); len(left) != 0 {
		t.Errorf("requests left behind: %v", left)
	}
}
