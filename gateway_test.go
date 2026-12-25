package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const gatewayToken = "test-gateway-token-0123456789abcdef"

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(req)
}

// startGateway serves a broker with the policy over TLS. The audit log may be
// read after stop returns.
func startGateway(t *testing.T, policy Policy) (url string, tlsClient *http.Client, oracle *spyOracle, audit *bytes.Buffer, stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	audit = &bytes.Buffer{}
	log := slog.New(slog.NewJSONHandler(audit, nil))
	oracle = &spyOracle{}
	broker := &Broker{Policy: policy, Token: validToken(), Oracle: oracle, Audit: log}
	serverSide, clientSide := mcp.NewInMemoryTransports()
	brokerSession, err := broker.NewServer().Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "gateway"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}

	// httptest only lends its certificate.
	lender := httptest.NewTLSServer(nil)
	cert := lender.TLS.Certificates[0]
	roots := x509.NewCertPool()
	roots.AddCert(lender.Certificate())
	lender.Close()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gateway := &Gateway{Broker: session, TokenHash: sha256.Sum256([]byte(gatewayToken)), Log: log}
	served := make(chan error, 1)
	go func() { served <- gateway.Serve(ctx, listener, cert) }()
	stopped := false
	stop = func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		err := <-served
		session.Close()
		brokerSession.Wait()
		return err
	}
	t.Cleanup(func() { stop() })
	tlsClient = &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}},
		Timeout:   10 * time.Second,
	}
	return "https://" + listener.Addr().String() + "/mcp", tlsClient, oracle, audit, stop
}

func TestGatewayForwardsToBroker(t *testing.T) {
	ctx := context.Background()
	url, tlsClient, oracle, audit, stop := startGateway(t, Policy{
		AllowedTools:        []string{"ping", "oci_stop_instance"},
		AllowedCompartments: []string{"nichika"},
	})
	authorized := *tlsClient
	authorized.Transport = bearer{gatewayToken, tlsClient.Transport}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: url, HTTPClient: &authorized}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*mcp.ToolAnnotations{}
	for _, tool := range tools.Tools {
		got[tool.Name] = tool.Annotations
	}
	if len(got) != 2 || got["ping"] == nil || got["oci_stop_instance"] == nil {
		t.Fatalf("listed tools = %v, want only the allowed ones, with annotations", got)
	}
	if !got["ping"].ReadOnlyHint {
		t.Error("ping is not marked read-only")
	}
	if a := got["oci_stop_instance"]; a.ReadOnlyHint || a.DestructiveHint == nil || !*a.DestructiveHint {
		t.Errorf("oci_stop_instance is not marked destructive: %+v", a)
	}

	call := func(tool string, args map[string]any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}
	if text, isError := call("ping", nil); isError || !strings.Contains(text, "pong") {
		t.Errorf("ping = %q", text)
	}
	for _, tool := range []string{"oci_list_instances", "shell_exec"} {
		if text, isError := call(tool, map[string]any{"compartment": "nichika"}); !isError || !strings.Contains(text, "not in the allowlist") {
			t.Errorf("%s = %q, want a denial by the broker", tool, text)
		}
	}
	if text, isError := call("oci_stop_instance", map[string]any{"compartment": "operations", "name": "x"}); !isError || oracle.stopped {
		t.Errorf("stop in operations = %q", text)
	}
	if text, isError := call("oci_stop_instance", map[string]any{"compartment": "nichika", "name": "x"}); isError || !oracle.stopped {
		t.Errorf("stop in nichika = %q", text)
	}

	cs.Close()
	if err := stop(); err != nil {
		t.Errorf("Serve = %v", err)
	}
	for _, want := range []string{"shell_exec", `"msg":"destructive_call"`} {
		if !strings.Contains(audit.String(), want) {
			t.Errorf("audit log lacks %s: %s", want, audit)
		}
	}
	if strings.Contains(audit.String(), gatewayToken) || strings.Contains(audit.String(), canary) {
		t.Error("token leaked")
	}
}

// The checks that Mistral documents for custom connectors, as curl sends them:
// https://docs.mistral.ai/vibe/work/web/connectors/mcp-connectors
func TestGatewayPassesVibeWorkChecks(t *testing.T) {
	url, client, _, _, _ := startGateway(t, Policy{AllowedTools: []string{"ping"}})
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`
	for _, tt := range []struct {
		name, method, token, accept, body string
		status                            int
		want                              string
	}{
		{"handshake", "POST", gatewayToken, "*/*", initialize, 200, `"result"`},
		{"handshake without Accept", "POST", gatewayToken, "", initialize, 200, `"result"`},
		{"handshake for JSON only", "POST", gatewayToken, "application/json", initialize, 200, `"result"`},
		{"valid key", "GET", gatewayToken, "*/*", "", 200, ""},
		{"wrong key", "GET", strings.Repeat("x", 40), "*/*", "", 401, ""},
		{"no key", "HEAD", "", "*/*", "", 401, ""},
		{"no event stream", "GET", gatewayToken, "text/event-stream", "", 405, ""},
	} {
		req, _ := http.NewRequest(tt.method, url, strings.NewReader(tt.body))
		req.Header.Set("Content-Type", "application/json")
		if tt.token != "" {
			req.Header.Set("Authorization", "Bearer "+tt.token)
		}
		if tt.accept != "" {
			req.Header.Set("Accept", tt.accept)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != tt.status || !strings.Contains(string(body), tt.want) {
			t.Errorf("%s: status %d, body %q; want %d with %q", tt.name, res.StatusCode, body, tt.status, tt.want)
		}
		// Without a key, it would announce OAuth, which this gateway does not offer.
		if tt.token == "" && res.Header.Get("WWW-Authenticate") != "" {
			t.Errorf("%s: sent WWW-Authenticate", tt.name)
		}
	}
}

func TestGatewayRejects(t *testing.T) {
	url, client, oracle, audit, stop := startGateway(t, Policy{AllowedTools: []string{"oci_stop_instance"}, AllowedCompartments: []string{"nichika"}})
	const stopCall = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"oci_stop_instance","arguments":{"compartment":"nichika","name":"x"}}}`
	do := func(url, authorization, origin string) int {
		t.Helper()
		req, _ := http.NewRequest("POST", url, strings.NewReader(stopCall))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	for name, authorization := range map[string]string{
		"none":         "",
		"wrong token":  "Bearer " + strings.Repeat("x", 40),
		"empty token":  "Bearer ",
		"prefix only":  "Bearer " + gatewayToken[:20],
		"basic scheme": "Basic " + gatewayToken,
	} {
		if code := do(url, authorization, ""); code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, code)
		}
	}
	if code := do(url, "Bearer "+gatewayToken, "https://evil.example"); code != http.StatusForbidden {
		t.Errorf("cross-origin: status %d, want 403", code)
	}
	if code := do(strings.TrimSuffix(url, "mcp"), "Bearer "+gatewayToken, ""); code != http.StatusNotFound {
		t.Errorf("other path: status %d, want 404", code)
	}
	if code := do(strings.Replace(url, "https:", "http:", 1), "Bearer "+gatewayToken, ""); code != http.StatusBadRequest {
		t.Errorf("plain HTTP: status %d, want 400", code)
	}
	stop()
	if oracle.stopped {
		t.Error("a rejected request reached the broker")
	}
	if strings.Contains(audit.String(), gatewayToken[:20]) {
		t.Error("token leaked")
	}
}

func TestAuthFailuresAreThrottled(t *testing.T) {
	var log bytes.Buffer
	gateway := &Gateway{Log: slog.New(slog.NewJSONHandler(&log, nil))}
	for range 100 {
		gateway.logAuthFailure()
	}
	gateway.lastFailure = time.Now().Add(-time.Minute)
	gateway.logAuthFailure()
	if lines := strings.Count(log.String(), "\n"); lines != 2 || !strings.Contains(log.String(), `"unloggedBefore":99`) {
		t.Errorf("logged: %s", log.String())
	}
}

func TestGatewayStopsWithBroker(t *testing.T) {
	server, client := mcp.NewInMemoryTransports()
	broker, err := (&Broker{Audit: slog.New(slog.DiscardHandler)}).NewServer().Connect(context.Background(), server, nil)
	if err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "gateway"}, nil).Connect(context.Background(), client, nil)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	gateway := &Gateway{Broker: session, Log: slog.New(slog.DiscardHandler)}
	go func() { served <- gateway.Serve(context.Background(), listener, tls.Certificate{}) }()
	broker.Close()
	select {
	case err := <-served:
		if err == nil {
			t.Error("Serve returned no error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway kept serving without a broker")
	}
}

func TestLoadGatewayToken(t *testing.T) {
	load := func(content string) error {
		path := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadGatewayToken(path)
		return err
	}
	if err := load(gatewayToken + "\n"); err != nil {
		t.Error(err)
	}
	if _, err := LoadGatewayToken(""); err == nil {
		t.Error("a missing token was accepted")
	}
	for _, bad := range []string{"", "short-token", gatewayToken + " " + gatewayToken} {
		if err := load(bad); err == nil || (bad != "" && strings.Contains(err.Error(), bad)) {
			t.Errorf("token %q: error %v", bad, err)
		}
	}
}
