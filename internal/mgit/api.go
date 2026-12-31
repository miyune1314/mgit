package mgit

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const version = "0.15.0"

const metaName = ".mgit.json"

var (
	authorName  = envOr("MGIT_AUTHOR_NAME", "Miyune")
	authorEmail = envOr("MGIT_AUTHOR_EMAIL", "miyune@zako.net.cn")
)

var (
	ignoreDirs     = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".wrangler": true}
	ignoreFiles    = map[string]bool{metaName: true, ".mgit-push.json": true, ".DS_Store": true}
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
		return errRedirectRefused
	},
}

var errRedirectRefused = errors.New("redirect refused, verify the endpoint")

// apiBase is the GitHub API root; MGIT_API_BASE overrides it
// (GitHub Enterprise, or a test server).
var apiBase = envOr("MGIT_API_BASE", "https://api.github.com")

// call performs one GitHub API request and returns (status, body).
// Body is decoded JSON (map/slice/...) unless raw is set, in which
// case it is []byte. Empty bodies (e.g. 204) return nil.
//
// Mutative requests are serialized and paced at least
// mutativeDelay apart, and rate-limit responses (403/429) are
// retried per GitHub's documented guidance — see ratelimit.go.
func call(method, path string, payload any, accept string, raw bool) (int, any, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	var payloadData []byte
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		payloadData = data
	}
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	token := os.Getenv("MGIT_TOKEN")
	if token == "" {
		token = os.Getenv("GITHUB_TOKEN")
	}
	if token == "" {
		var err error
		token, err = surrogateToken()
		if err != nil {
			return 0, nil, err
		}
	}

	mutative := isMutative(method)
	if mutative {
		mutativeMu.Lock()
		defer mutativeMu.Unlock()
	}
	rateAttempt, transientAttempt := 0, 0
	transientAllowed := allowTransientRetry(method, path)
	for {
		if mutative {
			paceMutative()
		}
		var bodyReader io.Reader
		if payloadData != nil {
			bodyReader = bytes.NewReader(payloadData)
		}
		req, err := http.NewRequest(method, apiBase+path, bodyReader)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "muse-mgit")
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := httpClient.Do(req)
		if mutative {
			lastMutativeEnd = nowFn()
		}
		if err != nil {
			if transientAllowed && !errors.Is(err, errRedirectRefused) && transientAttempt < transientRetries {
				wait := transientBackoff(transientAttempt)
				noteTransientRetry(0, err, wait, transientAttempt)
				sleepFn(wait)
				transientAttempt++
				continue
			}
			return 0, nil, err
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			if transientAllowed && transientAttempt < transientRetries {
				wait := transientBackoff(transientAttempt)
				noteTransientRetry(resp.StatusCode, err, wait, transientAttempt)
				sleepFn(wait)
				transientAttempt++
				continue
			}
			return resp.StatusCode, nil, err
		}
		if resp.StatusCode >= 400 {
			parsed := map[string]any{}
			_ = json.Unmarshal(data, &parsed)
			msg, _ := parsed["message"].(string)
			if msg == "" {
				msg = resp.Status
			}
			if wait, ok := rateLimitWait(resp.StatusCode, resp.Header, msg, rateAttempt); ok && rateAttempt < rateLimitRetries {
				noteRateLimitRetry(resp.StatusCode, wait, rateAttempt)
				sleepFn(wait)
				rateAttempt++
				continue
			}
			if transientAllowed && retryableTransientStatus(resp.StatusCode) && transientAttempt < transientRetries {
				wait := transientWait(resp.StatusCode, resp.Header, transientAttempt)
				noteTransientRetry(resp.StatusCode, nil, wait, transientAttempt)
				sleepFn(wait)
				transientAttempt++
				continue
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
