package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (transport mockTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return transport(r)
}

func TestMCPTools(t *testing.T) {
	type request struct {
		method, uri, body, response string
	}
	const doc = `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[{"type":"text","text":"Hello"}]}]}`
	const page = `{"status":"current","title":"Existing","version":{"number":4},"body":{"storage":{"value":"<p>Existing</p>"}}}`
	cases := []struct {
		tool, args string
		requests   []request
		want       string
		isError    bool
	}{
		{"jira_get_issue", `{"issueKey":"DEL-38734"}`,
			[]request{{"GET", "/rest/api/3/issue/DEL-38734", "", `{"key":"DEL-38734"}`}}, `"key":"DEL-38734"`, false},
		{"jira_get_issue", `{"issueKey":38734}`, nil, "failed to bind arguments", true},
		{"jira_get_issue", `{"issueKy":"DEL-38734"}`, nil, "issue must be a Jira issue key or numeric ID", true},
		{"jira_search_issues", `{"jql":"project = ENG","maxResults":5,"nextPageToken":"abc","fields":["summary"]}`,
			[]request{{"POST", "/rest/api/3/search/jql", `{"jql":"project = ENG","fields":["summary"],"maxResults":5,"nextPageToken":"abc"}`, `{"issues":[]}`}}, `"issues":[]`, false},
		{"jira_create_issue", `{"projectKey":"ENG","issueType":"Task","summary":"New","fields":{"customfield_10001":{"issueType":"keep"}}}`,
			[]request{{"POST", "/rest/api/3/issue", `{"fields":{"project":{"key":"ENG"},"issuetype":{"name":"Task"},"summary":"New","customfield_10001":{"issueType":"keep"}}}`, `{"key":"ENG-2"}`}}, `"key":"ENG-2"`, false},
		{"jira_update_issue", `{"issue":"ENG-1","issueKey":"ENG-2","fields":{"summary":"New"}}`,
			nil, `multiple names supplied for "issue"`, true},
		{"jira_update_issue", `{"issueKey":"ENG-1","issue_id":"2","fields":{"summary":"New"}}`,
			nil, `multiple names supplied for "issue"`, true},
		{"confluence_get_page", `{"pageId":"42"}`,
			[]request{{"GET", "/wiki/api/v2/pages/42?body-format=storage", "", page}}, `"number":4`, false},
		{"jira_get_issue", `{"issue":"ENG-1","fields":["summary","status"]}`,
			[]request{{"GET", "/rest/api/3/issue/ENG-1?fields=summary%2Cstatus", "", `{"key":"ENG-1"}`}}, `"key":"ENG-1"`, false},
		{"jira_search_issues", `{"jql":"project = ENG","fields":["summary"],"next_page_token":"abc"}`,
			[]request{{"POST", "/rest/api/3/search/jql", `{"jql":"project = ENG","fields":["summary"],"maxResults":20,"nextPageToken":"abc"}`, `{"issues":[],"nextPageToken":"xyz"}`}}, `"nextPageToken":"xyz"`, false},
		{"jira_create_issue", `{"project":"ENG","issue_type":"10001","summary":"New","description":"Hello","fields":{"labels":["docs"]}}`,
			[]request{{"POST", "/rest/api/3/issue", `{"fields":{"project":{"key":"ENG"},"issuetype":{"id":"10001"},"summary":"New","description":` + doc + `,"labels":["docs"]}}`, `{"key":"ENG-2"}`}}, `"key":"ENG-2"`, false},
		{"jira_update_issue", `{"issue":"ENG-1","fields":{"description":null,"summary":"New"}}`,
			[]request{{"PUT", "/rest/api/3/issue/ENG-1", `{"fields":{"description":null,"summary":"New"}}`, ""}}, `"ok":true`, false},
		{"jira_add_comment", `{"issue":"ENG-1","body":"Hello"}`,
			[]request{{"POST", "/rest/api/3/issue/ENG-1/comment", `{"body":` + doc + `}`, `{"id":"12"}`}}, `"id":"12"`, false},
		{"jira_list_transitions", `{"issue":"ENG-1"}`,
			[]request{{"GET", "/rest/api/3/issue/ENG-1/transitions", "", `{"transitions":[{"id":"31"}]}`}}, `"id":"31"`, false},
		{"jira_transition_issue", `{"issue":"ENG-1","transition_id":"31"}`,
			[]request{{"POST", "/rest/api/3/issue/ENG-1/transitions", `{"transition":{"id":"31"}}`, ""}}, `"ok":true`, false},
		{"confluence_get_page", `{"page_id":"42"}`,
			[]request{{"GET", "/wiki/api/v2/pages/42?body-format=storage", "", page}}, `"number":4`, false},
		{"confluence_search_pages", `{"cql":"space = ENG OR space = OPS","cursor":"abc"}`,
			[]request{{"GET", "/wiki/rest/api/search?cql=type+%3D+page+AND+%28space+%3D+ENG+OR+space+%3D+OPS%29&cursor=abc&limit=20&next=true", "", `{"results":[],"_links":{"next":"/rest/api/search?cursor=x%2By"}}`}}, `"next_cursor":"x+y"`, false},
		{"confluence_search_pages", `{"cql":"space = ENG)"}`, nil, "balanced parentheses and quotes", true},
		{"confluence_search_pages", `{"cql":"(space = ENG"}`, nil, "balanced parentheses and quotes", true},
		{"confluence_search_pages", `{"cql":"title = \"Unfinished"}`, nil, "balanced parentheses and quotes", true},
		{"confluence_search_pages", `{"cql":"(space = ENG AND title ~ \"\\\"Notes)\\\"\") OR title = 'Plans('"}`,
			[]request{{"GET", "/wiki/rest/api/search?cql=type+%3D+page+AND+%28%28space+%3D+ENG+AND+title+~+%22%5C%22Notes%29%5C%22%22%29+OR+title+%3D+%27Plans%28%27%29&limit=20", "", `{"results":[]}`}}, `"results":[]`, false},
		{"confluence_create_page", `{"space_id":"13","parent_id":"42","title":"New","body":"<p>New</p>"}`,
			[]request{{"POST", "/wiki/api/v2/pages", `{"spaceId":"13","parentId":"42","title":"New","status":"current","body":{"representation":"storage","value":"<p>New</p>"}}`, `{"id":"43"}`}}, `"id":"43"`, false},
		{"confluence_update_page", `{"page_id":"42","version":4,"title":"New"}`,
			[]request{
				{"GET", "/wiki/api/v2/pages/42?body-format=storage", "", page},
				{"PUT", "/wiki/api/v2/pages/42", `{"id":"42","title":"New","status":"current","body":{"representation":"storage","value":"<p>Existing</p>"},"version":{"number":5}}`, `{"version":{"number":5}}`},
			}, `"number":5`, false},
		{"confluence_update_page", `{"page_id":"42","version":3,"title":"Stale"}`,
			[]request{{"GET", "/wiki/api/v2/pages/42?body-format=storage", "", page}}, "version or status changed", true},
		{"confluence_add_comment", `{"page_id":"42","body":"<text>\nline"}`,
			[]request{{"POST", "/wiki/api/v2/footer-comments", `{"pageId":"42","body":{"representation":"storage","value":"<p>&lt;text&gt;<br />line</p>"}}`, `{"id":"5"}`}}, `"id":"5"`, false},
		{"confluence_list_comments", `{"page_id":"42","limit":10}`,
			[]request{{"GET", "/wiki/api/v2/pages/42/footer-comments?body-format=storage&limit=10", "", `{"results":[]}`}}, `"results":[]`, false},
		{"confluence_list_spaces", `{"key":"ENG"}`,
			[]request{{"GET", "/wiki/api/v2/spaces?keys=ENG&limit=20", "", `{"results":[{"id":"13"}]}`}}, `"id":"13"`, false},
	}

	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			requests := make(chan request, len(tc.requests)+1)
			mock := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				user, token, ok := r.BasicAuth()
				if !ok || user != "dev@example.com" || token != "test-token" {
					t.Error("missing or invalid Atlassian credentials")
				}
				var body []byte
				if r.Body != nil {
					defer r.Body.Close()
					body, _ = io.ReadAll(r.Body)
				}
				requests <- request{method: r.Method, uri: r.URL.RequestURI(), body: string(body)}
				for _, want := range tc.requests {
					if want.uri == r.URL.RequestURI() && want.method == r.Method {
						if want.response == "" {
							w.WriteHeader(http.StatusNoContent)
						} else {
							fmt.Fprint(w, want.response)
						}
						return
					}
				}
				http.NotFound(w, r)
			})
			t.Setenv("ATLASSIAN_TEST_TOKEN", "test-token")
			api, err := newAPI(productConfig{URL: "https://mock.atlassian.net", Email: "dev@example.com", TokenEnv: "ATLASSIAN_TEST_TOKEN"})
			if err != nil {
				t.Fatal(err)
			}
			api.http.Transport = mockTransport(func(r *http.Request) (*http.Response, error) {
				recorder := httptest.NewRecorder()
				mock.ServeHTTP(recorder, r)
				return recorder.Result(), nil
			})
			srv := server.NewMCPServer("atlassian-mcp", "test")
			api.registerJira(srv)
			api.registerConfluence(srv)

			c, err := client.NewInProcessClient(srv)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			ctx := t.Context()
			init := mcp.InitializeRequest{}
			init.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
			init.Params.ClientInfo = mcp.Implementation{Name: "test", Version: "1"}
			if _, err := c.Initialize(ctx, init); err != nil {
				t.Fatal(err)
			}
			list, err := c.ListTools(ctx, mcp.ListToolsRequest{})
			if err != nil || len(list.Tools) != 14 {
				t.Fatalf("tools/list: %v, %v", list, err)
			}
			call := mcp.CallToolRequest{}
			call.Params.Name = tc.tool
			call.Params.Arguments = json.RawMessage(tc.args)
			result, err := c.CallTool(ctx, call)
			if err != nil {
				t.Fatal(err)
			}
			content, ok := mcp.AsTextContent(result.Content[0])
			if !ok || !strings.Contains(content.Text, tc.want) || result.IsError != tc.isError {
				t.Fatalf("unexpected tool result: %+v", result)
			}
			if len(requests) != len(tc.requests) {
				t.Fatalf("got %d upstream requests; want %d", len(requests), len(tc.requests))
			}
			for _, want := range tc.requests {
				got := <-requests
				if got.method != want.method || got.uri != want.uri {
					t.Errorf("got %s %s; want %s %s", got.method, got.uri, want.method, want.uri)
				}
				if want.body == "" {
					if got.body != "" {
						t.Errorf("unexpected request body: %s", got.body)
					}
					continue
				}
				var actual, expected any
				if json.Unmarshal([]byte(got.body), &actual) != nil ||
					json.Unmarshal([]byte(want.body), &expected) != nil || !reflect.DeepEqual(actual, expected) {
					t.Errorf("got body %s; want %s", got.body, want.body)
				}
			}
		})
	}
}

func TestLocalHTTP(t *testing.T) {
	var counters requestCounters
	hooks := &server.Hooks{}
	hooks.AddBeforeAny(counters.record)
	srv := server.NewMCPServer("atlassian-mcp", "test", server.WithHooks(hooks))
	(&api{}).registerJira(srv)
	const password = "test-local-mcp-password"
	auth, err := newHTTPPassword([]byte(password))
	if err != nil {
		t.Fatal(err)
	}
	handler := mcpHTTPHandler(map[string]*server.MCPServer{"/mcp/jira": srv}, auth)

	call := func(method, host, origin, session, body string, headers ...string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://"+host+"/mcp/jira", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Session-Id", session)
		req.Header.Set("Origin", origin)
		for _, header := range headers {
			req.Header.Add("Authorization", header)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	const init = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"1"},"capabilities":{}}}`
	const local = "127.0.0.1:8788"
	const bearer = "Bearer " + password
	for _, rejected := range []*httptest.ResponseRecorder{
		call(http.MethodPost, "external.example:8788", "", "", init, bearer),
		call(http.MethodPost, local, "https://external.example", "", init, bearer),
	} {
		if rejected.Code != http.StatusForbidden {
			t.Fatalf("expected HTTP 403, got %d: %s", rejected.Code, rejected.Body)
		}
	}
	assertUnauthorized := func(res *httptest.ResponseRecorder) {
		t.Helper()
		if res.Code != http.StatusUnauthorized ||
			res.Header().Get("WWW-Authenticate") != `Bearer realm="atlassian-mcp"` ||
			res.Header().Get("Mcp-Session-Id") != "" {
			t.Fatalf("expected a bearer challenge without a session, got HTTP %d: %s", res.Code, res.Body)
		}
	}
	digestAsBearer := "Bearer " + hex.EncodeToString(auth.digest)
	for _, headers := range [][]string{nil, {"Bearer wrong"}, {"Basic " + password}, {bearer, bearer}, {digestAsBearer}} {
		assertUnauthorized(call(http.MethodPost, local, "", "", init, headers...))
	}
	res := call(http.MethodPost, local, "", "", init, bearer)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "atlassian-mcp") {
		t.Fatalf("initialize returned HTTP %d: %s", res.Code, res.Body)
	}
	session := res.Header().Get("Mcp-Session-Id")
	if session == "" {
		t.Fatal("expected an MCP session ID")
	}
	const listTools = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	assertUnauthorized(call(http.MethodPost, local, "", session, listTools))
	assertUnauthorized(call(http.MethodGet, local, "", session, ""))
	assertUnauthorized(call(http.MethodDelete, local, "", session, ""))
	res = call(http.MethodPost, local, "", session, listTools, "bearer "+password)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "jira_create_issue") {
		t.Fatalf("tools/list returned HTTP %d: %s", res.Code, res.Body)
	}
	if total, tools := counters.other.Load(), counters.toolCalls.Load(); total != 2 || tools != 0 {
		t.Fatalf("expected only the two authenticated requests to count, got other=%d tool_calls=%d", total, tools)
	}
}

func TestProductEndpoints(t *testing.T) {
	jira := server.NewMCPServer("atlassian-mcp", "test")
	(&api{}).registerJira(jira)
	confluence := server.NewMCPServer("atlassian-mcp", "test")
	(&api{}).registerConfluence(confluence)
	const password = "test-local-mcp-password"
	auth, err := newHTTPPassword([]byte(password))
	if err != nil {
		t.Fatal(err)
	}
	handler := mcpHTTPHandler(map[string]*server.MCPServer{"/mcp/jira": jira, "/mcp/confluence": confluence}, auth)
	post := func(path, session, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8788"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+password)
		req.Header.Set("Mcp-Session-Id", session)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	const init = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"1"},"capabilities":{}}}`
	const listTools = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	for path, want := range map[string][2]string{
		"/mcp/jira":       {"jira_create_issue", "confluence_"},
		"/mcp/confluence": {"confluence_get_page", "jira_"},
	} {
		res := post(path, "", init)
		session := res.Header().Get("Mcp-Session-Id")
		if res.Code != http.StatusOK || session == "" {
			t.Fatalf("%s initialize returned HTTP %d: %s", path, res.Code, res.Body)
		}
		body := post(path, session, listTools).Body.String()
		if !strings.Contains(body, want[0]) || strings.Contains(body, want[1]) {
			t.Fatalf("%s tools/list: %s", path, body)
		}
	}
	if res := post("/mcp", "", init); res.Code != http.StatusNotFound {
		t.Fatalf("expected unregistered path to 404, got %d", res.Code)
	}
}
