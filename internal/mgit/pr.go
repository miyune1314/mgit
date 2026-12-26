package mgit

import (
	"fmt"
	"strconv"
	"strings"
)

// parseNumberedSpec parses OWNER/REPO#N.
func parseNumberedSpec(spec string) (string, string, int, error) {
	hash := strings.LastIndex(spec, "#")
	if hash < 0 {
		return "", "", 0, fmt.Errorf("expected OWNER/REPO#N, got: %q", spec)
	}
	owner, repo, err := parseRepoSpec(spec[:hash])
	if err != nil {
		return "", "", 0, err
	}
	n, err := strconv.Atoi(spec[hash+1:])
	if err != nil || n <= 0 {
		return "", "", 0, fmt.Errorf("invalid number in %q", spec)
	}
	return owner, repo, n, nil
}

func parsePRSpec(spec string) (string, string, int) {
	owner, repo, n, err := parseNumberedSpec(spec)
	if err != nil {
		fatal("%v", err)
	}
	return owner, repo, n
}

// normalizeState validates a list --state value; "" means open.
func normalizeState(state string) (string, error) {
	switch state {
	case "":
		return "open", nil
	case "open", "closed", "all":
		return state, nil
	default:
		return "", fmt.Errorf("invalid --state %q (want open|closed|all)", state)
	}
}

func mustState(state string) string {
	s, err := normalizeState(state)
	if err != nil {
		fatal("%v", err)
	}
	return s
}

// requestReviewers asks reviewers to review a PR and returns who is
// actually recorded afterwards: requested_reviewers can silently
// come back empty, so read it back instead of trusting the POST.
func requestReviewers(owner, repo string, n int, reviewers []string) ([]string, error) {
	_, err := callMap("POST",
		fmt.Sprintf("/repos/%s/%s/pulls/%d/requested_reviewers", owner, repo, n),
		map[string]any{"reviewers": reviewers})
	if err != nil {
		return nil, err
	}
	body, err := callMap("GET",
		fmt.Sprintf("/repos/%s/%s/pulls/%d/requested_reviewers", owner, repo, n), nil)
	if err != nil {
		return nil, err
	}
	var got []string
	for _, u := range toList(body["users"]) {
		got = append(got, str(u, "login"))
	}
	return got, nil
}

func cmdPRReview(spec string, reviewers []string) {
	if len(reviewers) == 0 {
		fatal("pr review needs --reviewer USER (repeatable, comma-separated ok)")
	}
	owner, repo, n := parsePRSpec(spec)
	got, err := requestReviewers(owner, repo, n, reviewers)
	if err != nil {
		fatal("%v", err)
	}
	if !emit(map[string]any{"owner": owner, "repo": repo, "number": n,
		"reviewers": strs(got)}) {
		fmt.Printf("requested review on %s/%s#%d from: %s\n",
			owner, repo, n, strings.Join(got, ", "))
	}
}

func formatPRLine(pr map[string]any) string {
	user, _ := pr["user"].(map[string]any)
	head, _ := pr["head"].(map[string]any)
	base, _ := pr["base"].(map[string]any)
	return fmt.Sprintf("#%-4s %-6s %s  (%s -> %s, by %s)",
		formatNumber(pr["number"]), str(pr, "state"), str(pr, "title"),
		str(head, "label"), str(base, "ref"), str(user, "login"))
}

func cmdPRList(repoSpec, state string) {
	owner, repo := splitRepo(repoSpec)
	state = mustState(state)
	_, body, err := call("GET",
		fmt.Sprintf("/repos/%s/%s/pulls?state=%s&per_page=50", owner, repo, state),
		nil, "", false)
	if err != nil {
		fatal("%v", err)
	}
	prs := toList(body)
	if jsonOut {
		list := []map[string]any{}
		for _, pr := range prs {
			user, _ := pr["user"].(map[string]any)
			head, _ := pr["head"].(map[string]any)
			base, _ := pr["base"].(map[string]any)
			list = append(list, map[string]any{"number": num(pr["number"]),
				"state": str(pr, "state"), "title": str(pr, "title"),
				"head": str(head, "label"), "base": str(base, "ref"),
				"author": str(user, "login"), "url": str(pr, "html_url")})
		}
		emit(map[string]any{"owner": owner, "repo": repo, "state": state,
			"pull_requests": list})
		return
	}
	if len(prs) == 0 {
		label := state + " "
		if state == "all" {
			label = ""
		}
		fmt.Printf("%s/%s has no %sPRs\n", owner, repo, label)
		return
	}
	for _, pr := range prs {
		fmt.Println(formatPRLine(pr))
	}
}

func cmdPRMerge(spec, method string) {
	owner, repo, n := parsePRSpec(spec)
	if method == "" {
		method = "merge"
	}
	body, err := callMap("PUT",
		fmt.Sprintf("/repos/%s/%s/pulls/%d/merge", owner, repo, n),
		map[string]any{"merge_method": method})
	if err != nil {
		fatal("%v", err)
	}
	if !emit(map[string]any{"merged": true, "owner": owner, "repo": repo,
		"number": n, "method": method, "sha": str(body, "sha")}) {
		fmt.Printf("merged %s/%s#%d (%s): %s\n",
			owner, repo, n, method, short(str(body, "sha")))
	}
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
