package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxCommandBytes = 64 << 10
	maxOutputBytes  = 64 << 10
	// maxExecTime is below the gateway's write timeout. The supervisor stops
	// the command itself earlier.
	maxExecTime = 110 * time.Second
)

// Workload runs shell commands in the isolated workload container.
type Workload interface {
	Exec(ctx context.Context, command string) (ExecOutput, error)
}

type ExecInput struct {
	Command string `json:"command" jsonschema:"bash script to run"`
}

type ExecOutput struct {
	Output    string `json:"output" jsonschema:"stdout and stderr, interleaved"`
	ExitCode  int    `json:"exitCode" jsonschema:"124 or 137 means that the time limit was reached"`
	Truncated bool   `json:"truncated" jsonschema:"whether the end of the output was dropped"`
}

// socketWorkload reaches the supervisor, which runs one command per
// connection: it reads the command until EOF, then sends the output, a newline
// and the exit code.
type socketWorkload struct{ path string }

func (s socketWorkload) Exec(ctx context.Context, command string) (ExecOutput, error) {
	ctx, cancel := context.WithTimeout(ctx, maxExecTime)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", s.path)
	if err != nil {
		return ExecOutput{}, errors.New("the workload is not reachable")
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	if _, err := io.WriteString(conn, command); err != nil {
		return ExecOutput{}, errors.New("sending the command failed")
	}
	if err := conn.(*net.UnixConn).CloseWrite(); err != nil {
		return ExecOutput{}, errors.New("sending the command failed")
	}
	var out headAndTail
	if _, err := io.Copy(&out, conn); err != nil {
		return ExecOutput{}, errors.New("the connection to the workload broke")
	}
	return out.result()
}

// headAndTail keeps the start of a stream, and its end for the exit code.
type headAndTail struct {
	head, tail []byte
	size       int
}

const tailBytes = 8 // a newline and an exit code

func (h *headAndTail) Write(p []byte) (int, error) {
	h.size += len(p)
	h.head = append(h.head, p[:min(len(p), maxOutputBytes+tailBytes-len(h.head))]...)
	h.tail = append(h.tail, p[max(0, len(p)-tailBytes):]...)
	h.tail = h.tail[max(0, len(h.tail)-tailBytes):]
	return len(p), nil
}

func (h *headAndTail) result() (ExecOutput, error) {
	i := bytes.LastIndexByte(h.tail, '\n')
	code, err := strconv.Atoi(string(h.tail[i+1:]))
	if i < 0 || err != nil {
		return ExecOutput{}, errors.New("the workload sent no exit code")
	}
	length := h.size - len(h.tail) + i
	output := h.head[:min(length, maxOutputBytes)]
	return ExecOutput{
		Output:    strings.ToValidUTF8(string(output), "\uFFFD"),
		ExitCode:  code,
		Truncated: length > maxOutputBytes,
	}, nil
}

func (b *Broker) workloadExec(ctx context.Context, _ *mcp.CallToolRequest, in ExecInput) (*mcp.CallToolResult, ExecOutput, error) {
	if b.Workload == nil {
		return nil, ExecOutput{}, errors.New("no workload is connected")
	}
	if in.Command == "" || len(in.Command) > maxCommandBytes || strings.ContainsRune(in.Command, 0) {
		return nil, ExecOutput{}, fmt.Errorf("the command must have 1 to %d bytes and no NUL", maxCommandBytes)
	}
	// The command may hold secrets, so only its digest is logged.
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(in.Command)))
	b.Audit.Info("workload_exec", "commandSha256", digest, "bytes", len(in.Command))
	out, err := b.Workload.Exec(ctx, in.Command)
	if err != nil {
		return nil, ExecOutput{}, err
	}
	b.Audit.Info("workload_exit", "commandSha256", digest, "exitCode", out.ExitCode)
	return nil, out, nil
}
