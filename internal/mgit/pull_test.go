package mgit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPlanFromTreeIncremental(t *testing.T) {
	meta := map[string]string{"a.txt": "1", "b.txt": "2", "gone.txt": "3"}
	tree := map[string]treeEntry{
		"a.txt":   {sha: "1", mode: "100644"},
		"b.txt":   {sha: "2new", mode: "100644"},
		"new.txt": {sha: "4", mode: "100755"},
	}
	plan := planFromTree(meta, nil, tree, nil)
	if len(plan.download) != 2 || plan.download["b.txt"].sha != "2new" || plan.download["new.txt"].mode != "100755" {
		t.Fatalf("download = %v", plan.download)
	}
	if len(plan.remove) != 1 || plan.remove[0] != "gone.txt" {
		t.Fatalf("remove = %v", plan.remove)
	}
	if plan.unchanged != 1 || plan.files["a.txt"] != "1" || len(plan.files) != 3 {
		t.Fatalf("unchanged=%d files=%v", plan.unchanged, plan.files)
	}
}

func TestPlanFromTreeForceRestoresLocal(t *testing.T) {
	meta := map[string]string{"a.txt": "1", "b.txt": "2"}
	tree := map[string]treeEntry{
		"a.txt": {sha: "1", mode: "100644"},
		"b.txt": {sha: "2", mode: "100644"},
	}
	// a.txt edited locally, b.txt deleted locally; remote unchanged.
	local := map[string]localFile{"a.txt": {sha: "edited", mode: "100644"}}
	plan := planFromTree(meta, nil, tree, local)
	if len(plan.download) != 2 {
		t.Fatalf("force should restore both, download = %v", plan.download)
	}
	// Without local (normal pull) nothing downloads.
	if plan := planFromTree(meta, nil, tree, nil); len(plan.download) != 0 || plan.unchanged != 2 {
		t.Fatalf("clean pull download = %v unchanged=%d", plan.download, plan.unchanged)
	}
}

func TestPlanFromCompareModifiedRemovedRenamed(t *testing.T) {
	meta := map[string]string{"a.txt": "1", "b.txt": "2", "old.txt": "3", "run.sh": "4"}
	files := []compareFile{
		{filename: "a.txt", status: "modified", sha: "1new"},
		{filename: "b.txt", status: "removed", sha: "2"},
		{filename: "new.txt", status: "renamed", previous: "old.txt", sha: "3"},
		{filename: "run.sh", status: "modified", sha: "4new"},
	}
	modes := map[string]string{"run.sh": "100755"}
	plan, ok := planFromCompare(meta, nil, "ahead", files, modes)
	if !ok {
		t.Fatal("expected ok")
	}
	if len(plan.download) != 2 || plan.download["run.sh"].mode != "100755" {
		t.Fatalf("download = %v", plan.download)
	}
	if len(plan.remove) != 1 || plan.remove[0] != "b.txt" {
		t.Fatalf("remove = %v", plan.remove)
	}
	if len(plan.renames) != 1 || plan.renames[0] != (renamePair{"old.txt", "new.txt"}) {
		t.Fatalf("renames = %v", plan.renames)
	}
	if plan.files["new.txt"] != "3" || plan.files["a.txt"] != "1new" {
		t.Fatalf("files = %v", plan.files)
	}
	if _, gone := plan.files["b.txt"]; gone {
		t.Fatal("b.txt should be gone from files")
	}
}

func TestPlanFromCompareRenameWithEditDownloads(t *testing.T) {
	meta := map[string]string{"old.sh": "3"}
	files := []compareFile{{filename: "new.sh", status: "renamed", previous: "old.sh", sha: "3new"}}
	plan, ok := planFromCompare(meta, nil, "ahead", files, map[string]string{"old.sh": "100755"})
	if !ok || len(plan.renames) != 0 || plan.download["new.sh"].mode != "100755" ||
		len(plan.remove) != 1 || plan.remove[0] != "old.sh" {
		t.Fatalf("ok=%v plan=%+v", ok, plan)
	}
}

func TestPlanFromCompareFallsBack(t *testing.T) {
	meta := map[string]string{"a.txt": "1"}
	cases := []struct {
		status string
		files  []compareFile
	}{
		{"diverged", []compareFile{{filename: "a.txt", status: "modified", sha: "x"}}},
		{"behind", nil},
		{"ahead", []compareFile{{filename: "new.sh", status: "added", sha: "x"}}},
		{"ahead", []compareFile{{filename: "a.txt", status: "modified", sha: ""}}},
		{"ahead", make([]compareFile, 300)},
	}
	for i, c := range cases {
		if _, ok := planFromCompare(meta, nil, c.status, c.files, nil); ok {
			t.Fatalf("case %d should fall back", i)
		}
	}
	if plan, ok := planFromCompare(meta, nil, "identical", nil, nil); !ok || len(plan.download) != 0 {
		t.Fatalf("identical: ok=%v plan=%+v", ok, plan)
	}
}

func TestPruneEmptyDirs(t *testing.T) {
	dir := t.TempDir()
	deep := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	pruneEmptyDirs(dir, []string{"a/b/gone.txt"})
	if _, err := os.Stat(deep); !os.IsNotExist(err) {
		t.Fatal("empty a/b should be pruned")
	}
	if _, err := os.Stat(filepath.Join(dir, "a", "keep.txt")); err != nil {
		t.Fatal("non-empty a/ must stay")
	}
}

func TestPlanFromTreeModeOnlyChange(t *testing.T) {
	meta := map[string]string{"run.sh": "1", "a.txt": "2"}
	modes := map[string]string{"run.sh": "100644", "a.txt": "100644"}
	tree := map[string]treeEntry{
		"run.sh": {sha: "1", mode: "100755"}, // chmod +x only
		"a.txt":  {sha: "2", mode: "100644"},
	}
	plan := planFromTree(meta, modes, tree, nil)
	if len(plan.download) != 1 || plan.download["run.sh"].mode != "100755" {
		t.Fatalf("mode-only change should download run.sh, download = %v", plan.download)
	}
	if plan.modes["run.sh"] != "100755" || plan.modes["a.txt"] != "100644" {
		t.Fatalf("plan modes = %v", plan.modes)
	}
	// Legacy checkout (modes unknown): no mode-based download, but
	// the plan still records the tree's modes for next time.
	plan = planFromTree(meta, nil, tree, nil)
	if len(plan.download) != 0 || plan.modes["run.sh"] != "100755" {
		t.Fatalf("legacy: download=%v modes=%v", plan.download, plan.modes)
	}
	// --force restores a locally flipped executable bit.
	local := map[string]localFile{
		"run.sh": {sha: "1", mode: "100644"},
		"a.txt":  {sha: "2", mode: "100755"},
	}
	plan = planFromTree(meta, modes, tree, local)
	if len(plan.download) != 2 {
		t.Fatalf("force should restore both modes, download = %v", plan.download)
	}
}

func TestPlanFromCompareModeOnlyFallsBack(t *testing.T) {
	meta := map[string]string{"run.sh": "1"}
	modes := map[string]string{"run.sh": "100644"}
	// Same blob SHA but status modified: mode-only change.
	files := []compareFile{{filename: "run.sh", status: "modified", sha: "1"}}
	if _, ok := planFromCompare(meta, modes, "ahead", files, nil); ok {
		t.Fatal("mode-only compare entry should fall back to full tree")
	}
}

func TestWriteFileErrModeDowngrade(t *testing.T) {
	dir := t.TempDir()
	if err := writeFileErr(dir, "run.sh", []byte("x\n"), "100755"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "run.sh")); info.Mode()&0o111 == 0 {
		t.Fatal("100755 should be executable")
	}
	if err := writeFileErr(dir, "run.sh", []byte("x\n"), "100644"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "run.sh")); info.Mode()&0o111 != 0 {
		t.Fatalf("100644 should clear executable bit, mode = %v", info.Mode())
	}
}
