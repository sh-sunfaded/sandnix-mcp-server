package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Approver asks a human to approve a destructive call. It returns nil only if
// a human approved exactly this call. The decision must come from outside the
// MCP connection; the calling agent cannot supply it.
type Approver interface {
	Approve(ctx context.Context, tool string, arguments any) error
}

// denyApprover is used when no approval channel is configured.
type denyApprover struct{}

func (denyApprover) Approve(context.Context, string, any) error {
	return errors.New("human approval is required and no approval channel is configured")
}

// approvalRequest is what the human sees.
type approvalRequest struct {
	ID        string    `json:"id"`
	Tool      string    `json:"tool"`
	Arguments any       `json:"arguments"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// approvalDecision is what the human's tool writes back.
type approvalDecision struct {
	// RequestSHA256 is the digest of the request file that the human saw.
	RequestSHA256 string `json:"requestSha256"`
	Decision      string `json:"decision"`
	By            string `json:"by"`
}

// fileApprover exchanges files with a human outside the container. It writes
// Dir/requests/ID.json and waits for Dir/decisions/ID.json. The supervisor
// mounts decisions read-only here, and neither directory in the workload.
type fileApprover struct {
	Dir     string
	Timeout time.Duration
	Poll    time.Duration
	Audit   *slog.Logger

	// pending allows one request at a time, so an agent cannot flood the human.
	pending sync.Mutex
}

func (a *fileApprover) Approve(ctx context.Context, tool string, arguments any) error {
	if !a.pending.TryLock() {
		return errors.New("another call is already waiting for human approval")
	}
	defer a.pending.Unlock()

	var random [8]byte
	rand.Read(random[:]) // never fails since Go 1.24
	now := time.Now().UTC().Truncate(time.Second)
	req := approvalRequest{
		ID:        hex.EncodeToString(random[:]),
		Tool:      tool,
		Arguments: arguments,
		CreatedAt: now,
		ExpiresAt: now.Add(a.Timeout),
	}
	data, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode approval request: %w", err)
	}

	path := filepath.Join(a.Dir, "requests", req.ID+".json")
	defer os.Remove(path)
	if err := writeFileAtomic(path, data); err != nil {
		return errors.New("cannot write the approval request")
	}
	// Unlike other calls, the arguments are logged: they name what is destroyed.
	log := a.Audit.With("id", req.ID, "tool", tool, "arguments", arguments)
	log.Info("approval_requested")

	decision, err := a.wait(ctx, req)
	if err == nil {
		sum := sha256.Sum256(data)
		switch {
		case decision.RequestSHA256 != hex.EncodeToString(sum[:]):
			err = errors.New("the approval decision does not match the request")
		case decision.Decision != "approve":
			err = errors.New("a human denied the request")
		}
	}
	if err != nil {
		log.Info("approval_result", "decision", "deny", "by", decision.By, "reason", err.Error())
		return err
	}
	log.Info("approval_result", "decision", "approve", "by", decision.By)
	return nil
}

// wait polls for the decision until the request expires or ctx ends.
func (a *fileApprover) wait(ctx context.Context, req approvalRequest) (approvalDecision, error) {
	var d approvalDecision
	ctx, cancel := context.WithTimeout(ctx, time.Until(req.ExpiresAt))
	defer cancel()
	ticker := time.NewTicker(a.Poll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return d, errors.New("human approval timed out")
			}
			return d, errors.New("the call was cancelled before a human decided")
		case <-ticker.C:
		}
		data, err := os.ReadFile(filepath.Join(a.Dir, "decisions", req.ID+".json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return d, errors.New("cannot read the approval decision")
		}
		// select picks at random when both cases are ready.
		if ctx.Err() != nil {
			continue
		}
		if err := json.Unmarshal(data, &d); err != nil {
			return approvalDecision{}, errors.New("cannot parse the approval decision")
		}
		return d, nil
	}
}

// writeFileAtomic makes the complete file appear at once. The file is readable
// by the human's user; the supervisor keeps the parent directory private.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	defer os.Remove(tmp)
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
