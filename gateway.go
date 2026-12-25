package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// minGatewayTokenLength rejects tokens that could be guessed.
const minGatewayTokenLength = 32

// Gateway serves a broker, reached over another transport, as authenticated
// Streamable HTTP over TLS. It holds no policy and no Oracle Cloud token: the
// broker decides on every call.
type Gateway struct {
	Broker *mcp.ClientSession
	// TokenHash is the SHA-256 digest of the bearer token clients must send.
	TokenHash [sha256.Size]byte
	Log       *slog.Logger

	mu          sync.Mutex
	lastFailure time.Time
	unlogged    int
}

// logAuthFailure writes at most one line per second, so that strangers cannot
// fill the disk through the audit log.
func (g *Gateway) logAuthFailure() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if time.Since(g.lastFailure) < time.Second {
		g.unlogged++
		return
	}
	g.Log.Info("auth_failed", "unloggedBefore", g.unlogged)
	g.lastFailure, g.unlogged = time.Now(), 0
}

// LoadGatewayToken reads the bearer token and returns its digest. Errors never
// include the file content.
func LoadGatewayToken(path string) ([sha256.Size]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return [sha256.Size]byte{}, errors.New("cannot read the gateway token file")
	}
	token := strings.TrimSpace(string(data))
	if len(token) < minGatewayTokenLength || len(strings.Fields(token)) != 1 {
		return [sha256.Size]byte{}, fmt.Errorf("the gateway token must be one word of at least %d characters", minGatewayTokenLength)
	}
	return sha256.Sum256([]byte(token)), nil
}

func (g *Gateway) verifyToken(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	hash := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(hash[:], g.TokenHash[:]) != 1 {
		g.logAuthFailure()
		return nil, auth.ErrInvalidToken
	}
	return &auth.TokenInfo{UserID: "connector"}, nil
}

// forward sends tool requests to the broker unchanged, including calls of
// unknown tools, so that the broker denies and audits them.
func (g *Gateway) forward(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch params := req.GetParams().(type) {
		case *mcp.CallToolParamsRaw:
			out := &mcp.CallToolParams{Name: params.Name}
			if len(params.Arguments) > 0 {
				out.Arguments = params.Arguments
			}
			return g.Broker.CallTool(ctx, out)
		case *mcp.ListToolsParams:
			out := &mcp.ListToolsParams{}
			if params != nil {
				out.Cursor = params.Cursor
			}
			return g.Broker.ListTools(ctx, out)
		}
		return next(ctx, method, req)
	}
}

// lenient answers what the checks that Mistral documents for connectors send,
// and the SDK refuses: requests without the full Accept header, and a plain GET
// that only tests the token. Clients that ask for an event stream get the
// SDK's answer.
func lenient(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == http.MethodPost:
			req.Header.Set("Accept", "application/json, text/event-stream")
		case req.Method == http.MethodGet && !strings.Contains(req.Header.Get("Accept"), "text/event-stream"):
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, req)
	})
}

// Handler serves /mcp. Every request needs the bearer token.
func (g *Gateway) Handler() http.Handler {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "sandnix-mcp-gateway", Version: version},
		&mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}},
	)
	server.AddReceivingMiddleware(g.forward)
	streamable := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		// The broker keeps no state between calls, so neither does the gateway.
		&mcp.StreamableHTTPOptions{
			Stateless:                    true,
			JSONResponse:                 true,
			MaxRequestBodyBytes:          1 << 20,
			PropagateRequestCancellation: true,
		},
	)
	requireToken := auth.RequireBearerToken(g.verifyToken, &auth.RequireBearerTokenOptions{
		// The token is static; it is replaced by restarting the gateway.
		AllowMissingExpiration: true,
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp", requireToken(http.NewCrossOriginProtection().Handler(lenient(streamable))))
	return mux
}

// Serve accepts TLS connections until ctx ends or the broker goes away.
func (g *Gateway) Serve(ctx context.Context, listener net.Listener, cert tls.Certificate) error {
	server := &http.Server{
		Handler:           g.Handler(),
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(g.Log.Handler(), slog.LevelWarn),
	}
	served := make(chan error, 1)
	go func() { served <- server.ServeTLS(listener, "", "") }()
	brokerGone := make(chan struct{})
	go func() { g.Broker.Wait(); close(brokerGone) }()

	var err error
	select {
	case err = <-served:
		return err
	case <-brokerGone:
		err = errors.New("the broker connection closed")
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server.Shutdown(shutdown)
	return err
}

// runGateway speaks MCP as a client on stdin and stdout, where the supervisor
// connects the broker, and serves HTTPS.
func runGateway(ctx context.Context, log *slog.Logger) error {
	tokenHash, err := LoadGatewayToken(os.Getenv("SANDNIX_GATEWAY_TOKEN_FILE"))
	if err != nil {
		return err
	}
	// There is no plain HTTP mode: without a certificate the gateway fails.
	cert, err := tls.LoadX509KeyPair(os.Getenv("SANDNIX_TLS_CERT_FILE"), os.Getenv("SANDNIX_TLS_KEY_FILE"))
	if err != nil {
		return fmt.Errorf("load the TLS certificate: %w", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "sandnix-mcp-gateway", Version: version}, nil)
	broker, err := client.Connect(ctx, &mcp.StdioTransport{}, nil)
	if err != nil {
		return fmt.Errorf("connect to the broker: %w", err)
	}
	defer broker.Close()
	// A socket, so that the gateway's container needs no network. The directory
	// that holds it decides who can connect; the client still needs the token.
	socket := os.Getenv("SANDNIX_GATEWAY_SOCKET")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(socket, 0o666); err != nil {
		return err
	}
	log.Info("gateway_listening")
	return (&Gateway{Broker: broker, TokenHash: tokenHash, Log: log}).Serve(ctx, listener, cert)
}
