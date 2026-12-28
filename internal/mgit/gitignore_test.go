package mgit

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// scanTree builds a temp tree from {relpath: content}, scans it
// with the given tracked set, and returns sorted result paths.
func scanTree(t *testing.T, files map[string]string, tracked map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := scanLocal(dir, tracked)
	paths := make([]string, 0, len(got))
	for p := range got {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	// Ignored files must still exist on disk.
	for rel := range files {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("file %s missing after scan: %v", rel, err)
		}
	}
	return paths
}

func equalPaths(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestGitignoreScan(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		tracked map[string]string
		want    []string
	}{
		{
			name: "directory rule prunes generated output",
			files: map[string]string{
				".gitignore":        "public/\n",
				"index.md":          "hi",
				"public/index.html": "gen",
				"public/css/a.css":  "gen",
				"sub/public/x.txt":  "gen",
			},
			want: []string{".gitignore", "index.md"},
		},
		{
			name: "wildcard and negation",
			files: map[string]string{
				".gitignore":    "*.log\n!important.log\n",
				"a.log":         "x",
				"sub/b.log":     "x",
				"important.log": "x",
				"sub/keep.txt":  "x",
			},
			want: []string{".gitignore", "important.log", "sub/keep.txt"},
		},
		{
			name: "anchored vs unanchored",
			files: map[string]string{
				".gitignore":    "/dist\nbuild\n",
				"dist/a.js":     "x",
				"sub/dist/b.js": "x",
				"build/c.js":    "x",
				"sub/build/d":   "x",
				"src/main.go":   "x",
			},
			want: []string{".gitignore", "src/main.go", "sub/dist/b.js"},
		},
		{
			name: "nested gitignore only affects its subtree",
			files: map[string]string{
				".gitignore":       "*.tmp\n",
				"sub/.gitignore":   "secret.txt\n",
				"sub/secret.txt":   "x",
				"other/secret.txt": "x",
				"sub/a.tmp":        "x",
				"sub/ok.txt":       "x",
			},
			want: []string{".gitignore", "other/secret.txt", "sub/.gitignore", "sub/ok.txt"},
		},
		{
			name: "nested negation overrides root",
			files: map[string]string{
				".gitignore":     "*.log\n",
				"sub/.gitignore": "!keep.log\n",
				"a.log":          "x",
				"sub/keep.log":   "x",
				"sub/drop.log":   "x",
			},
			want: []string{".gitignore", "sub/.gitignore", "sub/keep.log"},
		},
		{
			name: "double star patterns",
			files: map[string]string{
				".gitignore":      "**/gen/**\ndocs/**/draft.md\n",
				"gen/a.txt":       "x",
				"x/gen/b/c.txt":   "x",
				"x/keep.txt":      "x",
				"docs/draft.md":   "x",
				"docs/a/draft.md": "x",
				"docs/a/final.md": "x",
			},
			want: []string{".gitignore", "docs/a/final.md", "x/keep.txt"},
		},
		{
			name: "dir-only does not match files, comments and escapes",
			files: map[string]string{
				".gitignore": "# comment\n\nbuild/\n\\#hash.txt\n",
				"build":      "a file, not a dir",
				"#hash.txt":  "x",
				"keep.txt":   "x",
			},
			want: []string{".gitignore", "build", "keep.txt"},
		},
		{
			name: "star-star contents with negation re-include",
			files: map[string]string{
				".gitignore":      "public/*\n!public/keep.txt\n",
				"public/a.html":   "x",
				"public/keep.txt": "x",
			},
			want: []string{".gitignore", "public/keep.txt"},
		},
		{
			name: "excluded parent cannot be re-included (git semantics)",
			files: map[string]string{
				".gitignore":      "public/\n!public/keep.txt\n",
				"public/keep.txt": "x",
				"index.md":        "x",
			},
			want: []string{".gitignore", "index.md"},
		},
		{
			name: "tracked files exempt, untracked siblings still ignored",
			files: map[string]string{
				".gitignore":          "public/\n*.log\n",
				"public/tracked.html": "x",
				"public/new.html":     "x",
				"tracked.log":         "x",
				"new.log":             "x",
				"index.md":            "x",
			},
			tracked: map[string]string{
				"public/tracked.html": "sha",
				"tracked.log":         "sha",
			},
			want: []string{".gitignore", "index.md", "public/tracked.html", "tracked.log"},
		},
		{
			name: "question mark and character class",
			files: map[string]string{
				".gitignore": "file?.txt\n[ab].md\n[!x].rst\n",
				"file1.txt":  "x",
				"file12.txt": "x",
				"a.md":       "x",
				"c.md":       "x",
				"x.rst":      "x",
				"y.rst":      "x",
			},
			want: []string{".gitignore", "c.md", "file12.txt", "x.rst"},
		},
		{
			name: "mid-path anchored pattern",
			files: map[string]string{
				".gitignore":      "doc/frotz\n",
				"doc/frotz/a.txt": "x",
				"a/doc/frotz/b":   "x",
				"doc/keep.txt":    "x",
			},
			want: []string{".gitignore", "a/doc/frotz/b", "doc/keep.txt"},
		},
		{
			name: "no gitignore keeps everything except builtins",
			files: map[string]string{
				"a.txt":               "x",
				"node_modules/pkg.js": "x",
				".DS_Store":           "x",
				"sub/b.txt":           "x",
			},
			want: []string{"a.txt", "sub/b.txt"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := scanTree(t, c.files, c.tracked)
			if !equalPaths(got, c.want) {
				t.Errorf("scan = %v, want %v", got, c.want)
			}
		})
	}
}

func TestGitignoreParse(t *testing.T) {
	pats := parseGitignore("# c\n\n*.log \n\\!literal\n/dist/\n", "")
	if len(pats) != 3 {
		t.Fatalf("parsed %d patterns, want 3: %+v", len(pats), pats)
	}
	if pats[0].negate || pats[0].anchored || pats[0].segments[0] != "*.log" {
		t.Errorf("pattern 0 = %+v", pats[0])
	}
	if pats[1].negate || pats[1].segments[0] != "!literal" {
		t.Errorf("pattern 1 = %+v", pats[1])
	}
	if !pats[2].anchored || !pats[2].dirOnly || pats[2].segments[0] != "dist" {
		t.Errorf("pattern 2 = %+v", pats[2])
	}
}
