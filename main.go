package main

import (
	_ "embed"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/server"
)

//go:embed VERSION
var versionFile string

var version = strings.TrimSpace(versionFile)

func main() {
	path := flag.String("config", "~/.config/atlassian-mcp/config.yaml", "path to configuration YAML")
	transport := flag.String("transport", "", "override server transport (stdio or http)")
	statsInterval := flag.Duration("stats-interval", time.Minute, "interval between request counter logs (0 disables logging)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("atlassian-mcp " + version)
		return
	}
	if err := run(*path, *transport, *statsInterval); err != nil {
		log.Fatal(err)
	}
}

func run(path, transport string, statsInterval time.Duration) error {
	if statsInterval < 0 {
		return fmt.Errorf("stats-interval must be zero or positive")
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	if transport == "" {
		transport = cfg.Server.Transport
	}
	var counters requestCounters
	hooks := &server.Hooks{}
	hooks.AddBeforeAny(counters.record)
	srv := server.NewMCPServer("atlassian-mcp", version, server.WithToolCapabilities(false), server.WithHooks(hooks))
	if cfg.Jira != nil {
		api, err := newAPI(*cfg.Jira)
		if err != nil {
			return fmt.Errorf("jira: %w", err)
		}
		api.registerJira(srv)
	}
	if cfg.Confluence != nil {
		api, err := newAPI(*cfg.Confluence)
		if err != nil {
			return fmt.Errorf("confluence: %w", err)
		}
		api.registerConfluence(srv)
	}

	switch transport {
	case "stdio":
		log.Printf("atlassian-mcp %s starting on stdio", version)
		stop := counters.startLogging(statsInterval)
		defer stop()
		return server.ServeStdio(srv)
	case "http":
		return serveHTTP(srv, cfg.Server.Listen, &counters, statsInterval)
	default:
		return fmt.Errorf("unknown transport %q", transport)
	}
}

func serveHTTP(srv *server.MCPServer, listen string, counters *requestCounters, statsInterval time.Duration) error {
	addr, err := netip.ParseAddrPort(listen)
	if err != nil || !addr.Addr().IsLoopback() {
		return fmt.Errorf("server.listen must be a numeric loopback address with a port")
	}
	auth, err := promptHTTPPassword()
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Addr:              listen,
		Handler:           mcpHTTPHandler(srv, auth),
		ReadHeaderTimeout: 5 * time.Second,
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	log.Printf("atlassian-mcp %s listening on http://%s/mcp (streamable HTTP)", version, listener.Addr())
	stop := counters.startLogging(statsInterval)
	defer stop()
	return httpServer.Serve(listener)
}

func mcpHTTPHandler(srv *server.MCPServer, auth *httpPassword) http.Handler {
	handler := server.NewStreamableHTTPServer(srv)
	mux := http.NewServeMux()
	mux.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		ip, ipErr := netip.ParseAddr(host)
		if err != nil || ipErr != nil || !ip.IsLoopback() || r.Header.Get("Origin") != "" {
			http.Error(w, "MCP HTTP endpoint is for local clients", http.StatusForbidden)
			return
		}
		if !auth.allows(w, r) {
			return
		}
		handler.ServeHTTP(w, r)
	}))
	return mux
}
