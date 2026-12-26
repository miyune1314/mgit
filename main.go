// mgit - a tiny git-like CLI backed by the GitHub Git Data API.
//
// Auth, in order:
//  1. $MGIT_TOKEN or $GITHUB_TOKEN, sent as a Bearer token.
//  2. Otherwise, a stored GitHub PAT through Muse's credential
//     surrogate mechanism, when running inside Muse. In that mode
//     the token itself is never read, printed, or stored here.
//
// No local .git directory: clone/pull/push work against a .mgit.json
// metadata file that records the base commit and the blob SHA of
// every file.
package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const version = "0.8.0"

const metaName = ".mgit.json"

var (
	authorName  = envOr("MGIT_AUTHOR_NAME", "Miyune")
	authorEmail = envOr("MGIT_AUTHOR_EMAIL", "miyune@zako.net.cn")
)

var (
	ignoreDirs     = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".wrangler": true}
	ignoreFiles    = map[string]bool{metaName: true, ".DS_Store": true}
	ignoreSuffixes = []string{".pyc"}
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func fatal(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if jsonOut {
		data, _ := json.Marshal(map[string]any{"error": msg})
		fmt.Fprintln(stderr, string(data))
	} else {
		fmt.Fprintln(stderr, msg)
	}
	os.Exit(1)
}

// ---------------------------------------------------------------- API

type apiError struct {
	Status  int
	Message string
	Body    map[string]any
}

func (e *apiError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
}

var httpClient = &http.Client{
	Timeout: 60 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return fmt.Errorf("redirect refused, verify the endpoint")
	},
}

// call performs one GitHub API request and returns (status, body).
// Body is decoded JSON (map/slice/...) unless raw is set, in which
// case it is []byte. Empty bodies (e.g. 204) return nil.
func call(method, path string, payload any, accept string, raw bool) (int, any, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	var bodyReader io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, "https://api.github.com"+path, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "muse-mgit")

	token := os.Getenv("MGIT_TOKEN")
	if token == "" {
		token = os.Getenv("GITHUB_TOKEN")
	}
	if token == "" {
		token, err = surrogateToken()
		if err != nil {
			return 0, nil, err
		}
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode >= 400 {
		parsed := map[string]any{}
		_ = json.Unmarshal(data, &parsed)
		msg, _ := parsed["message"].(string)
		if msg == "" {
			msg = resp.Status
		}
		return resp.StatusCode, nil, &apiError{Status: resp.StatusCode, Message: msg, Body: parsed}
	}
	if raw {
		return resp.StatusCode, data, nil
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return resp.StatusCode, nil, nil
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, decoded, nil
}

// callMap is call() for endpoints returning a JSON object.
func callMap(method, path string, payload any) (map[string]any, error) {
	_, body, err := call(method, path, payload, "", false)
	if err != nil {
		return nil, err
	}
	m, _ := body.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// ---------------------------------------------------------------- helpers

// parseRepoSpec parses OWNER/REPO.
func parseRepoSpec(spec string) (string, string, error) {
	parts := strings.Split(strings.Trim(spec, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("expected OWNER/REPO, got: %q", spec)
	}
	return parts[0], parts[1], nil
}

func splitRepo(spec string) (string, string) {
	owner, repo, err := parseRepoSpec(spec)
	if err != nil {
		fatal("%v", err)
	}
	return owner, repo
}

func blobSHA(content []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(content))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

type meta struct {
	Owner   string            `json:"owner"`
	Repo    string            `json:"repo"`
	Branch  string            `json:"branch"`
	BaseSHA *string           `json:"base_sha"`
	Files   map[string]string `json:"files"`
}

func (m *meta) baseShort() string {
	if m.BaseSHA == nil || *m.BaseSHA == "" {
		return "empty"
	}
	return short(*m.BaseSHA)
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// parseMeta decodes .mgit.json contents.
func parseMeta(data []byte) (*meta, error) {
	var m meta
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	return &m, nil
}

// marshalMeta encodes .mgit.json contents. Sorted map keys and a
// 2-space indent match the Python version's format; struct field
// order differs from Python's sort_keys but the file stays
// compatible both ways.
func marshalMeta(m *meta) ([]byte, error) {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func loadMeta(dir string) *meta {
	data, err := os.ReadFile(filepath.Join(dir, metaName))
	if err != nil {
		fatal("no %s in %s - clone or init first", metaName, dir)
	}
	m, err := parseMeta(data)
	if err != nil {
		fatal("invalid %s in %s: %v", metaName, dir, err)
	}
	return m
}

func saveMeta(dir string, m *meta) {
	data, err := marshalMeta(m)
	if err != nil {
		fatal("save meta: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, metaName), data, 0o644); err != nil {
		fatal("save meta: %v", err)
	}
}

type localFile struct {
	sha  string
	mode string
}

// scanLocal returns {relpath: {sha, mode}} for non-ignored local files.
func scanLocal(dir string) map[string]localFile {
	out := map[string]localFile{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir && ignoreDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if ignoreFiles[d.Name()] {
			return nil
		}
		for _, suf := range ignoreSuffixes {
			if strings.HasSuffix(d.Name(), suf) {
				return nil
			}
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		mode := "100644"
		if info, err := d.Info(); err == nil && info.Mode()&0o111 != 0 {
			mode = "100755"
		}
		out[filepath.ToSlash(rel)] = localFile{sha: blobSHA(content), mode: mode}
		return nil
	})
	if err != nil {
		fatal("scan %s: %v", dir, err)
	}
	return out
}

func diffLocal(dir string, m *meta) (modified, added, deleted []string, local map[string]localFile) {
	local = scanLocal(dir)
	for p, baseSHA := range m.Files {
		if lf, ok := local[p]; ok {
			if lf.sha != baseSHA {
				modified = append(modified, p)
			}
		} else {
			deleted = append(deleted, p)
		}
	}
	for p := range local {
		if _, ok := m.Files[p]; !ok {
			added = append(added, p)
		}
	}
	sort.Strings(modified)
	sort.Strings(added)
	sort.Strings(deleted)
	return modified, added, deleted, local
}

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
