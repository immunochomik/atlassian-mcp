package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/server"
)

const confluencePath = "/wiki/api/v2"

type confluencePage struct {
	PageID string `json:"page_id" jsonschema:"Numeric Confluence page ID"`
}

func (args confluencePage) path() (string, error) {
	if !numericID.MatchString(args.PageID) {
		return "", errors.New("page_id must be a positive numeric ID")
	}
	return confluencePath + "/pages/" + args.PageID, nil
}

type confluenceSearch struct {
	CQL    string `json:"cql,omitempty" jsonschema:"CQL filter expression, such as space = ENG AND title ~ onboarding. Omit to search all accessible pages. Do not include ORDER BY"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 100. Defaults to 20"`
	Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response"`
}

type confluenceCreate struct {
	SpaceID  string `json:"space_id" jsonschema:"Numeric space ID. Use confluence_list_spaces to resolve a space key"`
	ParentID string `json:"parent_id,omitempty" jsonschema:"Optional numeric parent page ID"`
	Title    string `json:"title" jsonschema:"Page title"`
	Body     string `json:"body" jsonschema:"Confluence storage markup, for example <p>Page content</p>"`
}

type confluenceUpdate struct {
	confluencePage
	Version int     `json:"version" jsonschema:"Current version.number from confluence_get_page"`
	Title   *string `json:"title,omitempty" jsonschema:"New page title. Omit to preserve the title"`
	Body    *string `json:"body,omitempty" jsonschema:"Full replacement in Confluence storage markup. Omit to preserve the body"`
	Message string  `json:"message,omitempty" jsonschema:"Optional version history message"`
}

type confluenceComment struct {
	confluencePage
	Body string `json:"body" jsonschema:"Plain-text comment"`
}

type confluenceListSpaces struct {
	Key    string `json:"key,omitempty" jsonschema:"Optional space key to resolve to a numeric ID"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 100. Defaults to 20"`
	Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response"`
}

type confluenceListComments struct {
	confluencePage
	Limit  int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 100. Defaults to 20"`
	Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response"`
}

type storageBody struct {
	Representation string `json:"representation"`
	Value          string `json:"value"`
}

func storage(value string) storageBody {
	return storageBody{Representation: "storage", Value: value}
}

func (a *api) registerConfluence(srv *server.MCPServer) {
	page := argumentAliases{"page_id", []string{"pageId"}}
	register(srv, "confluence_get_page", "Read a Confluence page with its storage body and current version.", true, a.getPage, page)
	register(srv, "confluence_search_pages", "Search Confluence pages using a CQL filter.", true, a.searchPages)
	register(srv, "confluence_create_page", "Publish a Confluence page in a space, optionally under a parent page.", false, a.createPage,
		argumentAliases{"space_id", []string{"spaceId"}},
		argumentAliases{"parent_id", []string{"parentId"}})
	register(srv, "confluence_update_page", "Update the title or body of a published Confluence page using the current version.", false, a.updatePage, page)
	register(srv, "confluence_add_comment", "Add a plain-text footer comment to a Confluence page.", false, a.commentPage, page)
	register(srv, "confluence_list_comments", "List top-level footer comments on a Confluence page.", true, a.listPageComments, page)
	register(srv, "confluence_list_spaces", "List Confluence spaces or resolve a space key to a numeric ID.", true, a.listSpaces,
		argumentAliases{"key", []string{"spaceKey", "space_key"}})
}

func (a *api) getPage(ctx context.Context, args confluencePage) (json.RawMessage, error) {
	path, err := args.path()
	if err != nil {
		return nil, err
	}
	return a.request(ctx, http.MethodGet, path, url.Values{"body-format": {"storage"}}, nil)
}

func (a *api) searchPages(ctx context.Context, args confluenceSearch) (json.RawMessage, error) {
	query := url.Values{"cql": {"type = page"}}
	if filter := strings.TrimSpace(args.CQL); filter != "" {
		if !balancedCQLFilter(filter) {
			return nil, errors.New("cql filter must have balanced parentheses and quotes, with escapes inside quotes")
		}
		query.Set("cql", "type = page AND ("+filter+")")
	}
	if args.Cursor != "" {
		query.Set("next", "true")
	}
	return a.confluenceList(ctx, "/wiki/rest/api/search", query, args.Limit, args.Cursor)
}

// Check that the filter cannot close its enclosing group. Confluence validates
// the rest of the CQL syntax.
func balancedCQLFilter(filter string) bool {
	depth := 0
	var quote rune
	escaped := false
	for _, char := range filter {
		if quote != 0 {
			switch {
			case escaped:
				escaped = false
			case char == '\\':
				escaped = true
			case char == quote:
				quote = 0
			}
			continue
		}
		switch char {
		case '"', '\'':
			quote = char
		case '\\':
			return false
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return false
			}
			depth--
		}
	}
	return depth == 0 && quote == 0
}

func (a *api) createPage(ctx context.Context, args confluenceCreate) (json.RawMessage, error) {
	if !numericID.MatchString(args.SpaceID) || (args.ParentID != "" && !numericID.MatchString(args.ParentID)) {
		return nil, errors.New("space_id and any parent_id must be positive numeric IDs")
	}
	if strings.TrimSpace(args.Title) == "" || strings.TrimSpace(args.Body) == "" {
		return nil, errors.New("title and body are required")
	}
	body := map[string]any{"spaceId": args.SpaceID, "status": "current", "title": args.Title, "body": storage(args.Body)}
	if args.ParentID != "" {
		body["parentId"] = args.ParentID
	}
	return a.request(ctx, http.MethodPost, confluencePath+"/pages", nil, body)
}

func (a *api) updatePage(ctx context.Context, args confluenceUpdate) (json.RawMessage, error) {
	path, err := args.path()
	if err != nil {
		return nil, err
	}
	if args.Version < 1 || args.Version == math.MaxInt {
		return nil, errors.New("version must be the current page version.number")
	}
	if args.Title == nil && args.Body == nil {
		return nil, errors.New("at least one of title or body is required")
	}
	if args.Title != nil && strings.TrimSpace(*args.Title) == "" {
		return nil, errors.New("title must be nonempty")
	}
	if args.Title == nil || args.Body == nil {
		data, err := a.getPage(ctx, args.confluencePage)
		if err != nil {
			return nil, err
		}
		var current struct {
			Status  string
			Title   *string
			Version struct{ Number int }
			Body    struct{ Storage struct{ Value *string } }
		}
		if err := json.Unmarshal(data, &current); err != nil {
			return nil, fmt.Errorf("decode current Confluence page: %w", err)
		}
		if current.Status != "current" || current.Version.Number != args.Version {
			return nil, errors.New("page version or status changed; read the published page again before updating")
		}
		if args.Title == nil {
			args.Title = current.Title
		}
		if args.Body == nil {
			args.Body = current.Body.Storage.Value
		}
		if args.Title == nil || args.Body == nil {
			return nil, errors.New("current page is missing its title or storage body")
		}
	}
	version := map[string]any{"number": args.Version + 1}
	if args.Message != "" {
		version["message"] = args.Message
	}
	return a.request(ctx, http.MethodPut, path, nil, map[string]any{
		"id": args.PageID, "status": "current", "title": *args.Title, "body": storage(*args.Body), "version": version,
	})
}

func (a *api) commentPage(ctx context.Context, args confluenceComment) (json.RawMessage, error) {
	if _, err := args.path(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Body) == "" {
		return nil, errors.New("body is required")
	}
	text := html.EscapeString(strings.ReplaceAll(args.Body, "\r\n", "\n"))
	return a.request(ctx, http.MethodPost, confluencePath+"/footer-comments", nil,
		map[string]any{"pageId": args.PageID, "body": storage("<p>" + strings.ReplaceAll(text, "\n", "<br />") + "</p>")})
}

func (a *api) listPageComments(ctx context.Context, args confluenceListComments) (json.RawMessage, error) {
	path, err := args.path()
	if err != nil {
		return nil, err
	}
	query := url.Values{"body-format": {"storage"}}
	return a.confluenceList(ctx, path+"/footer-comments", query, args.Limit, args.Cursor)
}

func (a *api) listSpaces(ctx context.Context, args confluenceListSpaces) (json.RawMessage, error) {
	query := url.Values{}
	if args.Key != "" {
		query.Set("keys", args.Key)
	}
	return a.confluenceList(ctx, confluencePath+"/spaces", query, args.Limit, args.Cursor)
}

func (a *api) confluenceList(ctx context.Context, path string, query url.Values, limit int, cursor string) (json.RawMessage, error) {
	limit, err := pageSize(limit)
	if err != nil {
		return nil, err
	}
	query.Set("limit", strconv.Itoa(limit))
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	data, err := a.request(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return nil, err
	}
	var page map[string]json.RawMessage
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, fmt.Errorf("decode Confluence list: %w", err)
	}
	var links struct{ Next string }
	if raw := page["_links"]; raw != nil {
		if err := json.Unmarshal(raw, &links); err != nil {
			return nil, fmt.Errorf("decode Confluence pagination: %w", err)
		}
	}
	if links.Next == "" {
		return data, nil
	}
	next, err := url.Parse(links.Next)
	if err != nil {
		return nil, fmt.Errorf("decode Confluence next link: %w", err)
	}
	page["next_cursor"], _ = json.Marshal(next.Query().Get("cursor"))
	return json.Marshal(page)
}
