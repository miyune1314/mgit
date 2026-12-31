package mgit

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeTreeRequest struct {
	baseTree string
	entries  []map[string]any
	status   int
}

type fakePushAPI struct {
	mu sync.Mutex

	baseHead       string
	baseTree       string
	treeCalls      int
	blobCalls      int
	commitCalls    int
	refPatches     int
	bootstrapCalls int

	treeFailures      map[int]int // request ordinal -> HTTP status
	dropBlobRemaining int
	treeRequests      []fakeTreeRequest
	mutativeRequests  []string
}

func newFakePushAPI() *fakePushAPI {
	return &fakePushAPI{
		baseHead:     strings.Repeat("a", 40),
		baseTree:     strings.Repeat("b", 40),
		treeFailures: map[int]int{},
	}
}

func (f *fakePushAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/repos/o/r")
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}

	if isMutative(r.Method) {
		f.mu.Lock()
		f.mutativeRequests = append(f.mutativeRequests, r.Method+" "+path)
		f.mu.Unlock()
	}
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/git/ref/heads/"):
		if f.baseHead == "" {
			writeFakeJSON(w, http.StatusNotFound, map[string]any{"message": "Not Found"})
			return
		}
		writeFakeJSON(w, http.StatusOK, map[string]any{"object": map[string]any{"sha": f.baseHead}})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/git/commits/"):
		writeFakeJSON(w, http.StatusOK, map[string]any{"tree": map[string]any{"sha": f.baseTree}})
	case r.Method == http.MethodPost && path == "/git/blobs":
		f.mu.Lock()
		f.blobCalls++
		drop := f.dropBlobRemaining > 0
		if drop {
			f.dropBlobRemaining--
		}
		f.mu.Unlock()
		if drop {
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
					return
				}
			}
			panic("test server cannot drop the blob connection")
		}
		encoded, _ := body["content"].(string)
		content, _ := base64.StdEncoding.DecodeString(encoded)
		writeFakeJSON(w, http.StatusCreated, map[string]any{"sha": blobSHA(content)})
	case r.Method == http.MethodPost && path == "/git/trees":
		baseTree, _ := body["base_tree"].(string)
		entries := toList(body["tree"])
		f.mu.Lock()
		f.treeCalls++
		ordinal := f.treeCalls
		status := f.treeFailures[ordinal]
		f.treeRequests = append(f.treeRequests, fakeTreeRequest{baseTree: baseTree, entries: entries, status: status})
		f.mu.Unlock()
		if status != 0 {
			if status == http.StatusTooManyRequests {
				w.Header().Set("Retry-After", "1")
			}
			writeFakeJSON(w, status, map[string]any{"message": "injected tree failure"})
			return
		}
		writeFakeJSON(w, http.StatusCreated, map[string]any{"sha": fmt.Sprintf("%040x", 100+ordinal)})
	case r.Method == http.MethodPost && path == "/git/commits":
		f.mu.Lock()
		f.commitCalls++
		ordinal := f.commitCalls
		f.mu.Unlock()
		writeFakeJSON(w, http.StatusCreated, map[string]any{"sha": fmt.Sprintf("%040x", 1000+ordinal)})
	case r.Method == http.MethodPatch && strings.HasPrefix(path, "/git/refs/heads/"):
		f.mu.Lock()
		f.refPatches++
		f.mu.Unlock()
		writeFakeJSON(w, http.StatusOK, map[string]any{})
	case r.Method == http.MethodPost && path == "/git/refs":
		writeFakeJSON(w, http.StatusCreated, map[string]any{})
	case r.Method == http.MethodPut && strings.HasPrefix(path, "/contents/"):
		f.mu.Lock()
		f.bootstrapCalls++
		f.baseHead = strings.Repeat("c", 40)
		f.mu.Unlock()
		writeFakeJSON(w, http.StatusCreated, map[string]any{"commit": map[string]any{"sha": strings.Repeat("c", 40)}})
	default:
		writeFakeJSON(w, http.StatusNotFound, map[string]any{"message": "not found"})
	}
}

func writeFakeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func capturePushOutput(t *testing.T) (*bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	oldOut, oldErr, oldJSON := stdout, stderr, jsonOut
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	stdout, stderr, jsonOut = out, errOut, false
	t.Cleanup(func() { stdout, stderr, jsonOut = oldOut, oldErr, oldJSON })
	return out, errOut
}

func makePushCheckout(t *testing.T, files map[string][]byte, tracked map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for path, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	base := strings.Repeat("a", 40)
	return finishPushCheckout(t, dir, tracked, &base)
}

func makeEmptyPushCheckout(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for path, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return finishPushCheckout(t, dir, nil, nil)
}

func finishPushCheckout(t *testing.T, dir string, tracked map[string]string, base *string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, metaName), mustMetaBytes(t, &meta{
		Owner: "o", Repo: "r", Branch: "main", BaseSHA: base, Files: tracked,
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func mustMetaBytes(t *testing.T, m *meta) []byte {
	t.Helper()
	b, err := marshalMeta(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func installPushAPI(t *testing.T, f *fakePushAPI) *[]time.Duration {
	t.Helper()
	t.Setenv("MGIT_SIGNING_KEY", "off")
	return withTestAPI(t, f.ServeHTTP)
}

func TestPushLargeTextFilesChunkAndUpdateMeta(t *testing.T) {
	f := newFakePushAPI()
	sleeps := installPushAPI(t, f)
	_, errOut := capturePushOutput(t)
	files := make(map[string][]byte, 1200)
	for i := 0; i < 1200; i++ {
		files[fmt.Sprintf("file-%04d.txt", i)] = []byte(fmt.Sprintf("contents %d\n", i))
	}
	dir := makePushCheckout(t, files, nil)
	if err := pushErr(dir, "large push", ""); err != nil {
		t.Fatal(err)
	}
	if f.treeCalls != 3 || f.blobCalls != 0 || f.commitCalls != 1 || f.refPatches != 1 {
		t.Fatalf("requests: trees=%d blobs=%d commits=%d refs=%d", f.treeCalls, f.blobCalls, f.commitCalls, f.refPatches)
	}
	if len(f.treeRequests) != 3 {
		t.Fatalf("recorded %d tree requests, want 3", len(f.treeRequests))
	}
	if f.treeRequests[0].baseTree != f.baseTree {
		t.Errorf("first base_tree = %q, want %q", f.treeRequests[0].baseTree, f.baseTree)
	}
	for i := 1; i < 3; i++ {
		want := fmt.Sprintf("%040x", 100+i)
		if f.treeRequests[i].baseTree != want {
			t.Errorf("tree request %d base_tree = %q, want previous tree %q", i+1, f.treeRequests[i].baseTree, want)
		}
	}
	for _, req := range f.treeRequests {
		for _, entry := range req.entries {
			if str(entry, "path") == pushCheckpointName {
				t.Fatal("checkpoint file appeared in a tree request")
			}
		}
	}
	m, err := parseMeta(mustRead(t, filepath.Join(dir, metaName)))
	if err != nil {
		t.Fatal(err)
	}
	if m.BaseSHA == nil || *m.BaseSHA != fmt.Sprintf("%040x", 1001) {
		t.Errorf("meta base_sha = %v, want commit SHA", m.BaseSHA)
	}
	if _, err := os.Stat(filepath.Join(dir, pushCheckpointName)); !os.IsNotExist(err) {
		t.Errorf("checkpoint remains after successful push: %v", err)
	}
	if !strings.Contains(errOut.String(), "1200 files") || !strings.Contains(errOut.String(), "tree chunk 3/3") {
		t.Errorf("large-push progress missing: %q", errOut.String())
	}
	if len(*sleeps) != 0 {
		t.Errorf("unexpected sleeps with pacing disabled: %v", *sleeps)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPushMixedDeduplicatesAndDeletes(t *testing.T) {
	f := newFakePushAPI()
	installPushAPI(t, f)
	_, errOut := capturePushOutput(t)
	deletedSHA := strings.Repeat("d", 40)
	files := map[string][]byte{
		"one.bin":   {0, 1, 2, 0xff},
		"two.bin":   {0, 1, 2, 0xff},
		"empty.txt": {},
	}
	dir := makePushCheckout(t, files, map[string]string{"gone.txt": deletedSHA})
	if err := pushErr(dir, "mixed", ""); err != nil {
		t.Fatal(err)
	}
	if f.blobCalls != 1 || f.treeCalls != 1 || f.commitCalls != 1 || f.refPatches != 1 {
		t.Fatalf("requests: trees=%d blobs=%d commits=%d refs=%d", f.treeCalls, f.blobCalls, f.commitCalls, f.refPatches)
	}
	if errOut.Len() != 0 {
		t.Errorf("small push printed progress: %q", errOut.String())
	}
	entries := f.treeRequests[0].entries
	var oneSHA, twoSHA string
	gotEmpty, gotDelete := false, false
	for _, entry := range entries {
		switch str(entry, "path") {
		case "one.bin":
			oneSHA = str(entry, "sha")
		case "two.bin":
			twoSHA = str(entry, "sha")
		case "empty.txt":
			gotEmpty = entry["content"] == ""
		case "gone.txt":
			gotDelete = entry["sha"] == nil
		}
	}
	if oneSHA == "" || oneSHA != twoSHA {
		t.Errorf("binary entries have SHAs %q and %q", oneSHA, twoSHA)
	}
	if !gotEmpty || !gotDelete {
		t.Errorf("empty inline or deletion entry missing: empty=%v deletion=%v", gotEmpty, gotDelete)
	}
}

func TestPushRetriesTransientAndDroppedConnection(t *testing.T) {
	f := newFakePushAPI()
	f.treeFailures[1] = http.StatusBadGateway
	f.treeFailures[2] = http.StatusBadGateway
	f.dropBlobRemaining = 1
	sleeps := installPushAPI(t, f)
	_, errOut := capturePushOutput(t)
	dir := makePushCheckout(t, map[string][]byte{
		"binary.bin": {0, 1, 2},
		"text.txt":   []byte("small text\n"),
	}, nil)
	if err := pushErr(dir, "transient", ""); err != nil {
		t.Fatal(err)
	}
	if f.blobCalls != 2 || f.treeCalls != 3 {
		t.Errorf("requests after retries: blobs=%d trees=%d", f.blobCalls, f.treeCalls)
	}
	want := []time.Duration{time.Second, time.Second, 2 * time.Second}
	if fmt.Sprint(*sleeps) != fmt.Sprint(want) {
		t.Errorf("transient waits = %v, want %v", *sleeps, want)
	}
	if !strings.Contains(errOut.String(), "transient API failure") {
		t.Errorf("missing retry progress on stderr: %q", errOut.String())
	}
}

func TestCallDoesNotRetryNonAllowlistedPost(t *testing.T) {
	var calls int
	sleeps := withTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"message":"server error"}`)
	})
	_, err := callMap(http.MethodPost, "/repos/o/r/issues", map[string]any{"title": "x"})
	if err == nil || calls != 1 {
		t.Errorf("issue POST error=%v requests=%d, want one request and error", err, calls)
	}
	_, _ = callMap(http.MethodPost, "/repos/o/r/git/refs", map[string]any{"ref": "refs/heads/x"})
	_, _ = callMap(http.MethodPut, "/repos/o/r/contents/.mgit-placeholder", map[string]any{"content": "eA=="})
	if calls != 3 {
		t.Errorf("issue/ref/bootstrap total requests = %d, want one attempt each", calls)
	}
	if len(*sleeps) != 0 {
		t.Errorf("non-allowlisted POST slept: %v", *sleeps)
	}
	if allowTransientRetry(http.MethodPost, "/repos/o/r/git/refs") ||
		allowTransientRetry(http.MethodPut, "/repos/o/r/contents/.mgit-placeholder") {
		t.Error("ambiguous create operations must not be retried")
	}
}

func TestCallTransientAndRateLimitBudgetsAreIndependent(t *testing.T) {
	var calls int
	sleeps := withTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch calls {
		case 1:
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"message":"busy"}`)
		case 2:
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"message":"rate limited"}`)
		case 3:
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, `{"message":"gateway"}`)
		default:
			fmt.Fprint(w, `{"sha":"ok"}`)
		}
	})
	body, err := callMap(http.MethodPost, "/repos/o/r/git/trees", map[string]any{"tree": []any{}})
	if err != nil || body["sha"] != "ok" || calls != 4 {
		t.Fatalf("call result body=%v err=%v calls=%d", body, err, calls)
	}
	want := []time.Duration{7 * time.Second, 3 * time.Second, 2 * time.Second}
	if fmt.Sprint(*sleeps) != fmt.Sprint(want) {
		t.Errorf("retry waits = %v, want %v", *sleeps, want)
	}
}

func TestCallRetriesBodyReadFailureAndRefusesRedirectRetry(t *testing.T) {
	var calls int
	sleeps := withTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Fatal("httptest response does not support hijacking")
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Fatal(err)
			}
			_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 20\r\n\r\n{"))
			_ = conn.Close()
			return
		}
		fmt.Fprint(w, `{"sha":"ok"}`)
	})
	body, err := callMap(http.MethodGet, "/repos/o/r/git/trees/x", nil)
	if err != nil || body["sha"] != "ok" || calls != 2 {
		t.Fatalf("body-read retry body=%v err=%v calls=%d", body, err, calls)
	}
	if len(*sleeps) != 1 || (*sleeps)[0] != time.Second {
		t.Errorf("body-read retry waits = %v, want [1s]", *sleeps)
	}

	redirectCalls := 0
	redirectSleeps := withTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		redirectCalls++
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	_, err = callMap(http.MethodGet, "/repos/o/r/git/trees/x", nil)
	if err == nil || redirectCalls != 1 || len(*redirectSleeps) != 0 {
		t.Errorf("redirect result err=%v calls=%d sleeps=%v", err, redirectCalls, *redirectSleeps)
	}
}

func TestPushRetriesRateLimitOnSecondTreeChunk(t *testing.T) {
	f := newFakePushAPI()
	f.treeFailures[2] = http.StatusTooManyRequests
	sleeps := installPushAPI(t, f)
	_, _ = capturePushOutput(t)
	files := make(map[string][]byte, 1200)
	for i := 0; i < 1200; i++ {
		files[fmt.Sprintf("file-%04d.txt", i)] = []byte("x\n")
	}
	dir := makePushCheckout(t, files, nil)
	if err := pushErr(dir, "rate limit", ""); err != nil {
		t.Fatal(err)
	}
	if f.treeCalls != 4 || f.commitCalls != 1 || f.refPatches != 1 {
		t.Errorf("requests: trees=%d commits=%d refs=%d", f.treeCalls, f.commitCalls, f.refPatches)
	}
	if len(*sleeps) != 1 || (*sleeps)[0] != time.Second {
		t.Errorf("rate-limit waits = %v, want [1s]", *sleeps)
	}
}

func TestPushResumeAfterTreeFailureAvoidsBlobAndChunkReplay(t *testing.T) {
	f := newFakePushAPI()
	f.treeFailures[2] = http.StatusUnprocessableEntity
	installPushAPI(t, f)
	_, _ = capturePushOutput(t)
	files := largeResumeFiles()
	dir := makePushCheckout(t, files, nil)
	if err := pushErr(dir, "first attempt", ""); err == nil || !strings.Contains(err.Error(), "422") {
		t.Fatalf("first push error = %v, want injected 422", err)
	}
	checkpoint, ok := loadPushCheckpoint(dir, checkpointFingerprintForTest(t, dir))
	if !ok || checkpoint.ChunksDone != 1 || len(checkpoint.UploadedBlobs) != 1 {
		t.Fatalf("checkpoint after interruption = %+v, valid=%v", checkpoint, ok)
	}
	if err := pushErr(dir, "resumed with different message", ""); err != nil {
		t.Fatal(err)
	}
	if f.blobCalls != 1 {
		t.Errorf("blob uploads=%d, want one total (no resume re-upload)", f.blobCalls)
	}
	if f.treeCalls != 4 {
		t.Errorf("tree requests=%d, want failed chunk plus 3 attempts including two resumed chunks", f.treeCalls)
	}
	for _, req := range f.treeRequests[2:] {
		for _, entry := range req.entries {
			if str(entry, "path") == pushCheckpointName {
				t.Fatal("checkpoint file appeared in resumed tree entries")
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, pushCheckpointName)); !os.IsNotExist(err) {
		t.Errorf("checkpoint remains after resumed push: %v", err)
	}
	if !strings.Contains(stderr.(*bytes.Buffer).String(), "resuming push checkpoint") {
		t.Errorf("resume note missing: %q", stderr.(*bytes.Buffer).String())
	}
}

func largeResumeFiles() map[string][]byte {
	files := make(map[string][]byte, 1201)
	for i := 0; i < 1200; i++ {
		files[fmt.Sprintf("file-%04d.txt", i)] = []byte(fmt.Sprintf("contents %d\n", i))
	}
	files["binary.bin"] = []byte{0, 1, 2, 0xff}
	return files
}

func checkpointFingerprintForTest(t *testing.T, dir string) string {
	t.Helper()
	m, err := parseMeta(mustRead(t, filepath.Join(dir, metaName)))
	if err != nil {
		t.Fatal(err)
	}
	modified, added, deleted, local := diffLocal(dir, m)
	uploads := append(modified, added...)
	base := ""
	if m.BaseSHA != nil {
		base = *m.BaseSHA
	}
	fingerprint, err := makePushFingerprint(m.Owner, m.Repo, m.Branch, base, uploads, deleted, local)
	if err != nil {
		t.Fatal(err)
	}
	return fingerprint
}

func TestPushFingerprintMismatchRestartsBlobsAndChunks(t *testing.T) {
	f := newFakePushAPI()
	f.treeFailures[2] = http.StatusUnprocessableEntity
	installPushAPI(t, f)
	_, _ = capturePushOutput(t)
	files := largeResumeFiles()
	dir := makePushCheckout(t, files, nil)
	if err := pushErr(dir, "first", ""); err == nil {
		t.Fatal("first push unexpectedly succeeded")
	}
	if err := os.WriteFile(filepath.Join(dir, "file-0000.txt"), []byte("changed after failure\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pushErr(dir, "changed fingerprint", ""); err != nil {
		t.Fatal(err)
	}
	if f.blobCalls != 2 {
		t.Errorf("blob uploads=%d, want original plus full redo", f.blobCalls)
	}
	if f.treeCalls != 5 {
		t.Errorf("tree requests=%d, want two from first attempt and three from redo", f.treeCalls)
	}
	allPaths := map[string]bool{}
	for _, req := range f.treeRequests[2:] {
		for _, entry := range req.entries {
			allPaths[str(entry, "path")] = true
		}
	}
	if len(allPaths) != 1201 {
		t.Errorf("redo contained %d unique paths, want 1201", len(allPaths))
	}
	if str(f.treeRequests[2].entries[0], "path") != "binary.bin" {
		t.Errorf("redo did not restart at first path: %q", str(f.treeRequests[2].entries[0], "path"))
	}
	if _, err := os.Stat(filepath.Join(dir, pushCheckpointName)); !os.IsNotExist(err) {
		t.Errorf("checkpoint remains after redo: %v", err)
	}
}

func TestPushOversizeFailsBeforeMutativeRequest(t *testing.T) {
	f := newFakePushAPI()
	installPushAPI(t, f)
	_, _ = capturePushOutput(t)
	oldLimit := maxBlobBytes
	maxBlobBytes = 3
	t.Cleanup(func() { maxBlobBytes = oldLimit })
	dir := makePushCheckout(t, map[string][]byte{"too-big.bin": []byte("four")}, nil)
	err := pushErr(dir, "oversize", "")
	if err == nil || !strings.Contains(err.Error(), "too-big.bin") || !strings.Contains(err.Error(), "4 bytes") {
		t.Errorf("oversize error = %v", err)
	}
	if len(f.mutativeRequests) != 0 {
		t.Errorf("oversize preflight sent mutative requests: %v", f.mutativeRequests)
	}
}

func TestPushCheckpointWriteFailureIsBestEffort(t *testing.T) {
	f := newFakePushAPI()
	installPushAPI(t, f)
	_, errOut := capturePushOutput(t)
	dir := makePushCheckout(t, map[string][]byte{"small.txt": []byte("text\n")}, nil)
	// A directory at the checkpoint path makes the atomic rename fail while
	// leaving the checkout writable for the push itself.
	if err := os.Mkdir(filepath.Join(dir, pushCheckpointName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, pushCheckpointName, pushCheckpointName), []byte("keep directory present"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(dir, pushCheckpointName)) })
	if err := pushErr(dir, "checkpoint warning", ""); err != nil {
		t.Fatalf("checkpoint write failure failed push: %v", err)
	}
	if f.commitCalls != 1 || f.refPatches != 1 {
		t.Errorf("push did not complete after checkpoint write failure: commits=%d refs=%d", f.commitCalls, f.refPatches)
	}
	if !strings.Contains(errOut.String(), "could not save push checkpoint") {
		t.Errorf("checkpoint warning missing: %q", errOut.String())
	}
}

func TestPushResumeAfterEmptyRepoBootstrap(t *testing.T) {
	f := newFakePushAPI()
	f.baseHead = ""
	f.treeFailures[1] = http.StatusUnprocessableEntity
	installPushAPI(t, f)
	_, _ = capturePushOutput(t)
	dir := makeEmptyPushCheckout(t, map[string][]byte{
		"a.txt": []byte("a\n"),
		"b.bin": {0, 1, 2, 0xff},
	})
	if err := pushErr(dir, "first", ""); err == nil {
		t.Fatal("first push unexpectedly succeeded")
	}
	if f.bootstrapCalls != 1 {
		t.Fatalf("bootstrap calls=%d, want 1", f.bootstrapCalls)
	}
	// The branch head is now mgit's own bootstrap commit; the
	// resumed push must recognize it instead of reporting the
	// remote as moved, and must not bootstrap again.
	if err := pushErr(dir, "resumed", ""); err != nil {
		t.Fatal(err)
	}
	if f.bootstrapCalls != 1 {
		t.Errorf("bootstrap calls=%d, want still 1 after resume", f.bootstrapCalls)
	}
	if f.blobCalls != 1 {
		t.Errorf("blob uploads=%d, want 1 total (checkpoint reuse)", f.blobCalls)
	}
	if f.refPatches != 1 || f.commitCalls != 1 {
		t.Errorf("commits=%d ref patches=%d, want 1/1", f.commitCalls, f.refPatches)
	}
	// Placeholder deletion rides in the resumed tree request.
	foundPlaceholder := false
	for _, entry := range f.treeRequests[len(f.treeRequests)-1].entries {
		if str(entry, "path") == ".mgit-placeholder" {
			foundPlaceholder = true
		}
	}
	if !foundPlaceholder {
		t.Error("placeholder deletion entry missing from resumed tree")
	}
	if _, err := os.Stat(filepath.Join(dir, pushCheckpointName)); !os.IsNotExist(err) {
		t.Errorf("checkpoint remains after resumed push: %v", err)
	}
}
