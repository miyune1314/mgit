package mgit

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type localFile struct {
	sha  string
	mode string
	size int64
}

// scanLocal returns {relpath: {sha, mode}} for local files that
// are not ignored. Ignoring comes from the built-in lists, the
// config ignore_* extensions, and the repo's .gitignore files
// (see gitignore.go). Ignored files are only left out of the
// result; nothing on disk is touched. Tracked files (keys of
// tracked, the base tree) are exempt from every ignore rule,
// matching git: adding a pattern never drops a file the repo
// already has. Excluded directories are pruned without reading
// them, unless they contain tracked files, in which case the
// walk descends for those files only.
func scanLocal(dir string, tracked map[string]string) map[string]localFile {
	// Ancestor directories of tracked files, for prune checks.
	trackedDirs := map[string]bool{}
	for p := range tracked {
		for d := p; ; {
			i := strings.LastIndexByte(d, '/')
			if i < 0 {
				break
			}
			d = d[:i]
			if trackedDirs[d] {
				break
			}
			trackedDirs[d] = true
		}
	}
	out := map[string]localFile{}
	var walk func(absDir, relDir string, patterns []ignorePattern, excluded bool) error
	walk = func(absDir, relDir string, patterns []ignorePattern, excluded bool) error {
		if !excluded {
			own, err := loadGitignore(absDir, relDir)
			if err != nil {
				return err
			}
			if len(own) > 0 {
				// Copy: sibling subtrees must not see each
				// other's patterns via a shared backing array.
				patterns = append(append([]ignorePattern{}, patterns...), own...)
			}
		}
		entries, err := os.ReadDir(absDir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			rel := e.Name()
			if relDir != "" {
				rel = relDir + "/" + e.Name()
			}
			if e.IsDir() {
				childExcluded := excluded || ignoreDirs[e.Name()] ||
					gitignored(patterns, rel, true)
				if childExcluded && !trackedDirs[rel] {
					continue
				}
				if err := walk(filepath.Join(absDir, e.Name()), rel, patterns, childExcluded); err != nil {
					return err
				}
				continue
			}
			if _, ok := tracked[rel]; !ok {
				if excluded || ignoreFiles[e.Name()] ||
					gitignored(patterns, rel, false) {
					continue
				}
				skip := false
				for _, suf := range ignoreSuffixes {
					if strings.HasSuffix(e.Name(), suf) {
						skip = true
						break
					}
				}
				if skip {
					continue
				}
			}
			content, err := os.ReadFile(filepath.Join(absDir, e.Name()))
			if err != nil {
				return err
			}
			mode := "100644"
			size := int64(len(content))
			if info, err := e.Info(); err == nil {
				if info.Mode()&0o111 != 0 {
					mode = "100755"
				}
				size = info.Size()
			}
			out[rel] = localFile{sha: blobSHA(content), mode: mode, size: size}
		}
		return nil
	}
	if err := walk(dir, "", nil, false); err != nil {
		fatal("scan %s: %v", dir, err)
	}
	return out
}

func diffLocal(dir string, m *meta) (modified, added, deleted []string, local map[string]localFile) {
	local = scanLocal(dir, m.Files)
	for p, baseSHA := range m.Files {
		if lf, ok := local[p]; ok {
			if lf.sha != baseSHA ||
				(m.Modes != nil && lf.mode != m.baseMode(p)) {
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
