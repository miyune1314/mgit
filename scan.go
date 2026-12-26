package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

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
