package mgit

import (
	"os"
	"strings"
	"testing"
)

func TestActionsRunsPath(t *testing.T) {
	p := actionsRunsPath("zakonet", "mgit", 5, "main", "completed")
	for _, want := range []string{"/repos/zakonet/mgit/actions/runs?", "per_page=5", "branch=main", "status=completed"} {
		if !strings.Contains(p, want) {
			t.Errorf("path %q missing %q", p, want)
		}
	}
	plain := actionsRunsPath("o", "r", 30, "", "")
	if strings.Contains(plain, "branch=") || strings.Contains(plain, "status=") {
		t.Errorf("empty filters should be omitted: %q", plain)
	}
}

func TestFormatRunLine(t *testing.T) {
	line := formatRunLine(map[string]any{
		"run_number": float64(42), "conclusion": "success", "status": "completed",
		"name": "ci", "head_branch": "main", "head_sha": "abcdef1234567",
	})
	for _, want := range []string{"#42", "success", "ci", "main", "abcdef1"} {
		if !strings.Contains(line, want) {
			t.Errorf("run line %q missing %q", line, want)
		}
	}
	running := formatRunLine(map[string]any{
		"run_number": float64(43), "status": "in_progress", "name": "ci",
		"head_branch": "main", "head_sha": "abcdef1234567",
	})
	if !strings.Contains(running, "in_progress") {
		t.Errorf("running line should fall back to status: %q", running)
	}
}

func TestInlineOrFile(t *testing.T) {
	if got, err := inlineOrFile("hi", "", "body", "body-file"); err != nil || got != "hi" {
		t.Errorf("inlineOrFile = %q, %v", got, err)
	}
	if got, err := inlineOrFile("", "", "body", "body-file"); err != nil || got != "" {
		t.Errorf("inlineOrFile empty = %q, %v", got, err)
	}
	file := t.TempDir() + "/body.txt"
	if err := os.WriteFile(file, []byte("from file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := inlineOrFile("", file, "body", "body-file"); err != nil || got != "from file\n" {
		t.Errorf("inlineOrFile file = %q, %v", got, err)
	}
	// Both sources given: an error, not silently posting the file
	// and discarding the inline text.
	if _, err := inlineOrFile("hi", file, "body", "body-file"); err == nil {
		t.Error("--body with --body-file: want conflict error")
	}
	// Same rule for release --notes / --notes-file, and the error
	// names the flags actually given.
	if _, err := inlineOrFile("hi", file, "notes", "notes-file"); err == nil ||
		!strings.Contains(err.Error(), "--notes and --notes-file") {
		t.Errorf("--notes with --notes-file: want conflict error, got %v", err)
	}
	if got, err := inlineOrFile("notes text", "", "notes", "notes-file"); err != nil || got != "notes text" {
		t.Errorf("inlineOrFile notes = %q, %v", got, err)
	}
}
