package mgit

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Incremental pull.
//
// Blob downloads were already skipped for unchanged files (blob SHA
// comparison against .mgit.json), but every pull still fetched the
// full recursive tree. Now the fast path asks the Compare API what
// changed between the base commit and the remote head and applies
// only that: modified files download, removed files delete, pure
// renames move locally without any download. Anything the compare
// view cannot describe exactly -- added files (the compare payload
// carries no file mode, so an added executable would lose its bit),
// a diverged history, or a change set large enough to risk the
// API's 300-file truncation -- falls back to the full-tree plan,
// which still downloads only changed blobs.

type renamePair struct{ from, to string }

type pullPlan struct {
	download  map[string]treeEntry
	remove    []string
	renames   []renamePair
	files     map[string]string // resulting .mgit.json file map
	modes     map[string]string // resulting modes; nil if unknown
	unchanged int
}

// planFromTree diffs the remote tree against the recorded base.
// When local is non-nil (--force), files whose local content differs
// from the remote are downloaded too, restoring local edits and
// deletions even where the remote did not move.
func planFromTree(metaFiles, metaModes map[string]string, tree map[string]treeEntry, local map[string]localFile) *pullPlan {
	plan := &pullPlan{download: map[string]treeEntry{}, files: map[string]string{},
		modes: map[string]string{}}
	for path, e := range tree {
		plan.files[path] = e.sha
		plan.modes[path] = e.mode
		changed := metaFiles[path] != e.sha
		if metaModes != nil {
			baseMode := metaModes[path]
			if baseMode == "" {
				baseMode = "100644"
			}
			if baseMode != e.mode {
				changed = true // mode-only remote change
			}
		}
		if local != nil {
			if lf, ok := local[path]; !ok || lf.sha != e.sha || lf.mode != e.mode {
				changed = true
			}
		}
		if changed {
			plan.download[path] = e
		}
	}
	for path := range metaFiles {
		if _, ok := tree[path]; !ok {
			plan.remove = append(plan.remove, path)
		}
	}
	sort.Strings(plan.remove)
	plan.unchanged = len(tree) - len(plan.download)
	return plan
}

type compareFile struct {
	filename string
	status   string
	previous string
	sha      string
}

// planFromCompare builds a plan from a Compare API file list.
// ok=false means the caller should fall back to the full tree.
// localModes preserves the executable bit of modified/renamed
// files, which the compare payload does not report.
func planFromCompare(metaFiles, metaModes map[string]string, status string, files []compareFile, localModes map[string]string) (*pullPlan, bool) {
	if status != "ahead" && status != "identical" {
		return nil, false
	}
	if len(files) >= 300 { // compare truncates at 300 files
		return nil, false
	}
	plan := &pullPlan{download: map[string]treeEntry{}, files: map[string]string{}}
	for p, sha := range metaFiles {
		plan.files[p] = sha
	}
	if metaModes != nil {
		plan.modes = map[string]string{}
		for p, mode := range metaModes {
			plan.modes[p] = mode
		}
	}
	mode := func(path string) string {
		if m := localModes[path]; m != "" {
			return m
		}
		return "100644"
	}
	for _, f := range files {
		switch f.status {
		case "modified", "changed":
			if f.sha == "" {
				return nil, false
			}
			if metaFiles[f.filename] == f.sha {
				// Same blob, still "modified": a mode-only
				// change, which the compare payload cannot
				// describe. Full tree.
				return nil, false
			}
			plan.download[f.filename] = treeEntry{sha: f.sha, mode: mode(f.filename)}
			plan.files[f.filename] = f.sha
			if plan.modes != nil {
				plan.modes[f.filename] = mode(f.filename)
			}
		case "removed":
			if _, ok := plan.files[f.filename]; ok {
				plan.remove = append(plan.remove, f.filename)
				delete(plan.files, f.filename)
				delete(plan.modes, f.filename)
			}
		case "renamed":
			if f.sha == "" || f.previous == "" {
				return nil, false
			}
			delete(plan.files, f.previous)
			plan.files[f.filename] = f.sha
			if plan.modes != nil {
				plan.modes[f.filename] = mode(f.previous)
				delete(plan.modes, f.previous)
			}
			if metaFiles[f.previous] == f.sha {
				// Pure rename: move locally, no download.
				plan.renames = append(plan.renames, renamePair{f.previous, f.filename})
			} else {
				plan.remove = append(plan.remove, f.previous)
				plan.download[f.filename] = treeEntry{sha: f.sha, mode: mode(f.previous)}
			}
		default:
			// added/copied/unknown: no mode in the payload, so an
			// executable would silently lose its bit. Full tree.
			return nil, false
		}
	}
	sort.Strings(plan.remove)
	plan.unchanged = len(plan.files) - len(plan.download)
	return plan, true
}

// fetchComparePlan tries the Compare API fast path, comparing the
// base commit against the branch name so no separate ref lookup is
// needed; the head SHA comes from the returned commit list. Returns
// (nil, "") on any doubt, leaving the caller to use the full tree.
func fetchComparePlan(m *meta, local map[string]localFile) (*pullPlan, string) {
	if m.BaseSHA == nil || *m.BaseSHA == "" {
		return nil, ""
	}
	body, err := callMap("GET",
		fmt.Sprintf("/repos/%s/%s/compare/%s...%s", m.Owner, m.Repo, *m.BaseSHA, m.Branch), nil)
	if err != nil {
		return nil, ""
	}
	commits := toList(body["commits"])
	head := *m.BaseSHA
	if len(commits) > 0 {
		if total, _ := body["total_commits"].(float64); int(total) > len(commits) {
			return nil, "" // commit list truncated; head unknown
		}
		head = str(commits[len(commits)-1], "sha")
		if head == "" {
			return nil, ""
		}
	}
	var files []compareFile
	for _, f := range toList(body["files"]) {
		files = append(files, compareFile{
			filename: str(f, "filename"),
			status:   str(f, "status"),
			previous: str(f, "previous_filename"),
			sha:      str(f, "sha"),
		})
	}
	localModes := map[string]string{}
	for p, lf := range local {
		localModes[p] = lf.mode
	}
	plan, ok := planFromCompare(m.Files, m.Modes, str(body, "status"), files, localModes)
	if !ok {
		return nil, ""
	}
	return plan, head
}

// pruneEmptyDirs removes now-empty parent directories of removed
// files, stopping at the checkout root.
func pruneEmptyDirs(dir string, removed []string) {
	seen := map[string]bool{}
	for _, path := range removed {
		parent := filepath.Dir(filepath.Join(dir, filepath.FromSlash(path)))
		for parent != dir && strings.HasPrefix(parent, dir) && !seen[parent] {
			seen[parent] = true
			if err := os.Remove(parent); err != nil {
				break // not empty
			}
			parent = filepath.Dir(parent)
		}
	}
}

func applyPullPlan(owner, repo, dir string, plan *pullPlan) {
	downloadFiles(owner, repo, dir, plan.download, sortedKeys(plan.download))
	for _, r := range plan.renames {
		from := filepath.Join(dir, filepath.FromSlash(r.from))
		to := filepath.Join(dir, filepath.FromSlash(r.to))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			fatal("%v", err)
		}
		if err := os.Rename(from, to); err != nil {
			fatal("%v", err)
		}
	}
	for _, path := range plan.remove {
		_ = os.Remove(filepath.Join(dir, filepath.FromSlash(path)))
	}
	pruneEmptyDirs(dir, plan.remove)
}
