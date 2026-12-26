package mgit

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

func defaultBranch(owner, repo string) string {
	body, err := callMap("GET", fmt.Sprintf("/repos/%s/%s", owner, repo), nil)
	if err != nil {
		fatal("%v", err)
	}
	return str(body, "default_branch")
}

// branchHead returns the commit SHA of branch, or "" if empty/missing.
func branchHead(owner, repo, branch string) string {
	body, err := callMap("GET", fmt.Sprintf("/repos/%s/%s/git/ref/heads/%s", owner, repo, branch), nil)
	if err != nil {
		if ae, ok := err.(*apiError); ok && (ae.Status == 404 || ae.Status == 409) {
			return ""
		}
		fatal("%v", err)
	}
	obj, _ := body["object"].(map[string]any)
	return str(obj, "sha")
}

type treeEntry struct {
	sha  string
	mode string
}

// fetchTree returns {path: {sha, mode}} for all blobs at ref.
func fetchTree(owner, repo, ref string) map[string]treeEntry {
	body, err := callMap("GET", fmt.Sprintf("/repos/%s/%s/git/trees/%s?recursive=1", owner, repo, ref), nil)
	if err != nil {
		fatal("%v", err)
	}
	out := map[string]treeEntry{}
	if truncated, _ := body["truncated"].(bool); !truncated {
		for _, e := range toList(body["tree"]) {
			if str(e, "type") == "blob" {
				out[str(e, "path")] = treeEntry{sha: str(e, "sha"), mode: modeOr(e)}
			}
		}
		return out
	}
	// Truncated: walk subtrees breadth-first.
	type item struct{ prefix, sha string }
	queue := []item{{"", ref}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		body, err := callMap("GET", fmt.Sprintf("/repos/%s/%s/git/trees/%s", owner, repo, cur.sha), nil)
		if err != nil {
			fatal("%v", err)
		}
		for _, e := range toList(body["tree"]) {
			path := cur.prefix + str(e, "path")
			switch str(e, "type") {
			case "tree":
				queue = append(queue, item{path + "/", str(e, "sha")})
			case "blob":
				out[path] = treeEntry{sha: str(e, "sha"), mode: modeOr(e)}
			}
		}
	}
	return out
}

func modeOr(e map[string]any) string {
	if m := str(e, "mode"); m != "" {
		return m
	}
	return "100644"
}

func toList(v any) []map[string]any {
	arr, _ := v.([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func downloadBlob(owner, repo, sha string) []byte {
	_, body, err := call("GET", fmt.Sprintf("/repos/%s/%s/git/blobs/%s", owner, repo, sha),
		nil, "application/vnd.github.raw+json", true)
	if err != nil {
		fatal("%v", err)
	}
	data, _ := body.([]byte)
	return data
}

func writeFile(dir, rel string, content []byte, mode string) {
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		fatal("%v", err)
	}
	perm := os.FileMode(0o644)
	if mode == "100755" {
		perm = 0o755
	}
	if err := os.WriteFile(full, content, perm); err != nil {
		fatal("%v", err)
	}
	if mode == "100755" {
		_ = os.Chmod(full, 0o755)
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
