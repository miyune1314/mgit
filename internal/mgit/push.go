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

// maxBlobBytes is GitHub's per-blob size limit. Kept as a variable so
// tests can exercise the preflight without allocating 100 MiB files.
var maxBlobBytes int64 = 100 * 1024 * 1024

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
	if err := pushErr(dir, message, branchFlag); err != nil {
		fatal("%v", err)
	}
}

func pushErr(dir, message, branchFlag string) error {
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
		return nil
	}
	upload := append(append([]string{}, modified...), added...)
	// Reject an oversized upload before any mutative API request. scanLocal
	// records the on-disk size, so this does not need to read huge files again.
	for _, path := range upload {
		if size := local[path].size; size > maxBlobBytes {
			return fmt.Errorf("file %s is %d bytes (%s), exceeding GitHub's 100 MB blob limit", path, size, humanSize(size))
		}
	}
	// Preflight content classification and file stability before the optional
	// empty-repository bootstrap PUT or any blob/tree/commit/ref mutation.
	inlineSizeByPath := make(map[string]int, len(upload))
	blobCount, inlineCount := 0, 0
	uniqueBlobSHAs := map[string]bool{}
	for _, path := range upload {
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil {
			return err
		}
		if int64(len(content)) > maxBlobBytes {
			return fmt.Errorf("file %s is %d bytes (%s), exceeding GitHub's 100 MB blob limit", path, len(content), humanSize(int64(len(content))))
		}
		if blobSHA(content) != local[path].sha {
			return fmt.Errorf("file changed while preparing push: %s", path)
		}
		if inlineEligible(content) {
			inlineCount++
			inlineSizeByPath[path] = len(content)
		} else {
			blobCount++
			uniqueBlobSHAs[local[path].sha] = true
		}
	}
	head := branchHead(owner, repo, branch)
	base := ""
	if m.BaseSHA != nil {
		base = *m.BaseSHA
	}
	// The fingerprint keys on the checkout base, not the remote
	// head: for an empty repo the head only exists after the
	// bootstrap placeholder commit, and a resumed push must still
	// match the checkpoint written before that commit existed.
	checkpointFingerprint, err := makePushFingerprint(owner, repo, branch, base, upload, deleted, local)
	if err != nil {
		return fmt.Errorf("fingerprint push: %w", err)
	}
	checkpoint, resumed := loadPushCheckpoint(dir, checkpointFingerprint)
	if !resumed {
		// An invalid or mismatched checkpoint is stale state. Removing it is
		// best effort; the next successful save will replace it if needed.
		_ = os.Remove(filepath.Join(dir, pushCheckpointName))
		checkpoint = &pushCheckpoint{Fingerprint: checkpointFingerprint, UploadedBlobs: map[string]string{}}
	}
	checkpointWriteWarned := false
	saveCheckpoint := func() {
		if err := savePushCheckpoint(dir, checkpoint); err != nil && !checkpointWriteWarned {
			fmt.Fprintf(stderr, "mgit: warning: could not save push checkpoint: %v\n", err)
			checkpointWriteWarned = true
		}
	}
	// A resumed empty-repo push finds its own bootstrap commit at
	// the branch head; that is not the remote having moved.
	resumedBootstrap := resumed && base == "" && head != "" && checkpoint.BootstrapHead == head
	if head != "" && head != base && !resumedBootstrap {
		return fmt.Errorf("remote moved: %s is at %s, your base is %s - clone/pull that branch first",
			branch, short(head), m.baseShort())
	}
	refExists := head != ""
	if head == "" && base != "" {
		// New branch from this checkout's base commit.
		head = base
	}
	var treeEntries []map[string]any
	if base == "" && (head == "" || resumedBootstrap) && local[".mgit-placeholder"].sha == "" {
		treeEntries = append(treeEntries, map[string]any{
			"path": ".mgit-placeholder", "mode": "100644", "type": "blob", "sha": nil,
		})
	}
	entrySizes := make([]int, len(treeEntries))
	for _, path := range upload {
		entrySizes = append(entrySizes, inlineSizeByPath[path])
	}
	for range deleted {
		entrySizes = append(entrySizes, 0)
	}
	dummyEntries := make([]map[string]any, len(entrySizes))
	plannedChunks := chunkTreeEntries(dummyEntries, entrySizes)
	if resumed && checkpoint.ChunksDone > len(plannedChunks) {
		// Chunking is deterministic for this fingerprint. A checkpoint past
		// the current plan cannot be trusted, so discard all recorded work.
		checkpoint = &pushCheckpoint{Fingerprint: checkpointFingerprint, UploadedBlobs: map[string]string{}}
		resumed = false
		_ = os.Remove(filepath.Join(dir, pushCheckpointName))
	} else if resumed {
		fmt.Fprintf(stderr, "mgit: resuming push checkpoint (%d blobs, %d tree chunks complete)\n",
			len(checkpoint.UploadedBlobs), checkpoint.ChunksDone)
	}

	// Determine deterministic tree chunking before mutative requests so large
	// pushes can report the full plan up front.
	largePush := len(upload)+len(deleted) > 50 || len(plannedChunks) > 1 || blobCount > 10
	if largePush {
		fmt.Fprintf(stderr, "mgit: pushing %d files (%d inline, %d blob files, %d unique blobs), %d tree requests\n",
			len(upload)+len(deleted), inlineCount, blobCount, len(uniqueBlobSHAs), len(plannedChunks))
	}
	if head == "" {
		// Git Data API refuses blob/tree creation on an empty repo (409).
		// Bootstrap with a placeholder via Contents, then remove it in-tree.
		body, err := callMap("PUT", fmt.Sprintf("/repos/%s/%s/contents/.mgit-placeholder", owner, repo),
			map[string]any{
				"message":   "mgit: bootstrap empty repo",
				"content":   base64.StdEncoding.EncodeToString([]byte("init\n")),
				"branch":    branch,
				"author":    authorPayload(),
				"committer": authorPayload(),
			})
		if err != nil {
			return err
		}
		commit, _ := body["commit"].(map[string]any)
		head = str(commit, "sha")
		refExists = true
		checkpoint.BootstrapHead = head
		saveCheckpoint()
	}
	// Build tree entries: text files inline (batched into tree
	// requests below), binary/large files as individual blobs.
	// Identical binary contents upload once. Blob POSTs are
	// serialized and paced inside call().
	blobByContent := make(map[string]string, len(checkpoint.UploadedBlobs))
	for contentSHA, uploadedSHA := range checkpoint.UploadedBlobs {
		blobByContent[contentSHA] = uploadedSHA
	}
	blobProgress := 0
	blobProgressSeen := map[string]bool{}
	for _, path := range upload {
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil {
			return err
		}
		entry := map[string]any{"path": path, "mode": local[path].mode, "type": "blob"}
		if inlineEligible(content) {
			entry["content"] = string(content)
		} else {
			key := blobSHA(content)
			sha, seen := blobByContent[key]
			if !blobProgressSeen[key] {
				blobProgressSeen[key] = true
				blobProgress++
				if largePush {
					note := ""
					if seen {
						note = " (resumed/deduplicated)"
					}
					fmt.Fprintf(stderr, "mgit: blob %d/%d %s%s\n", blobProgress, len(uniqueBlobSHAs), path, note)
				}
			}
			if !seen {
				body, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/git/blobs", owner, repo),
					map[string]any{
						"content":  base64.StdEncoding.EncodeToString(content),
						"encoding": "base64",
					})
				if err != nil {
					return err
				}
				sha = str(body, "sha")
				blobByContent[key] = sha
				checkpoint.UploadedBlobs[key] = sha
				saveCheckpoint()
			}
			entry["sha"] = sha
		}
		treeEntries = append(treeEntries, entry)
	}
	for _, path := range deleted {
		treeEntries = append(treeEntries, map[string]any{
			"path": path, "mode": "100644", "type": "blob", "sha": nil,
		})
	}
	// Create the tree in chunks, chaining base_tree so each chunk
	// builds on the previous one. Normally a single request.
	baseTree := ""
	if head != "" {
		commit, err := callMap("GET", fmt.Sprintf("/repos/%s/%s/git/commits/%s", owner, repo, head), nil)
		if err != nil {
			return err
		}
		tree, _ := commit["tree"].(map[string]any)
		baseTree = str(tree, "sha")
	}
	chunks := chunkTreeEntries(treeEntries, entrySizes)
	if checkpoint.ChunksDone > 0 {
		baseTree = checkpoint.BaseTree
	}
	var tree map[string]any
	for i := checkpoint.ChunksDone; i < len(chunks); i++ {
		chunk := chunks[i]
		if largePush {
			fmt.Fprintf(stderr, "mgit: tree chunk %d/%d (%d entries)\n", i+1, len(chunks), len(chunk))
		}
		treePayload := map[string]any{"tree": chunk}
		if baseTree != "" {
			treePayload["base_tree"] = baseTree
		}
		var err error
		tree, err = callMap("POST", fmt.Sprintf("/repos/%s/%s/git/trees", owner, repo), treePayload)
		if err != nil {
			return err
		}
		baseTree = str(tree, "sha")
		checkpoint.ChunksDone = i + 1
		checkpoint.BaseTree = baseTree
		saveCheckpoint()
	}
	if tree == nil && checkpoint.ChunksDone > 0 {
		tree = map[string]any{"sha": checkpoint.BaseTree}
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
		return err
	}
	commitSHA := str(commit, "sha")
	if refExists {
		if _, err := callMap("PATCH", fmt.Sprintf("/repos/%s/%s/git/refs/heads/%s", owner, repo, branch),
			map[string]any{"sha": commitSHA, "force": false}); err != nil {
			return err
		}
	} else {
		if _, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/git/refs", owner, repo),
			map[string]any{"ref": "refs/heads/" + branch, "sha": commitSHA}); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(dir, pushCheckpointName)); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(stderr, "mgit: warning: could not remove push checkpoint: %v\n", err)
	}
	m.Branch = branch
	m.BaseSHA = &commitSHA
	m.Files = map[string]string{}
	m.Modes = map[string]string{}
	for p, lf := range local {
		m.Files[p] = lf.sha
		m.Modes[p] = lf.mode
	}
	saveMeta(dir, m)
	if !emit(map[string]any{"pushed": true, "sha": commitSHA, "owner": owner,
		"repo": repo, "branch": branch, "message": message,
		"modified": strs(modified), "added": strs(added), "deleted": strs(deleted)}) {
		fmt.Printf("pushed %s to %s/%s@%s: %s\n", short(commitSHA), owner, repo, branch, message)
		fmt.Printf("  %d modified, %d added, %d deleted\n", len(modified), len(added), len(deleted))
	}
	return nil
}

func humanSize(size int64) string {
	return fmt.Sprintf("%.1f MiB", float64(size)/(1024*1024))
}
