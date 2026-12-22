package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/mark3labs/mcp-go/server"
)

const jiraPath = "/rest/api/3"

var (
	issueKeyOrID = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_]*-)?[0-9]+$`)
	numericID    = regexp.MustCompile(`^[1-9][0-9]*$`)
)

type jiraIssue struct {
	Issue string `json:"issue" jsonschema:"Jira issue key or ID, such as ENG-123"`
}

func (args jiraIssue) path() (string, error) {
	if !issueKeyOrID.MatchString(args.Issue) {
		return "", errors.New("issue must be a Jira issue key or numeric ID")
	}
	return jiraPath + "/issue/" + args.Issue, nil
}

type jiraGet struct {
	jiraIssue
	Fields []string `json:"fields,omitempty" jsonschema:"Optional list of Jira field names to return"`
}

type jiraSearch struct {
	JQL           string   `json:"jql" jsonschema:"Jira Query Language query"`
	Fields        []string `json:"fields,omitempty" jsonschema:"Fields to return. Defaults to summary, status, assignee, issuetype, priority, and updated"`
	MaxResults    int      `json:"max_results,omitempty" jsonschema:"Page size from 1 to 100. Defaults to 20"`
	NextPageToken string   `json:"next_page_token,omitempty" jsonschema:"nextPageToken from the previous response"`
}

type jiraCreate struct {
	Project     string         `json:"project" jsonschema:"Project key"`
	IssueType   string         `json:"issue_type" jsonschema:"Issue type name or numeric ID"`
	Summary     string         `json:"summary" jsonschema:"Issue summary"`
	Description string         `json:"description,omitempty" jsonschema:"Plain-text issue description"`
	Fields      map[string]any `json:"fields,omitempty" jsonschema:"Additional Jira fields keyed by API field name, for example assignee, labels, or customfield_10001"`
}

type jiraUpdate struct {
	jiraIssue
	Fields map[string]any `json:"fields" jsonschema:"Fields to set keyed by Jira API field name. Description and environment accept plain text or ADF. Use null to clear a nullable field"`
}

type jiraComment struct {
	jiraIssue
	Body string `json:"body" jsonschema:"Plain-text comment"`
}

type jiraTransition struct {
	jiraIssue
	TransitionID string `json:"transition_id" jsonschema:"Transition ID from jira_list_transitions"`
}

func (a *api) registerJira(srv *server.MCPServer) {
	issue := argumentAliases{"issue", []string{"issueKey", "issue_key", "issueId", "issue_id"}}
	register(srv, "jira_get_issue", "Read a Jira issue by key or ID.", true, a.getIssue, issue)
	register(srv, "jira_search_issues", "Search Jira issues using JQL. Continue with nextPageToken.", true, a.searchIssues,
		argumentAliases{"max_results", []string{"maxResults"}},
		argumentAliases{"next_page_token", []string{"nextPageToken"}})
	register(srv, "jira_create_issue", a.createDescription(), false, a.createIssue,
		argumentAliases{"project", []string{"projectKey", "project_key"}},
		argumentAliases{"issue_type", []string{"issueType", "issuetype"}})
	register(srv, "jira_update_issue", "Set fields on a Jira issue. Use jira_transition_issue to change workflow status.", false, a.updateIssue, issue)
	register(srv, "jira_add_comment", "Add a plain-text comment to a Jira issue.", false, a.commentIssue, issue)
	register(srv, "jira_list_transitions", "List available workflow transitions for a Jira issue.", true, a.listTransitions, issue)
	register(srv, "jira_transition_issue", "Apply a workflow transition to a Jira issue.", false, a.transitionIssue, issue,
		argumentAliases{"transition_id", []string{"transitionId"}})
}

func (a *api) getIssue(ctx context.Context, args jiraGet) (json.RawMessage, error) {
	path, err := args.path()
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	if len(args.Fields) > 0 {
		query.Set("fields", strings.Join(args.Fields, ","))
	}
	return a.request(ctx, http.MethodGet, path, query, nil)
}

func (a *api) searchIssues(ctx context.Context, args jiraSearch) (json.RawMessage, error) {
	if strings.TrimSpace(args.JQL) == "" {
		return nil, errors.New("jql is required")
	}
	limit, err := pageSize(args.MaxResults)
	if err != nil {
		return nil, err
	}
	fields := args.Fields
	if len(fields) == 0 {
		fields = []string{"summary", "status", "assignee", "issuetype", "priority", "updated"}
	}
	body := map[string]any{"jql": args.JQL, "maxResults": limit, "fields": fields}
	if args.NextPageToken != "" {
		body["nextPageToken"] = args.NextPageToken
	}
	return a.request(ctx, http.MethodPost, jiraPath+"/search/jql", nil, body)
}

func (a *api) createIssue(ctx context.Context, args jiraCreate) (json.RawMessage, error) {
	if strings.TrimSpace(args.Project) == "" || strings.TrimSpace(args.IssueType) == "" || strings.TrimSpace(args.Summary) == "" {
		return nil, errors.New("project, issue_type, and summary are required")
	}
	fields := args.Fields
	if fields == nil {
		fields = make(map[string]any)
	}
	fields["project"] = map[string]string{"key": args.Project}
	issueTypeField := "name"
	if numericID.MatchString(args.IssueType) {
		issueTypeField = "id"
	}
	fields["issuetype"] = map[string]string{issueTypeField: args.IssueType}
	fields["summary"] = args.Summary
	if args.Description != "" {
		fields["description"] = args.Description
	}
	a.applyDefaults(fields, args.Project, args.IssueType)
	convertIssueTextFields(fields)
	return a.request(ctx, http.MethodPost, jiraPath+"/issue", nil, map[string]any{"fields": fields})
}

func (a *api) updateIssue(ctx context.Context, args jiraUpdate) (json.RawMessage, error) {
	path, err := args.path()
	if err != nil {
		return nil, err
	}
	if len(args.Fields) == 0 {
		return nil, errors.New("at least one field is required")
	}
	if _, ok := args.Fields["status"]; ok {
		return nil, errors.New("use jira_transition_issue to change status")
	}
	convertIssueTextFields(args.Fields)
	return a.request(ctx, http.MethodPut, path, nil, map[string]any{"fields": args.Fields})
}

func (a *api) commentIssue(ctx context.Context, args jiraComment) (json.RawMessage, error) {
	path, err := args.path()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Body) == "" {
		return nil, errors.New("body is required")
	}
	return a.request(ctx, http.MethodPost, path+"/comment", nil, map[string]any{"body": adfDocument(args.Body)})
}

func (a *api) listTransitions(ctx context.Context, args jiraIssue) (json.RawMessage, error) {
	path, err := args.path()
	if err != nil {
		return nil, err
	}
	return a.request(ctx, http.MethodGet, path+"/transitions", nil, nil)
}

func (a *api) transitionIssue(ctx context.Context, args jiraTransition) (json.RawMessage, error) {
	path, err := args.path()
	if err != nil {
		return nil, err
	}
	if !numericID.MatchString(args.TransitionID) {
		return nil, errors.New("transition_id must be a positive numeric ID")
	}
	return a.request(ctx, http.MethodPost, path+"/transitions", nil,
		map[string]any{"transition": map[string]string{"id": args.TransitionID}})
}

func (a *api) createDescription() string {
	desc := "Create a Jira issue with a project, issue type, and summary."
	var rules []string
	for project, types := range a.jiraDefaults {
		for issueType, fields := range types {
			names := make([]string, 0, len(fields))
			for name := range fields {
				names = append(names, name)
			}
			sort.Strings(names)
			rules = append(rules, project+"/"+issueType+": "+strings.Join(names, ", "))
		}
	}
	if len(rules) == 0 {
		return desc
	}
	sort.Strings(rules)
	return desc + " Defaults are filled in when not set (override via fields): " + strings.Join(rules, "; ") + "."
}

// applyDefaults fills configured fields for the project and issue type
// (matched by name or ID, case-insensitively) that the caller did not set.
func (a *api) applyDefaults(fields map[string]any, project, issueType string) {
	for p, types := range a.jiraDefaults {
		if !strings.EqualFold(p, project) {
			continue
		}
		for t, defaults := range types {
			if !strings.EqualFold(t, issueType) {
				continue
			}
			for name, value := range defaults {
				if _, set := fields[name]; !set {
					fields[name] = value
				}
			}
		}
	}
}

func convertIssueTextFields(fields map[string]any) {
	for _, name := range []string{"description", "environment"} {
		if text, ok := fields[name].(string); ok {
			fields[name] = adfDocument(text)
		}
	}
}

func adfDocument(text string) map[string]any {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	paragraphs := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		paragraph := map[string]any{"type": "paragraph"}
		if line != "" {
			paragraph["content"] = []map[string]string{{"type": "text", "text": line}}
		}
		paragraphs = append(paragraphs, paragraph)
	}
	return map[string]any{"type": "doc", "version": 1, "content": paragraphs}
}

func pageSize(limit int) (int, error) {
	if limit == 0 {
		return 20, nil
	}
	if limit < 1 || limit > 100 {
		return 0, fmt.Errorf("page size must be between 1 and 100")
	}
	return limit, nil
}
