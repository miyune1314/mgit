package main

import (
	"fmt"
	"strings"
)

// isPullRequest reports whether an issues-API entry is really a PR:
// the issues endpoint returns both, PRs carry a pull_request key.
func isPullRequest(issue map[string]any) bool {
	_, ok := issue["pull_request"]
	return ok
}

func formatIssueLine(issue map[string]any) string {
	user, _ := issue["user"].(map[string]any)
	line := fmt.Sprintf("#%-4s %-6s %s  (by %s)",
		formatNumber(issue["number"]), str(issue, "state"),
		str(issue, "title"), str(user, "login"))
	var labels []string
	for _, l := range toList(issue["labels"]) {
		if name := str(l, "name"); name != "" {
			labels = append(labels, name)
		}
	}
	if len(labels) > 0 {
		line += "  [" + strings.Join(labels, ", ") + "]"
	}
	return line
}

func cmdIssueList(repoSpec, state string) {
	owner, repo := splitRepo(repoSpec)
	state = mustState(state)
	_, body, err := call("GET",
		fmt.Sprintf("/repos/%s/%s/issues?state=%s&per_page=50", owner, repo, state),
		nil, "", false)
	if err != nil {
		fatal("%v", err)
	}
	var issues []map[string]any
	for _, issue := range toList(body) {
		if !isPullRequest(issue) {
			issues = append(issues, issue)
		}
	}
	if len(issues) == 0 {
		label := state + " "
		if state == "all" {
			label = ""
		}
		fmt.Printf("%s/%s has no %sissues\n", owner, repo, label)
		return
	}
	for _, issue := range issues {
		fmt.Println(formatIssueLine(issue))
	}
}
