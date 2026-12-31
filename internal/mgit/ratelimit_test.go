package mgit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// withTestAPI points call() at a test server with fast pacing and
// a recording fake sleep, restoring everything afterwards.
func withTestAPI(t *testing.T, handler http.HandlerFunc) (sleeps *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(handler)
	oldBase, oldDelay, oldRetries, oldTransientRetries := apiBase, mutativeDelay, rateLimitRetries, transientRetries
	oldSleep, oldLast := sleepFn, lastMutativeEnd
	apiBase = srv.URL
	mutativeDelay = 0
	rateLimitRetries = 3
	transientRetries = 3
	lastMutativeEnd = time.Time{}
	var mu sync.Mutex
	recorded := []time.Duration{}
	sleepFn = func(d time.Duration) {
		mu.Lock()
		recorded = append(recorded, d)
		mu.Unlock()
	}
	t.Setenv("MGIT_TOKEN", "test-token")
	t.Cleanup(func() {
		srv.Close()
		apiBase, mutativeDelay, rateLimitRetries, transientRetries = oldBase, oldDelay, oldRetries, oldTransientRetries
		sleepFn, lastMutativeEnd = oldSleep, oldLast
	})
	return &recorded
}

func TestRateLimitWait(t *testing.T) {
	h := func(pairs ...string) http.Header {
		hdr := http.Header{}
		for i := 0; i < len(pairs); i += 2 {
			hdr.Set(pairs[i], pairs[i+1])
		}
		return hdr
	}
	// retry-after wins.
	if wait, ok := rateLimitWait(403, h("Retry-After", "17"), "secondary rate limit", 0); !ok || wait != 17*time.Second {
		t.Errorf("retry-after: got %v %v", wait, ok)
	}
	// remaining 0 -> wait until reset.
	reset := nowFn().Add(90 * time.Second).Unix()
	wait, ok := rateLimitWait(403, h("X-Ratelimit-Remaining", "0",
		"X-Ratelimit-Reset", fmt.Sprint(reset)), "API rate limit exceeded", 0)
	if !ok || wait < 80*time.Second || wait > 90*time.Second {
		t.Errorf("reset: got %v %v", wait, ok)
	}
	// Secondary limit, no headers: >=1min, exponential.
	for attempt, want := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute} {
		wait, ok := rateLimitWait(403, h(), "You have exceeded a secondary rate limit", attempt)
		if !ok || wait != want {
			t.Errorf("secondary attempt %d: got %v %v, want %v", attempt, wait, ok, want)
		}
	}
	// Ordinary 403 and other statuses are not retried.
	if _, ok := rateLimitWait(403, h(), "Resource not accessible by integration", 0); ok {
		t.Error("plain 403 should not retry")
	}
	if _, ok := rateLimitWait(404, h(), "Not Found", 0); ok {
		t.Error("404 should not retry")
	}
}

func TestCallRetriesSecondaryLimit(t *testing.T) {
	var calls atomic.Int32
	sleeps := withTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"message":"You have exceeded a secondary rate limit"}`)
			return
		}
		fmt.Fprint(w, `{"sha":"abc"}`)
	})
	body, err := callMap("POST", "/repos/o/r/git/trees", map[string]any{"tree": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	if body["sha"] != "abc" || calls.Load() != 3 {
		t.Errorf("got body %v after %d calls", body, calls.Load())
	}
	if len(*sleeps) != 2 || (*sleeps)[0] != 5*time.Second {
		t.Errorf("sleeps = %v, want two 5s retry-after waits", *sleeps)
	}
}

func TestCallGivesUpAfterRetries(t *testing.T) {
	var calls atomic.Int32
	withTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"message":"secondary rate limit"}`)
	})
	rateLimitRetries = 2
	_, err := callMap("POST", "/x", nil)
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("want 429 error, got %v", err)
	}
	if calls.Load() != 3 { // initial + 2 retries
		t.Errorf("calls = %d, want 3", calls.Load())
	}
}

func TestMutativeRequestsSerialAndPaced(t *testing.T) {
	var inFlight, maxInFlight atomic.Int32
	var mu sync.Mutex
	var starts []time.Time
	withTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			old := maxInFlight.Load()
			if cur <= old || maxInFlight.CompareAndSwap(old, cur) {
				break
			}
		}
		mu.Lock()
		starts = append(starts, time.Now())
		mu.Unlock()
		time.Sleep(10 * time.Millisecond)
		inFlight.Add(-1)
		fmt.Fprint(w, `{}`)
	})
	// Real sleep for pacing, small delay.
	sleepFn = time.Sleep
	mutativeDelay = 60 * time.Millisecond

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := callMap("POST", "/x", nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if maxInFlight.Load() != 1 {
		t.Errorf("max concurrent mutative = %d, want 1", maxInFlight.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < 55*time.Millisecond {
			t.Errorf("gap between mutative starts = %v, want >= ~60ms", gap)
		}
	}
}

func TestInlineEligible(t *testing.T) {
	if !inlineEligible([]byte("hello\n世界\n")) {
		t.Error("utf8 text should inline")
	}
	if inlineEligible([]byte{0x89, 'P', 'N', 'G', 0, 1}) {
		t.Error("binary should not inline")
	}
	if inlineEligible(make([]byte, inlineMaxFileBytes+1)) {
		t.Error("oversize should not inline")
	}
}

func TestChunkTreeEntries(t *testing.T) {
	mk := func(n, size int) ([]map[string]any, []int) {
		entries := make([]map[string]any, n)
		sizes := make([]int, n)
		for i := range entries {
			entries[i] = map[string]any{"path": fmt.Sprint(i)}
			sizes[i] = size
		}
		return entries, sizes
	}
	// 341 small text files: one tree request, not 341 blob POSTs.
	entries, sizes := mk(341, 1024)
	if chunks := chunkTreeEntries(entries, sizes); len(chunks) != 1 {
		t.Errorf("341 small files -> %d chunks, want 1", len(chunks))
	}
	// Byte cap splits.
	entries, sizes = mk(20, 1<<20)
	chunks := chunkTreeEntries(entries, sizes)
	total := 0
	for _, c := range chunks {
		total += len(c)
		if len(c) > 8 {
			t.Errorf("chunk of %d x 1MiB exceeds byte cap", len(c))
		}
	}
	if total != 20 || len(chunks) != 3 {
		t.Errorf("20x1MiB -> %d chunks/%d entries, want 3/20", len(chunks), total)
	}
	// Entry cap splits.
	entries, sizes = mk(1200, 0)
	if chunks := chunkTreeEntries(entries, sizes); len(chunks) != 3 {
		t.Errorf("1200 entries -> %d chunks, want 3", len(chunks))
	}
}
