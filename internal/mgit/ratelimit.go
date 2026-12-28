package mgit

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// GitHub secondary rate limits (docs: "Best practices for using the
// REST API" and "Rate limits for the REST API"):
//   - make requests serially instead of concurrently;
//   - wait at least one second between mutative requests
//     (POST/PATCH/PUT/DELETE) when making many of them;
//   - content-generating requests are capped around 80/minute and
//     500/hour, mutative requests cost 5 points against a
//     900 points/minute secondary budget;
//   - on a rate-limit error, honor retry-after if present, else
//     wait until x-ratelimit-reset when x-ratelimit-remaining is 0,
//     else wait at least one minute and back off exponentially.
//
// A push that creates one blob per file trips this easily (341
// files = 341 content-generating POSTs). push.go therefore inlines
// text files into tree creation (one request per chunk) and this
// file serializes + spaces every mutative request and retries
// rate-limit responses the documented way.
var (
	// mutativeMu serializes mutative requests process-wide.
	mutativeMu      sync.Mutex
	lastMutativeEnd time.Time

	// mutativeDelay is the minimum pause between mutative
	// requests. MGIT_MUTATIVE_DELAY_MS overrides (0 disables;
	// not recommended against api.github.com).
	mutativeDelay = envDurationMs("MGIT_MUTATIVE_DELAY_MS", 1000)

	// rateLimitRetries bounds automatic retries after a
	// rate-limit response. MGIT_RATE_LIMIT_RETRIES overrides.
	rateLimitRetries = envInt("MGIT_RATE_LIMIT_RETRIES", 3)

	// Indirected for tests.
	sleepFn = time.Sleep
	nowFn   = time.Now
)

func envDurationMs(key string, fallbackMs int) time.Duration {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return time.Duration(n) * time.Millisecond
		}
	}
	return time.Duration(fallbackMs) * time.Millisecond
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return fallback
}

func isMutative(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete:
		return true
	}
	return false
}

// paceMutative waits until mutativeDelay has elapsed since the
// previous mutative request finished. Caller holds mutativeMu.
func paceMutative() {
	if mutativeDelay <= 0 || lastMutativeEnd.IsZero() {
		return
	}
	if wait := mutativeDelay - nowFn().Sub(lastMutativeEnd); wait > 0 {
		sleepFn(wait)
	}
}

// rateLimitWait decides whether a failed response is a rate limit
// worth retrying, and how long to wait first, following GitHub's
// documented order: retry-after, then x-ratelimit-reset when
// remaining is 0, then at least a minute with exponential backoff
// for secondary limits. Ordinary 403s are not retried.
func rateLimitWait(status int, header http.Header, message string, attempt int) (time.Duration, bool) {
	if status != http.StatusForbidden && status != http.StatusTooManyRequests {
		return 0, false
	}
	if v := header.Get("Retry-After"); v != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && secs >= 0 {
			return time.Duration(secs) * time.Second, true
		}
	}
	if header.Get("X-Ratelimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(header.Get("X-Ratelimit-Reset"), 10, 64); err == nil {
			wait := time.Unix(reset, 0).Sub(nowFn())
			if wait < 0 {
				wait = 0
			}
			return wait, true
		}
	}
	msg := strings.ToLower(message)
	if strings.Contains(msg, "rate limit") || strings.Contains(msg, "abuse") {
		// Secondary limit with no timing headers: at least one
		// minute, doubling per retry (60s, 120s, 240s, ...).
		wait := time.Minute << attempt
		if wait > 8*time.Minute {
			wait = 8 * time.Minute
		}
		return wait, true
	}
	return 0, false
}

// noteRateLimitRetry reports a pending retry on stderr so stdout
// (possibly --json) stays machine-parseable.
func noteRateLimitRetry(status int, wait time.Duration, attempt int) {
	fmt.Fprintf(stderr,
		"mgit: GitHub rate limit (HTTP %d), waiting %s before retry %d/%d\n",
		status, wait.Round(time.Second), attempt+1, rateLimitRetries)
}
