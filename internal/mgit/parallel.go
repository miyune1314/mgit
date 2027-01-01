package mgit

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Bounded concurrency for blob downloads (GETs). Mutative
// requests never go through here: call() serializes and paces
// them, and push batches text files inline into tree creation
// (see ratelimit.go / push.go).
const transferWorkers = 8

// parallel runs fn for each item with bounded concurrency and
// returns the first error encountered.
func parallel[T any](items []T, fn func(T) error) error {
	sem := make(chan struct{}, transferWorkers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for _, item := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(item T) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := fn(item); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		}(item)
	}
	wg.Wait()
	return firstErr
}

func downloadBlobErr(owner, repo, sha string) ([]byte, error) {
	_, body, err := call("GET", fmt.Sprintf("/repos/%s/%s/git/blobs/%s", owner, repo, sha),
		nil, "application/vnd.github.raw+json", true)
	if err != nil {
		return nil, err
	}
	data, _ := body.([]byte)
	return data, nil
}

// downloadFiles fetches the given paths from tree into dir in parallel.
func downloadFiles(owner, repo, dir string, tree map[string]treeEntry, paths []string) {
	err := parallel(paths, func(path string) error {
		e := tree[path]
		data, err := downloadBlobErr(owner, repo, e.sha)
		if err != nil {
			return err
		}
		return writeFileErr(dir, path, data, e.mode)
	})
	if err != nil {
		fatal("%v", err)
	}
}

func writeFileErr(dir, rel string, content []byte, mode string) error {
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	perm := os.FileMode(0o644)
	if mode == "100755" {
		perm = 0o755
	}
	if err := os.WriteFile(full, content, perm); err != nil {
		return err
	}
	// WriteFile's perm only applies on creation; chmod so an
	// existing file also loses the executable bit on a
	// 100755 -> 100644 mode change, not just gains it.
	_ = os.Chmod(full, perm)
	return nil
}
