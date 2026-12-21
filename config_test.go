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
