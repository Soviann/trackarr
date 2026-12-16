package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Soviann/trackarr/internal/version"
	"github.com/mark3labs/mcp-go/server"
)

func parseTimeoutEnv(raw string, fallback int) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	v, err := strconv.Atoi(trimmed)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(host)
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func validateHTTPConfig(listenAddr, authToken string) error {
	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("invalid -listen address %q: %w", listenAddr, err)
	}
	if !isLoopbackHost(host) && strings.TrimSpace(authToken) == "" {
		return fmt.Errorf("refusing non-loopback bind %q without -auth-token (or TRACKARR_MCP_AUTH_TOKEN)", listenAddr)
	}
	return nil
}

func bearerAuthMiddleware(expectedToken string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "Unauthorized: missing or invalid Bearer token", http.StatusUnauthorized)
			return
		}
		token := strings.TrimSpace(auth[len(prefix):])
		if token == "" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "Unauthorized: empty Bearer token", http.StatusUnauthorized)
			return
		}
		if expectedToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(expectedToken)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "Unauthorized: invalid Bearer token", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func main() {
	// Stdio Hygiene: Stdio MCP transports use stdin/stdout for JSON-RPC messages.
	// Any non-protocol output on stdout corrupts the communication frame.
	// Enforce all logs to stderr immediately at startup.
	log.SetOutput(os.Stderr)

	var (
		rawURL     string
		apiKey     string
		timeoutSec int
		showVer    bool
		transport  string
		listenAddr string
		authToken  string
	)

	defaultTimeout := parseTimeoutEnv(os.Getenv("TRACKARR_TIMEOUT"), 30)

	flag.StringVar(&rawURL, "url", "", "Trackarr server base URL (or env TRACKARR_URL)")
	flag.StringVar(&apiKey, "api-key", "", "Trackarr secret API key (or env TRACKARR_API_KEY)")
	flag.IntVar(&timeoutSec, "timeout", defaultTimeout, "HTTP request timeout in seconds (or env TRACKARR_TIMEOUT)")
	flag.StringVar(&transport, "transport", "", "MCP transport: stdio or http (or env TRACKARR_MCP_TRANSPORT, default: stdio)")
	flag.StringVar(&listenAddr, "listen", "", "HTTP listen address for -transport http (or env TRACKARR_MCP_LISTEN, default: 127.0.0.1:8090)")
	flag.StringVar(&authToken, "auth-token", "", "Bearer token required for -transport http (or env TRACKARR_MCP_AUTH_TOKEN)")
	flag.BoolVar(&showVer, "version", false, "Print version and exit")
	flag.BoolVar(&showVer, "v", false, "Print version and exit (shorthand)")

	flag.Parse()

	if showVer {
		fmt.Fprintf(os.Stderr, "trackarr-mcp version %s\n", version.Info())
		os.Exit(0)
	}

	// Environment variable fallback
	if rawURL == "" {
		rawURL = os.Getenv("TRACKARR_URL")
	}
	if rawURL == "" {
		rawURL = "http://127.0.0.1:8080"
	}

	if apiKey == "" {
		apiKey = os.Getenv("TRACKARR_API_KEY")
	}
	if apiKey == "" {
		fmt.Fprintln(os.Stderr, "error: TRACKARR_API_KEY is required (set TRACKARR_API_KEY env var or -api-key flag)")
		os.Exit(1)
	}

	if transport == "" {
		transport = os.Getenv("TRACKARR_MCP_TRANSPORT")
	}
	if transport == "" {
		transport = "stdio"
	}
	transport = strings.ToLower(strings.TrimSpace(transport))

	if listenAddr == "" {
		listenAddr = os.Getenv("TRACKARR_MCP_LISTEN")
	}
	if listenAddr == "" {
		listenAddr = "127.0.0.1:8090"
	}

	if authToken == "" {
		authToken = os.Getenv("TRACKARR_MCP_AUTH_TOKEN")
	}

	client := NewClient(rawURL, apiKey, time.Duration(timeoutSec)*time.Second)

	mcpServer := server.NewMCPServer(
		"trackarr",
		version.Version,
		server.WithResourceCapabilities(false, false),
		server.WithToolCapabilities(false),
		server.WithPromptCapabilities(false),
	)

	registerTools(mcpServer, client)
	registerResources(mcpServer, client)
	registerPrompts(mcpServer)

	switch transport {
	case "stdio":
		log.Printf("trackarr-mcp starting stdio transport (target: %s, version: %s)", strings.TrimRight(rawURL, "/"), version.Version)
		if err := server.ServeStdio(mcpServer); err != nil {
			log.Fatalf("server error: %v", err)
		}
	case "http":
		if err := validateHTTPConfig(listenAddr, authToken); err != nil {
			log.Fatalf("invalid http transport configuration: %v", err)
		}
		if err := serveHTTP(listenAddr, authToken, rawURL, mcpServer); err != nil {
			log.Fatalf("http server error: %v", err)
		}
	default:
		log.Fatalf("unsupported -transport %q (must be 'stdio' or 'http')", transport)
	}
}

func serveHTTP(listenAddr, authToken, rawURL string, mcpServer *server.MCPServer) error {
	streamable := server.NewStreamableHTTPServer(mcpServer)
	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           bearerAuthMiddleware(authToken, streamable),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			log.Printf("http shutdown error: %v", err)
		}
	}()

	log.Printf("trackarr-mcp starting streamable http transport on %s (target: %s, version: %s)", listenAddr, strings.TrimRight(rawURL, "/"), version.Version)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
