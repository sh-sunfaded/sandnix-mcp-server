package main

import (
	"context"
	"testing"
)

func TestPing(t *testing.T) {
	_, output, err := Ping(context.Background(), nil, PingInput{})
	if err != nil {
		t.Fatalf("Ping returned an error: %v", err)
	}
	if output.Pong != "pong" {
		t.Fatalf("Ping output = %q, want %q", output.Pong, "pong")
	}
}
