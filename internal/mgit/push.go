package mgit

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
)

func authorPayload() map[string]any {
	return map[string]any{"name": authorName, "email": authorEmail}
}

func cmdPush(dir, message, branchFlag string) {
	if dir == "" {
		dir = "."
	}
	m := loadMeta(dir)
	owner, repo := m.Owner, m.Repo
	branch := branchFlag
	if branch == "" {
		branch = m.Branch
	}
	modified, added, deleted, local := diffLocal(dir, m)
	if len(modified)+len(added)+len(deleted) == 0 {
		if !emit(map[string]any{"pushed": false, "reason": "no changes",
			"owner": owner, "repo": repo, "branch": branch}) {
			fmt.Println("nothing to push (no changes)")
		}
		return
	}
	head := branchHead(owner, repo, branch)
	base := ""
	if m.BaseSHA != nil {
		base = *m.BaseSHA
	}
	if head != "" && head != base {
		fatal("remote moved: %s is at %s, your base is %s - clone/pull that branch first",
			branch, short(head), m.baseShort())
	}
	var treeEntries []map[string]any
	refExists := head != ""
	if head == "" && base != "" {
		// New branch in a non-empty repo: parent on our base and
		// create the ref below instead of bootstrapping.
		head = base
	}
	if head == "" {
		// Git Data API refuses blob/tree creation on an empty repo
		// (409). Bootstrap with a placeholder via the Contents API,
		// deleted again in the real commit below.
		body, err := callMap("PUT", fmt.Sprintf("/repos/%s/%s/contents/.mgit-placeholder", owner, repo),
			map[string]any{
				"message":   "mgit: bootstrap empty repo",
				"content":   base64.StdEncoding.EncodeToString([]byte("init\n")),
				"branch":    branch,
				"author":    authorPayload(),
				"committer": authorPayload(),
			})
		if err != nil {
			fatal("%v", err)
		}
		commit, _ := body["commit"].(map[string]any)
		head = str(commit, "sha")
		refExists = true
		if _, ok := local[".mgit-placeholder"]; !ok {
			treeEntries = append(treeEntries, map[string]any{
				"path": ".mgit-placeholder", "mode": "100644", "type": "blob", "sha": nil,
			})
		}
	}
	upload := append(append([]string{}, modified...), added...)
	uploaded := make([]map[string]any, len(upload))
	type uploadItem struct {
		idx  int
		path string
	}
	items := make([]uploadItem, len(upload))
	for i, p := range upload {
		items[i] = uploadItem{i, p}
	}
	if err := parallel(items, func(it uploadItem) error {
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(it.path)))
		if err != nil {
			return err
		}
		body, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/git/blobs", owner, repo),
			map[string]any{
				"content":  base64.StdEncoding.EncodeToString(content),
				"encoding": "base64",
			})
		if err != nil {
			return err
		}
		uploaded[it.idx] = map[string]any{
			"path": it.path, "mode": local[it.path].mode, "type": "blob", "sha": str(body, "sha"),
		}
		return nil
	}); err != nil {
		fatal("%v", err)
	}
	treeEntries = append(treeEntries, uploaded...)
	for _, path := range deleted {
		treeEntries = append(treeEntries, map[string]any{
			"path": path, "mode": "100644", "type": "blob", "sha": nil,
		})
	}
	treePayload := map[string]any{"tree": treeEntries}
	if head != "" {
		commit, err := callMap("GET", fmt.Sprintf("/repos/%s/%s/git/commits/%s", owner, repo, head), nil)
		if err != nil {
			fatal("%v", err)
		}
		tree, _ := commit["tree"].(map[string]any)
		treePayload["base_tree"] = str(tree, "sha")
	}
	tree, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/git/trees", owner, repo), treePayload)
	if err != nil {
		fatal("%v", err)
	}
	parents := []string{}
	if head != "" {
		parents = []string{head}
	}
	commit, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/git/commits", owner, repo),
		map[string]any{
			"message":   message,
			"tree":      str(tree, "sha"),
			"parents":   parents,
			"author":    authorPayload(),
			"committer": authorPayload(),
		})
	if err != nil {
		fatal("%v", err)
	}
	commitSHA := str(commit, "sha")
	if refExists {
		if _, err := callMap("PATCH", fmt.Sprintf("/repos/%s/%s/git/refs/heads/%s", owner, repo, branch),
			map[string]any{"sha": commitSHA, "force": false}); err != nil {
			fatal("%v", err)
		}
	} else {
		if _, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/git/refs", owner, repo),
			map[string]any{"ref": "refs/heads/" + branch, "sha": commitSHA}); err != nil {
			fatal("%v", err)
		}
	}
	m.Branch = branch
	m.BaseSHA = &commitSHA
	m.Files = map[string]string{}
	for p, lf := range local {
		m.Files[p] = lf.sha
	}
	saveMeta(dir, m)
	if !emit(map[string]any{"pushed": true, "sha": commitSHA, "owner": owner,
		"repo": repo, "branch": branch, "message": message,
		"modified": strs(modified), "added": strs(added), "deleted": strs(deleted)}) {
		fmt.Printf("pushed %s to %s/%s@%s: %s\n", short(commitSHA), owner, repo, branch, message)
		fmt.Printf("  %d modified, %d added, %d deleted\n", len(modified), len(added), len(deleted))
	}
}
