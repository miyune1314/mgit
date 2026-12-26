package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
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
	for path, e := range tree {
		files[path] = e.sha
	}
	downloadFiles(owner, repo, dir, tree, sortedKeys(tree))
	saveMeta(dir, &meta{Owner: owner, Repo: repo, Branch: branch, BaseSHA: &head, Files: files})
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
	var baseSHA *string
	if head != "" {
		for path, e := range fetchTree(owner, repo, head) {
			files[path] = e.sha
		}
		baseSHA = &head
	}
	saveMeta(dir, &meta{Owner: owner, Repo: repo, Branch: branch, BaseSHA: baseSHA, Files: files})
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

func cmdPull(dir string, force bool) {
	if dir == "" {
		dir = "."
	}
	m := loadMeta(dir)
	modified, added, deleted, local := diffLocal(dir, m)
	if len(modified)+len(added)+len(deleted) > 0 && !force {
		fatal("local changes present - push first or pull --force to overwrite")
	}
	// Incremental: compare-API fast path when it can describe the
	// change exactly, full tree otherwise. Either way only changed
	// blobs download. --force always takes the tree so local edits
	// and deletions are restored even where the remote did not move.
	var plan *pullPlan
	var head string
	if !force {
		plan, head = fetchComparePlan(m, local)
	}
	if plan != nil && m.BaseSHA != nil && head == *m.BaseSHA {
		emitPullUpToDate(m, head)
		return
	}
	if plan == nil {
		head = branchHead(m.Owner, m.Repo, m.Branch)
		if head == "" {
			fatal("remote branch %q is empty", m.Branch)
		}
		if m.BaseSHA != nil && head == *m.BaseSHA && !force {
			emitPullUpToDate(m, head)
			return
		}
		var localArg map[string]localFile
		if force {
			localArg = local
		}
		plan = planFromTree(m.Files, fetchTree(m.Owner, m.Repo, head), localArg)
	}
	applyPullPlan(m.Owner, m.Repo, dir, plan)
	m.BaseSHA = &head
	m.Files = plan.files
	saveMeta(dir, m)
	renames := []map[string]any{}
	for _, r := range plan.renames {
		renames = append(renames, map[string]any{"from": r.from, "to": r.to})
	}
	if !emit(map[string]any{"pulled": true, "up_to_date": false,
		"owner": m.Owner, "repo": m.Repo, "branch": m.Branch, "sha": head,
		"updated": sortedKeys(plan.download), "removed": strs(plan.remove),
		"renamed": renames, "unchanged": plan.unchanged}) {
		fmt.Printf("pulled %s/%s@%s -> %s  [%d updated, %d removed, %d renamed, %d unchanged]\n",
			m.Owner, m.Repo, m.Branch, short(head),
			len(plan.download), len(plan.remove), len(plan.renames), plan.unchanged)
	}
}

func cmdLog(repoSpec, branch string, n int) {
	owner, repo := splitRepo(repoSpec)
	path := fmt.Sprintf("/repos/%s/%s/commits?per_page=%d", owner, repo, n)
	if branch != "" {
		path += "&sha=" + branch
	}
	_, body, err := call("GET", path, nil, "", false)
	if err != nil {
		fatal("%v", err)
	}
	commits := []map[string]any{}
	for _, c := range toList(body) {
		commit, _ := c["commit"].(map[string]any)
		author, _ := commit["author"].(map[string]any)
		msg := strings.SplitN(str(commit, "message"), "\n", 2)[0]
		date := str(author, "date")
		if len(date) > 10 {
			date = date[:10]
		}
		if jsonOut {
			commits = append(commits, map[string]any{"sha": str(c, "sha"),
				"date": date, "author": str(author, "name"), "message": msg})
		} else {
			fmt.Printf("%s  %s  %s  %s\n", short(str(c, "sha")), date, str(author, "name"), msg)
		}
	}
	emit(map[string]any{"owner": owner, "repo": repo, "branch": branch,
		"commits": commits})
}

func cmdCreate(repoSpec string, public bool, description string) {
	owner, repo := splitRepo(repoSpec)
	me, err := callMap("GET", "/user", nil)
	if err != nil {
		fatal("%v", err)
	}
	endpoint := fmt.Sprintf("/orgs/%s/repos", owner)
	if owner == str(me, "login") {
		endpoint = "/user/repos"
	}
	payload := map[string]any{"name": repo, "private": !public, "auto_init": false}
	if description != "" {
		payload["description"] = description
	}
	body, err := callMap("POST", endpoint, payload)
	if err != nil {
		fatal("%v", err)
	}
	visibility := "public"
	priv, _ := body["private"].(bool)
	if priv {
		visibility = "private"
	}
	if !emit(map[string]any{"created": true, "full_name": str(body, "full_name"),
		"visibility": visibility, "private": priv, "url": str(body, "html_url")}) {
		fmt.Printf("created %s (%s): %s\n", str(body, "full_name"), visibility, str(body, "html_url"))
	}
}

func readBodyFile(path string) string {
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fatal("%v", err)
	}
	return string(data)
}

func cmdPR(repoSpec, title, head, base, bodyFile string, reviewers []string) {
	owner, repo := splitRepo(repoSpec)
	body, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/pulls", owner, repo),
		map[string]any{"title": title, "head": head, "base": base, "body": readBodyFile(bodyFile)})
	if err != nil {
		fatal("%v", err)
	}
	var got []string
	if len(reviewers) > 0 {
		var err error
		got, err = requestReviewers(owner, repo, int(num(body["number"])), reviewers)
		if err != nil {
			fatal("PR created, but requesting review failed: %v", err)
		}
	}
	if !emit(map[string]any{"number": num(body["number"]), "url": str(body, "html_url"),
		"owner": owner, "repo": repo, "title": title, "head": head, "base": base,
		"reviewers": strs(got)}) {
		fmt.Printf("PR #%v: %s\n", formatNumber(body["number"]), str(body, "html_url"))
		if len(got) > 0 {
			fmt.Printf("requested review from: %s\n", strings.Join(got, ", "))
		}
	}
}

func cmdIssue(repoSpec, title, bodyFile string) {
	owner, repo := splitRepo(repoSpec)
	body, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/issues", owner, repo),
		map[string]any{"title": title, "body": readBodyFile(bodyFile)})
	if err != nil {
		fatal("%v", err)
	}
	if !emit(map[string]any{"number": num(body["number"]), "url": str(body, "html_url"),
		"owner": owner, "repo": repo, "title": title}) {
		fmt.Printf("issue #%v: %s\n", formatNumber(body["number"]), str(body, "html_url"))
	}
}

func formatNumber(v any) string {
	if f, ok := v.(float64); ok {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprintf("%v", v)
}

func cmdAPI(method, path, jsonFile string) {
	var payload any
	if jsonFile != "" {
		data, err := os.ReadFile(jsonFile)
		if err != nil {
			fatal("%v", err)
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			fatal("%v", err)
		}
	}
	status, body, err := call(strings.ToUpper(method), path, payload, "", false)
	if err != nil {
		if ae, ok := err.(*apiError); ok {
			out, _ := json.Marshal(map[string]any{
				"status": ae.Status, "error": ae.Error(), "errors": ae.Body["errors"],
			})
			fmt.Fprintln(os.Stderr, string(out))
			os.Exit(1)
		}
		fatal("%v", err)
	}
	out, _ := json.Marshal(map[string]any{"status": status, "body": body})
	fmt.Println(string(out))
}

func emitPullUpToDate(m *meta, head string) {
	if !emit(map[string]any{"pulled": false, "up_to_date": true,
		"owner": m.Owner, "repo": m.Repo, "branch": m.Branch, "sha": head}) {
		fmt.Println("already up to date")
	}
}
