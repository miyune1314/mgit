package mgit

import (
	"fmt"
	"os"
	"path/filepath"
)

func cmdClone(repoSpec, dir, branch string) {
	owner, repo := splitRepo(repoSpec)
	if branch == "" {
		branch = defaultBranch(owner, repo)
	}
	head := branchHead(owner, repo, branch)
	if head == "" {
		fatal("%s/%s branch %q is empty - use `mgit init` + push", owner, repo, branch)
	}
	if dir == "" {
		dir = repo
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		fatal("target directory %s exists and is not empty", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fatal("%v", err)
	}
	tree := fetchTree(owner, repo, head)
	files := map[string]string{}
	modes := map[string]string{}
	for path, e := range tree {
		files[path] = e.sha
		modes[path] = e.mode
	}
	downloadFiles(owner, repo, dir, tree, sortedKeys(tree))
	saveMeta(dir, &meta{Owner: owner, Repo: repo, Branch: branch, BaseSHA: &head, Files: files, Modes: modes})
	if !emit(map[string]any{"command": "clone", "owner": owner, "repo": repo,
		"branch": branch, "sha": head, "dir": dir, "files": len(tree)}) {
		fmt.Printf("cloned %s/%s@%s (%s) -> %s  [%d files]\n", owner, repo, branch, short(head), dir, len(tree))
	}
}

func cmdInit(repoSpec, dir, branch string) {
	owner, repo := splitRepo(repoSpec)
	if branch == "" {
		branch = configDefaultBranch()
	}
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fatal("%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, metaName)); err == nil {
		fatal("%s already exists", filepath.Join(dir, metaName))
	}
	head := branchHead(owner, repo, branch)
	files := map[string]string{}
	var modes map[string]string
	var baseSHA *string
	if head != "" {
		modes = map[string]string{}
		for path, e := range fetchTree(owner, repo, head) {
			files[path] = e.sha
			modes[path] = e.mode
		}
		baseSHA = &head
	}
	saveMeta(dir, &meta{Owner: owner, Repo: repo, Branch: branch, BaseSHA: baseSHA, Files: files, Modes: modes})
	base := "empty"
	if head != "" {
		base = short(head)
	}
	var baseSHAJSON any
	if head != "" {
		baseSHAJSON = head
	}
	if !emit(map[string]any{"command": "init", "owner": owner, "repo": repo,
		"branch": branch, "dir": dir, "base_sha": baseSHAJSON}) {
		fmt.Printf("initialized %s for %s/%s@%s (base: %s)\n", dir, owner, repo, branch, base)
	}
}
