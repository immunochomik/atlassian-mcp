package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokenFilePermissions(t *testing.T) {
	for _, tc := range []struct {
		mode    os.FileMode
		allowed bool
	}{
		{0400, true},
		{0600, true},
		{0640, false},
		{0644, false},
		{0604, false},
		{0620, false},
		{0700, false},
	} {
		t.Run(tc.mode.String(), func(t *testing.T) {
			const want = "test-token"
			path := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(path, []byte(want+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
			token, err := (productConfig{TokenFile: path}).token()
			if tc.allowed {
				if err != nil || token != want {
					t.Fatalf("expected token to load with %04o: %v", tc.mode, err)
				}
			} else if token != "" || err == nil || !strings.Contains(err.Error(), "0600 or stricter") {
				t.Fatalf("expected file mode %04o to be rejected: %v", tc.mode, err)
			}
		})
	}
}

func TestJiraDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	yaml := `jira:
  url: https://example.atlassian.net
  email: a@example.com
  token_env: X
  defaults:
    DEL:
      Bug:
        customfield_11757: {id: "12522"}
        customfield_11445: {id: "11759"}
`
	if err := os.WriteFile(path, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	a := &api{jiraDefaults: cfg.Jira.Defaults}
	fields := map[string]any{"customfield_11445": map[string]any{"id": "11757"}}
	a.applyDefaults(fields, "del", "bug")
	if got := fields["customfield_11757"].(map[string]any)["id"]; got != "12522" {
		t.Fatalf("default not applied: %v", fields)
	}
	if got := fields["customfield_11445"].(map[string]any)["id"]; got != "11757" {
		t.Fatalf("caller value overridden: %v", fields)
	}
	other := map[string]any{}
	a.applyDefaults(other, "DEL", "Task")
	if len(other) != 0 {
		t.Fatalf("defaults leaked to other issue type: %v", other)
	}
	if d := a.createDescription(); !strings.Contains(d, "DEL/Bug: customfield_11445, customfield_11757") {
		t.Fatalf("description: %s", d)
	}
}
