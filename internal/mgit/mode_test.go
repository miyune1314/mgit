package mgit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiffLocalModeOnlyChange(t *testing.T) {
	dir := t.TempDir()
	content := []byte("#!/bin/sh\necho hi\n")
	path := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(path, content, 0o755); err != nil {
		t.Fatal(err)
	}
	m := &meta{Owner: "o", Repo: "r", Branch: "main",
		Files: map[string]string{"run.sh": blobSHA(content)},
		Modes: map[string]string{"run.sh": "100644"}}
	modified, added, deleted, _ := diffLocal(dir, m)
	if len(modified) != 1 || modified[0] != "run.sh" || len(added)+len(deleted) != 0 {
		t.Fatalf("chmod +x: modified=%v added=%v deleted=%v", modified, added, deleted)
	}
	// Matching mode: clean.
	m.Modes["run.sh"] = "100755"
	if modified, _, _, _ := diffLocal(dir, m); len(modified) != 0 {
		t.Fatalf("matching mode should be clean, modified=%v", modified)
	}
	// Legacy meta without recorded modes: mode differences are
	// unknown, not reported (no false modified after upgrade).
	m.Modes = nil
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if modified, _, _, _ := diffLocal(dir, m); len(modified) != 0 {
		t.Fatalf("legacy meta should not report mode change, modified=%v", modified)
	}
}

func TestMetaModesRoundTripAndLegacy(t *testing.T) {
	m := &meta{Owner: "o", Repo: "r", Branch: "main",
		Files: map[string]string{"run.sh": "1"},
		Modes: map[string]string{"run.sh": "100755"}}
	data, err := marshalMeta(m)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseMeta(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Modes["run.sh"] != "100755" || got.baseMode("run.sh") != "100755" ||
		got.baseMode("other.txt") != "100644" {
		t.Fatalf("modes round trip = %v", got.Modes)
	}
	legacy, err := parseMeta([]byte(
		`{"owner":"o","repo":"r","branch":"main","files":{"run.sh":"1"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Modes != nil {
		t.Fatalf("legacy meta modes = %v, want nil (unknown)", legacy.Modes)
	}
}
