package main

import (
	"fmt"
	"strconv"
	"strings"
)

// parsePRSpec parses OWNER/REPO#N.
func parsePRSpec(spec string) (string, string, int) {
	hash := strings.LastIndex(spec, "#")
	if hash < 0 {
		fatal("expected OWNER/REPO#N, got: %q", spec)
	}
	owner, repo := splitRepo(spec[:hash])
	n, err := strconv.Atoi(spec[hash+1:])
	if err != nil || n <= 0 {
		fatal("invalid PR number in %q", spec)
	}
	return owner, repo, n
}

func cmdPRReview(spec string, reviewers []string) {
	if len(reviewers) == 0 {
		fatal("pr review needs --reviewer USER (repeatable, comma-separated ok)")
	}
	owner, repo, n := parsePRSpec(spec)
	_, err := callMap("POST",
		fmt.Sprintf("/repos/%s/%s/pulls/%d/requested_reviewers", owner, repo, n),
		map[string]any{"reviewers": reviewers})
	if err != nil {
		fatal("%v", err)
	}
	// Verify it stuck: requested_reviewers can silently come back
	// empty, so read it back and report what is actually there.
	body, err := callMap("GET",
		fmt.Sprintf("/repos/%s/%s/pulls/%d/requested_reviewers", owner, repo, n), nil)
	if err != nil {
		fatal("%v", err)
	}
	var got []string
	for _, u := range toList(body["users"]) {
		got = append(got, str(u, "login"))
	}
	fmt.Printf("requested review on %s/%s#%d from: %s\n",
		owner, repo, n, strings.Join(got, ", "))
}

func cmdPRList(repoSpec, state string) {
	owner, repo := splitRepo(repoSpec)
	if state == "" {
		state = "open"
	}
	_, body, err := call("GET",
		fmt.Sprintf("/repos/%s/%s/pulls?state=%s&per_page=50", owner, repo, state),
		nil, "", false)
	if err != nil {
		fatal("%v", err)
	}
	prs := toList(body)
	if len(prs) == 0 {
		fmt.Printf("%s/%s has no %s PRs\n", owner, repo, state)
		return
	}
	for _, pr := range prs {
		user, _ := pr["user"].(map[string]any)
		head, _ := pr["head"].(map[string]any)
		base, _ := pr["base"].(map[string]any)
		fmt.Printf("#%-4s %-6s %s  (%s -> %s, by %s)\n",
			formatNumber(pr["number"]), str(pr, "state"), str(pr, "title"),
			str(head, "label"), str(base, "ref"), str(user, "login"))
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
	fmt.Printf("merged %s/%s#%d (%s): %s\n",
		owner, repo, n, method, short(str(body, "sha")))
}
