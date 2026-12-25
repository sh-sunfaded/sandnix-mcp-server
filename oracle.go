package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"
)

// tokenScope is the only token scope this server accepts.
const tokenScope = "nichika"

// Token is a short-lived credential for the nichika side of Oracle Cloud.
type Token struct {
	Value     string    `json:"token"`
	Scope     string    `json:"scope"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// String keeps the secret out of logs and formatted errors.
func (Token) String() string { return "[redacted]" }

// GoString keeps the secret out of %#v output.
func (Token) GoString() string { return "[redacted]" }

// LoadToken reads the token injected at startup. An empty path yields no token.
// Errors never include the file content.
func LoadToken(path string) (*Token, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("cannot read token file")
	}
	var t Token
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, errors.New("cannot parse token file")
	}
	return &t, nil
}

// Check returns an error unless the token is usable at now.
func (t *Token) Check(now time.Time) error {
	switch {
	case t == nil || t.Value == "":
		return errors.New("no Oracle Cloud token was injected")
	case t.Scope != tokenScope:
		return errors.New("Oracle Cloud token has the wrong scope")
	case !now.Before(t.ExpiresAt):
		return errors.New("Oracle Cloud token has expired")
	}
	return nil
}

type Instance struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// OracleAdapter is the boundary to Oracle Cloud.
type OracleAdapter interface {
	ListInstances(ctx context.Context, compartment string) ([]Instance, error)
	StopInstance(ctx context.Context, compartment, name string) error
}

// mockOracle returns fixed data and never opens a connection.
type mockOracle struct{}

func (mockOracle) ListInstances(context.Context, string) ([]Instance, error) {
	return []Instance{{Name: "mock-instance-1", State: "RUNNING"}}, nil
}

func (mockOracle) StopInstance(context.Context, string, string) error {
	return nil
}
