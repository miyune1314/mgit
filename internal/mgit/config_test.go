package mgit

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestParseConfig(t *testing.T) {
	c, err := parseConfig([]byte(`{
		"author_name": "A U Thor",
		"author_email": "a@example.com",
		"default_branch": "dev",
		"json": true,
		"ignore_dirs": ["dist"],
		"ignore_files": ["db.json"],
		"ignore_suffixes": [".log"]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.AuthorName != "A U Thor" || c.DefaultBranch != "dev" ||
		c.JSON == nil || !*c.JSON || len(c.IgnoreDirs) != 1 {
		t.Fatalf("unexpected config: %+v", c)
	}
	if _, err := parseConfig([]byte(`{nope`)); err == nil {
		t.Fatal("invalid JSON should error")
	}
}

func TestApplyConfigEnvWins(t *testing.T) {
	t.Setenv("MGIT_AUTHOR_NAME", "Env Name")
	t.Setenv("MGIT_AUTHOR_EMAIL", "")
	oldName, oldEmail, oldJSON := authorName, authorEmail, jsonOut
	defer func() { authorName, authorEmail, jsonOut = oldName, oldEmail, oldJSON }()
	authorName, authorEmail, jsonOut = "Env Name", "default@example.com", false

	yes := true
	applyConfig(fileConfig{AuthorName: "Cfg Name", AuthorEmail: "cfg@example.com", JSON: &yes})
	if authorName != "Env Name" {
		t.Fatalf("env should win over config, got %q", authorName)
	}
	if authorEmail != "cfg@example.com" {
		t.Fatalf("config should fill unset email, got %q", authorEmail)
	}
	if !jsonOut {
		t.Fatal("config json:true should enable JSON output")
	}
}

func TestConfigDefaultBranch(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = fileConfig{}
	if got := configDefaultBranch(); got != "main" {
		t.Fatalf("want main, got %q", got)
	}
	cfg = fileConfig{DefaultBranch: "dev"}
	if got := configDefaultBranch(); got != "dev" {
		t.Fatalf("want dev, got %q", got)
	}
}

func TestParseArgsJSONFlag(t *testing.T) {
	old := jsonOut
	defer func() { jsonOut = old }()

	jsonOut = false
	a, err := parseArgsE([]string{"status", "--json"}, nil, nil)
	if err != nil || !jsonOut || len(a.pos) != 1 {
		t.Fatalf("--json not honored: %+v err=%v jsonOut=%v", a, err, jsonOut)
	}
	// A flag value that happens to be --json must stay a value and
	// not toggle JSON output; that needs the = form, since a bare
	// "-m --json" is a forgotten value and now an error.
	jsonOut = false
	a, err = parseArgsE([]string{"-m=--json"}, []string{"m"}, nil)
	if err != nil || jsonOut || a.flags["m"] != "--json" {
		t.Fatalf("value --json mishandled: %+v err=%v jsonOut=%v", a, err, jsonOut)
	}
	if _, err = parseArgsE([]string{"-m", "--json"}, []string{"m"}, nil); err == nil {
		t.Fatal("-m --json: want needs-a-value error")
	}
	// --no-json overrides a config default.
	jsonOut = true
	if _, err = parseArgsE([]string{"--no-json"}, nil, nil); err != nil || jsonOut {
		t.Fatalf("--no-json not honored: err=%v jsonOut=%v", err, jsonOut)
	}
}

func TestEmitJSON(t *testing.T) {
	oldOut, oldJSON := stdout, jsonOut
	defer func() { stdout, jsonOut = oldOut, oldJSON }()
	var buf bytes.Buffer
	stdout = &buf

	jsonOut = false
	if emit(map[string]any{"a": 1}) {
		t.Fatal("emit should report false in text mode")
	}
	if buf.Len() != 0 {
		t.Fatal("emit printed in text mode")
	}

	jsonOut = true
	if !emit(map[string]any{"clean": true, "modified": strs(nil)}) {
		t.Fatal("emit should report true in JSON mode")
	}
	var decoded map[string]any
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("output is not one JSON object: %v (%q)", err, buf.String())
	}
	if decoded["clean"] != true {
		t.Fatalf("unexpected payload: %v", decoded)
	}
	// Empty lists must serialize as [], not null.
	if !strings.Contains(buf.String(), `"modified":[]`) {
		t.Fatalf("nil slice not normalized: %s", buf.String())
	}
}
