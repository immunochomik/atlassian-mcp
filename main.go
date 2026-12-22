package main

import (
	_ "embed"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"sort"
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
	newServer := func() *server.MCPServer {
		return server.NewMCPServer("atlassian-mcp", version, server.WithToolCapabilities(false), server.WithHooks(hooks))
	}
	// all serves every configured product on stdio. Over HTTP each product
	// gets its own path on the same port so clients load only what they use.
	all := newServer()
	endpoints := map[string]*server.MCPServer{}
	if cfg.Jira != nil {
		api, err := newAPI(cfg.Jira.productConfig)
		if err != nil {
			return fmt.Errorf("jira: %w", err)
		}
		api.jiraDefaults = cfg.Jira.Defaults
		api.registerJira(all)
		endpoints["/mcp/jira"] = newServer()
		api.registerJira(endpoints["/mcp/jira"])
	}
	if cfg.Confluence != nil {
		api, err := newAPI(*cfg.Confluence)
		if err != nil {
			return fmt.Errorf("confluence: %w", err)
		}
		api.registerConfluence(all)
		endpoints["/mcp/confluence"] = newServer()
		api.registerConfluence(endpoints["/mcp/confluence"])
	}

	switch transport {
	case "stdio":
		log.Printf("atlassian-mcp %s starting on stdio", version)
		stop := counters.startLogging(statsInterval)
		defer stop()
		return server.ServeStdio(all)
	case "http":
		return serveHTTP(endpoints, cfg.Server.Listen, &counters, statsInterval)
	default:
		return fmt.Errorf("unknown transport %q", transport)
	}
}

func serveHTTP(endpoints map[string]*server.MCPServer, listen string, counters *requestCounters, statsInterval time.Duration) error {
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
		Handler:           mcpHTTPHandler(endpoints, auth),
		ReadHeaderTimeout: 5 * time.Second,
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(endpoints))
	for path := range endpoints {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		log.Printf("atlassian-mcp %s listening on http://%s%s (streamable HTTP)", version, listener.Addr(), path)
	}
	stop := counters.startLogging(statsInterval)
	defer stop()
	return httpServer.Serve(listener)
}

func mcpHTTPHandler(endpoints map[string]*server.MCPServer, auth *httpPassword) http.Handler {
	mux := http.NewServeMux()
	for path, srv := range endpoints {
		handler := server.NewStreamableHTTPServer(srv)
		mux.Handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	}
	return mux
}
