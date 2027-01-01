package mgit

import (
	"fmt"
	"net/url"
	"strings"
)

// More GitHub operations beyond clone/push/pull: whoami, repo view,
// pr/issue view+comment+close, release list, actions runs, tags.
// All follow the house rules: --json emits one object, text mode
// prints short human lines.

func cmdWhoami() {
	user, err := callMap("GET", "/user", nil)
	if err != nil {
		fatal("%v", err)
	}
	if !emit(map[string]any{"login": str(user, "login"), "name": str(user, "name"),
		"type": str(user, "type"), "url": str(user, "html_url")}) {
		name := str(user, "name")
		if name != "" {
			fmt.Printf("%s (%s) %s\n", str(user, "login"), name, str(user, "html_url"))
		} else {
			fmt.Printf("%s %s\n", str(user, "login"), str(user, "html_url"))
		}
	}
}

func cmdRepoView(repoSpec string) {
	owner, repo := splitRepo(repoSpec)
	body, err := callMap("GET", fmt.Sprintf("/repos/%s/%s", owner, repo), nil)
	if err != nil {
		fatal("%v", err)
	}
	priv, _ := body["private"].(bool)
	archived, _ := body["archived"].(bool)
	fork, _ := body["fork"].(bool)
	if emit(map[string]any{
		"full_name": str(body, "full_name"), "description": str(body, "description"),
		"visibility": repoVisibility(body), "private": priv, "fork": fork,
		"archived": archived, "default_branch": str(body, "default_branch"),
		"language": str(body, "language"), "stars": num(body["stargazers_count"]),
		"forks": num(body["forks_count"]), "open_issues": num(body["open_issues_count"]),
		"pushed_at": str(body, "pushed_at"), "url": str(body, "html_url"),
	}) {
		return
	}
	fmt.Printf("%s (%s, default %s)\n", str(body, "full_name"), repoVisibility(body), str(body, "default_branch"))
	if d := str(body, "description"); d != "" {
		fmt.Println(d)
	}
	fmt.Printf("★ %d  forks %d  open issues %d  %s\n",
		num(body["stargazers_count"]), num(body["forks_count"]),
		num(body["open_issues_count"]), str(body, "html_url"))
}

// inlineOrFile resolves an inline-text flag against its file
// counterpart (--body/--body-file, --notes/--notes-file). Giving
// both is an error instead of silently posting the file and
// discarding the inline text (or vice versa).
func inlineOrFile(inline, file, inlineFlag, fileFlag string) (string, error) {
	if inline != "" && file != "" {
		return "", fmt.Errorf("--%s and --%s cannot be used together", inlineFlag, fileFlag)
	}
	if file != "" {
		return readBodyFile(file), nil
	}
	return inline, nil
}

func mustInlineOrFile(inline, file, inlineFlag, fileFlag string) string {
	text, err := inlineOrFile(inline, file, inlineFlag, fileFlag)
	if err != nil {
		fatal("%v", err)
	}
	return text
}

// mustBody resolves --body / --body-file (pr/issue create + comment).
func mustBody(body, bodyFile string) string {
	return mustInlineOrFile(body, bodyFile, "body", "body-file")
}

func cmdPRView(spec string) {
	owner, repo, n := parsePRSpec(spec)
	body, err := callMap("GET", fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, n), nil)
	if err != nil {
		fatal("%v", err)
	}
	user, _ := body["user"].(map[string]any)
	head, _ := body["head"].(map[string]any)
	base, _ := body["base"].(map[string]any)
	merged, _ := body["merged"].(bool)
	draft, _ := body["draft"].(bool)
	if emit(map[string]any{
		"owner": owner, "repo": repo, "number": n, "state": str(body, "state"),
		"title": str(body, "title"), "author": str(user, "login"),
		"head": str(head, "label"), "base": str(base, "ref"),
		"merged": merged, "draft": draft, "mergeable_state": str(body, "mergeable_state"),
		"additions": num(body["additions"]), "deletions": num(body["deletions"]),
		"changed_files": num(body["changed_files"]), "url": str(body, "html_url"),
	}) {
		return
	}
	fmt.Println(formatPRLine(body))
	fmt.Printf("+%d -%d in %d files  %s\n", num(body["additions"]),
		num(body["deletions"]), num(body["changed_files"]), str(body, "html_url"))
}

// cmdComment posts an issue comment; PRs share the issues endpoint.
func cmdComment(kind, spec, bodyText string) {
	if strings.TrimSpace(bodyText) == "" {
		fatal("%s comment needs --body TEXT or --body-file F", kind)
	}
	owner, repo, n := parsePRSpec(spec)
	body, err := callMap("POST",
		fmt.Sprintf("/repos/%s/%s/issues/%d/comments", owner, repo, n),
		map[string]any{"body": bodyText})
	if err != nil {
		fatal("%v", err)
	}
	if !emit(map[string]any{"owner": owner, "repo": repo, "number": n,
		"comment_id": num(body["id"]), "url": str(body, "html_url")}) {
		fmt.Printf("commented on %s/%s#%d: %s\n", owner, repo, n, str(body, "html_url"))
	}
}

func cmdPRClose(spec string) {
	owner, repo, n := parsePRSpec(spec)
	body, err := callMap("PATCH", fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, n),
		map[string]any{"state": "closed"})
	if err != nil {
		fatal("%v", err)
	}
	if !emit(map[string]any{"owner": owner, "repo": repo, "number": n,
		"state": str(body, "state"), "url": str(body, "html_url")}) {
		fmt.Printf("closed %s/%s#%d\n", owner, repo, n)
	}
}

func cmdIssueView(spec string) {
	owner, repo, n := parsePRSpec(spec)
	body, err := callMap("GET", fmt.Sprintf("/repos/%s/%s/issues/%d", owner, repo, n), nil)
	if err != nil {
		fatal("%v", err)
	}
	if isPullRequest(body) {
		fatal("%s/%s#%d is a pull request, use: mgit pr view %s", owner, repo, n, spec)
	}
	user, _ := body["user"].(map[string]any)
	var labels []string
	for _, l := range toList(body["labels"]) {
		if name := str(l, "name"); name != "" {
			labels = append(labels, name)
		}
	}
	if emit(map[string]any{
		"owner": owner, "repo": repo, "number": n, "state": str(body, "state"),
		"title": str(body, "title"), "author": str(user, "login"),
		"labels": strs(labels), "comments": num(body["comments"]),
		"url": str(body, "html_url"),
	}) {
		return
	}
	fmt.Println(formatIssueLine(body))
	fmt.Printf("%d comments  %s\n", num(body["comments"]), str(body, "html_url"))
}

func cmdIssueSetState(spec, state string) {
	owner, repo, n := parsePRSpec(spec)
	body, err := callMap("PATCH", fmt.Sprintf("/repos/%s/%s/issues/%d", owner, repo, n),
		map[string]any{"state": state})
	if err != nil {
		fatal("%v", err)
	}
	if !emit(map[string]any{"owner": owner, "repo": repo, "number": n,
		"state": str(body, "state"), "url": str(body, "html_url")}) {
		fmt.Printf("%s %s/%s#%d\n", str(body, "state"), owner, repo, n)
	}
}

func cmdReleaseList(repoSpec string, limit int) {
	owner, repo := splitRepo(repoSpec)
	_, body, err := call("GET",
		fmt.Sprintf("/repos/%s/%s/releases?per_page=%d", owner, repo, limit),
		nil, "", false)
	if err != nil {
		fatal("%v", err)
	}
	releases := toList(body)
	if jsonOut {
		list := []map[string]any{}
		for _, r := range releases {
			draft, _ := r["draft"].(bool)
			prerelease, _ := r["prerelease"].(bool)
			list = append(list, map[string]any{"tag": str(r, "tag_name"),
				"name": str(r, "name"), "draft": draft, "prerelease": prerelease,
				"published_at": str(r, "published_at"), "url": str(r, "html_url")})
		}
		emit(map[string]any{"owner": owner, "repo": repo, "releases": list})
		return
	}
	if len(releases) == 0 {
		fmt.Printf("%s/%s has no releases\n", owner, repo)
		return
	}
	for _, r := range releases {
		fmt.Println(formatReleaseLine(r))
	}
}

// actionsRunsPath builds the workflow-runs list path with filters.
func actionsRunsPath(owner, repo string, limit int, branch, status string) string {
	q := url.Values{}
	q.Set("per_page", fmt.Sprint(limit))
	if branch != "" {
		q.Set("branch", branch)
	}
	if status != "" {
		q.Set("status", status)
	}
	return fmt.Sprintf("/repos/%s/%s/actions/runs?%s", owner, repo, q.Encode())
}

func formatRunLine(run map[string]any) string {
	conclusion := str(run, "conclusion")
	if conclusion == "" {
		conclusion = str(run, "status")
	}
	return fmt.Sprintf("#%-6s %-12s %-20s %s (%s)",
		formatNumber(run["run_number"]), conclusion,
		str(run, "name"), str(run, "head_branch"), short(str(run, "head_sha")))
}

func cmdActionsList(repoSpec string, limit int, branch, status string) {
	owner, repo := splitRepo(repoSpec)
	body, err := callMap("GET", actionsRunsPath(owner, repo, limit, branch, status), nil)
	if err != nil {
		fatal("%v", err)
	}
	runs := toList(body["workflow_runs"])
	if jsonOut {
		list := []map[string]any{}
		for _, r := range runs {
			list = append(list, map[string]any{
				"id": num(r["id"]), "run_number": num(r["run_number"]),
				"name": str(r, "name"), "status": str(r, "status"),
				"conclusion": str(r, "conclusion"), "branch": str(r, "head_branch"),
				"head_sha": str(r, "head_sha"), "event": str(r, "event"),
				"created_at": str(r, "created_at"), "url": str(r, "html_url")})
		}
		emit(map[string]any{"owner": owner, "repo": repo,
			"total_count": num(body["total_count"]), "runs": list})
		return
	}
	if len(runs) == 0 {
		fmt.Printf("%s/%s has no workflow runs\n", owner, repo)
		return
	}
	for _, r := range runs {
		fmt.Println(formatRunLine(r))
	}
}

func cmdTagList(repoSpec string, limit int) {
	owner, repo := splitRepo(repoSpec)
	_, body, err := call("GET",
		fmt.Sprintf("/repos/%s/%s/tags?per_page=%d", owner, repo, limit),
		nil, "", false)
	if err != nil {
		fatal("%v", err)
	}
	tags := toList(body)
	if jsonOut {
		list := []map[string]any{}
		for _, t := range tags {
			commit, _ := t["commit"].(map[string]any)
			list = append(list, map[string]any{"name": str(t, "name"),
				"sha": str(commit, "sha")})
		}
		emit(map[string]any{"owner": owner, "repo": repo, "tags": list})
		return
	}
	if len(tags) == 0 {
		fmt.Printf("%s/%s has no tags\n", owner, repo)
		return
	}
	for _, t := range tags {
		commit, _ := t["commit"].(map[string]any)
		fmt.Printf("%-24s %s\n", str(t, "name"), short(str(commit, "sha")))
	}
}
