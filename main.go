package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/mark3labs/mcp-go/server"
)

func main() {
	path := flag.String("config", "~/.config/atlassian-mcp/config.yaml", "path to configuration YAML")
	transport := flag.String("transport", "", "override server transport (stdio or http)")
	flag.Parse()

	if err := run(*path, *transport); err != nil {
		log.Fatal(err)
	}
}

func run(path, transport string) error {
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	if transport == "" {
		transport = cfg.Server.Transport
	}
	srv := server.NewMCPServer("atlassian-mcp", "0.1.0", server.WithToolCapabilities(false))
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
		return server.ServeStdio(srv)
	case "http":
		return serveHTTP(srv, cfg.Server.Listen)
	default:
		return fmt.Errorf("unknown transport %q", transport)
	}
}

func serveHTTP(srv *server.MCPServer, listen string) error {
	addr, err := netip.ParseAddrPort(listen)
	if err != nil || !addr.Addr().IsLoopback() {
		return fmt.Errorf("server.listen must be a numeric loopback address with a port")
	}
	httpServer := &http.Server{
		Addr:              listen,
		Handler:           mcpHTTPHandler(srv),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("atlassian-mcp listening on http://%s/mcp", listen)
	return httpServer.ListenAndServe()
}

func mcpHTTPHandler(srv *server.MCPServer) http.Handler {
	handler := server.NewStreamableHTTPServer(srv)
	mux := http.NewServeMux()
	mux.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		ip, ipErr := netip.ParseAddr(host)
		if err != nil || ipErr != nil || !ip.IsLoopback() || r.Header.Get("Origin") != "" {
			http.Error(w, "MCP HTTP endpoint is for local clients", http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	return mux
}
