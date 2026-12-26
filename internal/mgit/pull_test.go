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
	plan := planFromTree(meta, tree, nil)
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
	plan := planFromTree(meta, tree, local)
	if len(plan.download) != 2 {
		t.Fatalf("force should restore both, download = %v", plan.download)
	}
	// Without local (normal pull) nothing downloads.
	if plan := planFromTree(meta, tree, nil); len(plan.download) != 0 || plan.unchanged != 2 {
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
	plan, ok := planFromCompare(meta, "ahead", files, modes)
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
	plan, ok := planFromCompare(meta, "ahead", files, map[string]string{"old.sh": "100755"})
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
		if _, ok := planFromCompare(meta, c.status, c.files, nil); ok {
			t.Fatalf("case %d should fall back", i)
		}
	}
	if plan, ok := planFromCompare(meta, "identical", nil, nil); !ok || len(plan.download) != 0 {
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
