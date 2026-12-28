package mgit

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"
)

// Inline tree content: the Git Trees API accepts a "content"
// string per entry and creates the blob server-side, so a whole
// chunk of text files costs one mutative request instead of one
// content-generating blob POST per file (the secondary-rate-limit
// trigger). Binary or large files still go through the Blobs API
// (base64), serialized and paced by call().
const (
	inlineMaxFileBytes  = 1 << 20 // per-file inline cap
	inlineChunkBytes    = 8 << 20 // content bytes per tree request
	inlineChunkMaxItems = 500     // entries per tree request
)

// inlineEligible reports whether content can ride inline in a
// tree entry: it must survive JSON string encoding byte-exactly,
// i.e. be valid UTF-8 without NULs, and be small enough.
func inlineEligible(content []byte) bool {
	return len(content) <= inlineMaxFileBytes &&
		utf8.Valid(content) &&
		!bytes.Contains(content, []byte{0})
}

// chunkTreeEntries splits entries into tree-sized chunks by total
// inline content bytes and entry count. sizes[i] is entry i's
// inline content size (0 for sha/deletion entries).
func chunkTreeEntries(entries []map[string]any, sizes []int) [][]map[string]any {
	var chunks [][]map[string]any
	var cur []map[string]any
	curBytes := 0
	for i, e := range entries {
		if len(cur) > 0 && (len(cur) >= inlineChunkMaxItems || curBytes+sizes[i] > inlineChunkBytes) {
			chunks = append(chunks, cur)
			cur = nil
			curBytes = 0
		}
		cur = append(cur, e)
		curBytes += sizes[i]
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks
}

func authorPayload() map[string]any {
	return map[string]any{"name": authorName, "email": authorEmail}
}

func cmdPush(dir, message, branchFlag string) {
	if dir == "" {
		dir = "."
	}
	m := loadMeta(dir)
	owner, repo := m.Owner, m.Repo
	branch := branchFlag
	if branch == "" {
		branch = m.Branch
	}
	modified, added, deleted, local := diffLocal(dir, m)
	if len(modified)+len(added)+len(deleted) == 0 {
		if !emit(map[string]any{"pushed": false, "reason": "no changes",
			"owner": owner, "repo": repo, "branch": branch}) {
			fmt.Println("nothing to push (no changes)")
		}
		return
	}
	head := branchHead(owner, repo, branch)
	base := ""
	if m.BaseSHA != nil {
		base = *m.BaseSHA
	}
	if head != "" && head != base {
		fatal("remote moved: %s is at %s, your base is %s - clone/pull that branch first",
			branch, short(head), m.baseShort())
	}
	var treeEntries []map[string]any
	refExists := head != ""
	if head == "" && base != "" {
		// New branch in a non-empty repo: parent on our base and
		// create the ref below instead of bootstrapping.
		head = base
	}
	if head == "" {
		// Git Data API refuses blob/tree creation on an empty repo
		// (409). Bootstrap with a placeholder via the Contents API,
		// deleted again in the real commit below.
		body, err := callMap("PUT", fmt.Sprintf("/repos/%s/%s/contents/.mgit-placeholder", owner, repo),
			map[string]any{
				"message":   "mgit: bootstrap empty repo",
				"content":   base64.StdEncoding.EncodeToString([]byte("init\n")),
				"branch":    branch,
				"author":    authorPayload(),
				"committer": authorPayload(),
			})
		if err != nil {
			fatal("%v", err)
		}
		commit, _ := body["commit"].(map[string]any)
		head = str(commit, "sha")
		refExists = true
		if _, ok := local[".mgit-placeholder"]; !ok {
			treeEntries = append(treeEntries, map[string]any{
				"path": ".mgit-placeholder", "mode": "100644", "type": "blob", "sha": nil,
			})
		}
	}
	// Build tree entries: text files inline (batched into tree
	// requests below), binary/large files as individual blobs.
	// Identical binary contents upload once. Blob POSTs are
	// serialized and paced inside call().
	upload := append(append([]string{}, modified...), added...)
	entrySizes := make([]int, len(treeEntries))
	blobByContent := map[string]string{}
	for _, path := range upload {
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil {
			fatal("%v", err)
		}
		entry := map[string]any{"path": path, "mode": local[path].mode, "type": "blob"}
		size := 0
		if inlineEligible(content) {
			entry["content"] = string(content)
			size = len(content)
		} else {
			key := blobSHA(content)
			sha, seen := blobByContent[key]
			if !seen {
				body, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/git/blobs", owner, repo),
					map[string]any{
						"content":  base64.StdEncoding.EncodeToString(content),
						"encoding": "base64",
					})
				if err != nil {
					fatal("%v", err)
				}
				sha = str(body, "sha")
				blobByContent[key] = sha
			}
			entry["sha"] = sha
		}
		treeEntries = append(treeEntries, entry)
		entrySizes = append(entrySizes, size)
	}
	for _, path := range deleted {
		treeEntries = append(treeEntries, map[string]any{
			"path": path, "mode": "100644", "type": "blob", "sha": nil,
		})
		entrySizes = append(entrySizes, 0)
	}
	// Create the tree in chunks, chaining base_tree so each chunk
	// builds on the previous one. Normally a single request.
	baseTree := ""
	if head != "" {
		commit, err := callMap("GET", fmt.Sprintf("/repos/%s/%s/git/commits/%s", owner, repo, head), nil)
		if err != nil {
			fatal("%v", err)
		}
		tree, _ := commit["tree"].(map[string]any)
		baseTree = str(tree, "sha")
	}
	var tree map[string]any
	for _, chunk := range chunkTreeEntries(treeEntries, entrySizes) {
		treePayload := map[string]any{"tree": chunk}
		if baseTree != "" {
			treePayload["base_tree"] = baseTree
		}
		var err error
		tree, err = callMap("POST", fmt.Sprintf("/repos/%s/%s/git/trees", owner, repo), treePayload)
		if err != nil {
			fatal("%v", err)
		}
		baseTree = str(tree, "sha")
	}
	parents := []string{}
	if head != "" {
		parents = []string{head}
	}
	commitPayload := map[string]any{
		"message":   message,
		"tree":      str(tree, "sha"),
		"parents":   parents,
		"author":    authorPayload(),
		"committer": authorPayload(),
	}
	// Sign when a key is available: pin author/committer dates so
	// the commit object GitHub builds matches the signed bytes.
	if keyPath := signingKeyPath(); keyPath != "" {
		if key, err := loadSigningKey(keyPath); err == nil {
			// GitHub normalizes ident timezones to UTC in the
			// commit object, so sign the UTC rendering.
			now := time.Now().UTC()
			ident := map[string]any{
				"name":  authorName,
				"email": authorEmail,
				"date":  now.Format(time.RFC3339),
			}
			commitPayload["author"] = ident
			commitPayload["committer"] = ident
			content := commitContent(str(tree, "sha"), parents,
				authorName, authorEmail, now, message)
			commitPayload["signature"] = sshSignGit(key, content)
		}
	}
	commit, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/git/commits", owner, repo),
		commitPayload)
	if err != nil {
		fatal("%v", err)
	}
	commitSHA := str(commit, "sha")
	if refExists {
		if _, err := callMap("PATCH", fmt.Sprintf("/repos/%s/%s/git/refs/heads/%s", owner, repo, branch),
			map[string]any{"sha": commitSHA, "force": false}); err != nil {
			fatal("%v", err)
		}
	} else {
		if _, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/git/refs", owner, repo),
			map[string]any{"ref": "refs/heads/" + branch, "sha": commitSHA}); err != nil {
			fatal("%v", err)
		}
	}
	m.Branch = branch
	m.BaseSHA = &commitSHA
	m.Files = map[string]string{}
	for p, lf := range local {
		m.Files[p] = lf.sha
	}
	saveMeta(dir, m)
	if !emit(map[string]any{"pushed": true, "sha": commitSHA, "owner": owner,
		"repo": repo, "branch": branch, "message": message,
		"modified": strs(modified), "added": strs(added), "deleted": strs(deleted)}) {
		fmt.Printf("pushed %s to %s/%s@%s: %s\n", short(commitSHA), owner, repo, branch, message)
		fmt.Printf("  %d modified, %d added, %d deleted\n", len(modified), len(added), len(deleted))
	}
}
