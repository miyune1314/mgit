package mgit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func cmdBranch(target string) {
	var owner, repo, current string
	if target != "" && strings.Contains(target, "/") {
		if _, err := os.Stat(filepath.Join(target, metaName)); err != nil {
			owner, repo = splitRepo(target)
		}
	}
	if owner == "" {
		dir := target
		if dir == "" {
			dir = "."
		}
		m := loadMeta(dir)
		owner, repo, current = m.Owner, m.Repo, m.Branch
	}
	type branchInfo struct{ name, sha string }
	var branches []branchInfo
	for page := 1; ; page++ {
		_, body, err := call("GET",
			fmt.Sprintf("/repos/%s/%s/branches?per_page=100&page=%d", owner, repo, page),
			nil, "", false)
		if err != nil {
			fatal("%v", err)
		}
		list := toList(body)
		for _, b := range list {
			commit, _ := b["commit"].(map[string]any)
			branches = append(branches, branchInfo{str(b, "name"), str(commit, "sha")})
		}
		if len(list) < 100 {
			break
		}
	}
	if jsonOut {
		list := []map[string]any{}
		for _, b := range branches {
			list = append(list, map[string]any{"name": b.name, "sha": b.sha,
				"current": b.name == current && current != ""})
		}
		emit(map[string]any{"owner": owner, "repo": repo, "current": current,
			"branches": list})
		return
	}
	if len(branches) == 0 {
		fmt.Printf("%s/%s has no branches yet\n", owner, repo)
		return
	}
	for _, b := range branches {
		mark := " "
		if b.name == current {
			mark = "*"
		}
		fmt.Printf("%s %s  %s\n", mark, b.name, short(b.sha))
	}
}
