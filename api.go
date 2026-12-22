package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type api struct {
	base  string
	email string
	token string
	http  *http.Client

	jiraDefaults issueDefaults
}

func newAPI(cfg productConfig) (*api, error) {
	base, err := url.Parse(cfg.URL)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" ||
		base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return nil, errors.New("url must be an HTTPS base URL without credentials, query, or fragment")
	}
	email := strings.TrimSpace(cfg.Email)
	if strings.ContainsAny(email, ":\r\n") {
		return nil, errors.New("invalid email for Basic authentication")
	}
	if email == "" && base.Host != "api.atlassian.com" {
		return nil, errors.New("email is required for site URLs; bearer tokens use api.atlassian.com")
	}
	token, err := cfg.token()
	if err != nil {
		return nil, err
	}
	return &api{
		base: strings.TrimRight(base.String(), "/"), email: email, token: token,
		http: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (a *api) request(ctx context.Context, method, path string, query url.Values, body any) (json.RawMessage, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	endpoint := a.base + path
	if len(query) != 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.email != "" {
		req.SetBasicAuth(a.email, a.token)
	} else {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}

	res, err := a.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Atlassian request failed: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		const maxError = 4096
		data, _ := io.ReadAll(io.LimitReader(res.Body, maxError))
		if json.Valid(data) {
			detail := strings.ReplaceAll(string(data), req.Header.Get("Authorization"), "[REDACTED]")
			detail = strings.ReplaceAll(detail, a.token, "[REDACTED]")
			return nil, fmt.Errorf("Atlassian returned HTTP %d: %s", res.StatusCode, detail)
		}
		if retry := res.Header.Get("Retry-After"); res.StatusCode == 429 && retry != "" {
			return nil, fmt.Errorf("Atlassian returned HTTP 429; Retry-After: %s", retry)
		}
		return nil, fmt.Errorf("Atlassian returned HTTP %d", res.StatusCode)
	}
	const maxResponse = 8 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("read Atlassian response: %w", err)
	}
	if len(data) > maxResponse {
		return nil, errors.New("Atlassian response exceeds 8 MiB; narrow the requested fields or page size")
	}
	if res.StatusCode == http.StatusNoContent {
		return json.RawMessage(`{"ok":true}`), nil
	}
	if !json.Valid(data) {
		return nil, errors.New("Atlassian returned an invalid JSON response")
	}
	return data, nil
}

type argumentAliases struct {
	canonical string
	aliases   []string
}

func register[T any](srv *server.MCPServer, name, description string, readOnly bool,
	handler func(context.Context, T) (json.RawMessage, error), aliases ...argumentAliases) {
	tool := mcp.NewTool(name, mcp.WithDescription(description), mcp.WithInputSchema[T](),
		mcp.WithReadOnlyHintAnnotation(readOnly))
	typed := mcp.NewTypedToolHandler(func(ctx context.Context, _ mcp.CallToolRequest, args T) (*mcp.CallToolResult, error) {
		result, err := handler(ctx, args)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultText(string(result)), nil
	})
	if len(aliases) == 0 {
		srv.AddTool(tool, typed)
		return
	}
	srv.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if err := normalizeArguments(&req, aliases); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return typed(ctx, req)
	})
}

func normalizeArguments(req *mcp.CallToolRequest, aliases []argumentAliases) error {
	var args map[string]json.RawMessage
	if err := req.BindArguments(&args); err != nil {
		// Let the typed handler report invalid argument shapes.
		return nil
	}
	changed := false
	for _, group := range aliases {
		for _, alias := range group.aliases {
			value, ok := args[alias]
			if !ok {
				continue
			}
			for name := range args {
				if strings.EqualFold(name, group.canonical) {
					return fmt.Errorf("multiple names supplied for %q; use one argument name", group.canonical)
				}
			}
			delete(args, alias)
			args[group.canonical] = value
			changed = true
		}
	}
	if changed {
		req.Params.RawArguments = nil
		req.Params.Arguments = args
	}
	return nil
}
