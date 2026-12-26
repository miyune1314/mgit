package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"
)

func cmdStatus(dir string) {
	if dir == "" {
		dir = "."
	}
	m := loadMeta(dir)
	modified, added, deleted, _ := diffLocal(dir, m)
	if emit(map[string]any{"owner": m.Owner, "repo": m.Repo, "branch": m.Branch,
		"base_sha": baseSHAValue(m),
		"clean":    len(modified)+len(added)+len(deleted) == 0,
		"modified": strs(modified), "added": strs(added), "deleted": strs(deleted)}) {
		return
	}
	fmt.Printf("%s/%s@%s base %s\n", m.Owner, m.Repo, m.Branch, m.baseShort())
	if len(modified)+len(added)+len(deleted) == 0 {
		fmt.Println("clean")
		return
	}
	for _, p := range modified {
		fmt.Printf("  modified: %s\n", p)
	}
	for _, p := range added {
		fmt.Printf("  added:    %s\n", p)
	}
	for _, p := range deleted {
		fmt.Printf("  deleted:  %s\n", p)
	}
}

func isBinary(content []byte) bool {
	if len(content) > 8192 {
		content = content[:8192]
	}
	return bytes.IndexByte(content, 0) >= 0
}

func cmdDiff(dir string) {
	if dir == "" {
		dir = "."
	}
	m := loadMeta(dir)
	modified, added, deleted, _ := diffLocal(dir, m)
	if len(modified)+len(added)+len(deleted) == 0 {
		if !emit(map[string]any{"modified": []any{}, "added": []string{},
			"deleted": []string{}, "clean": true}) {
			fmt.Println("no changes")
		}
		return
	}
	var jsonModified []map[string]any
	for _, path := range modified {
		localContent, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil {
			fatal("%v", err)
		}
		baseContent := downloadBlob(m.Owner, m.Repo, m.Files[path])
		if isBinary(localContent) || isBinary(baseContent) ||
			!utf8Valid(baseContent) || !utf8Valid(localContent) {
			if jsonOut {
				jsonModified = append(jsonModified, map[string]any{"path": path, "binary": true})
			} else {
				fmt.Printf("Binary file a/%s and b/%s differ\n", path, path)
			}
			continue
		}
		d := unifiedDiff(
			splitLinesKeepEnds(string(baseContent)),
			splitLinesKeepEnds(string(localContent)),
			"a/"+path, "b/"+path)
		if jsonOut {
			jsonModified = append(jsonModified, map[string]any{"path": path, "binary": false, "diff": d})
		} else {
			fmt.Print(d)
		}
	}
	if emit(map[string]any{"modified": jsonModified, "added": strs(added),
		"deleted": strs(deleted), "clean": false}) {
		return
	}
	for _, path := range added {
		fmt.Printf("added:   %s\n", path)
	}
	for _, path := range deleted {
		fmt.Printf("deleted: %s\n", path)
	}
	fmt.Printf("%d modified, %d added, %d deleted\n", len(modified), len(added), len(deleted))
}

func utf8Valid(b []byte) bool { return utf8.Valid(b) }
