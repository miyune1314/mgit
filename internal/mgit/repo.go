package mgit

import (
	"fmt"
	"strconv"
	"strings"
)

// parsePositiveInt validates a count flag value (e.g. --limit, -n).
func parsePositiveInt(v, flag string) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid %s %q (want a positive number)", flag, v)
	}
	return n, nil
}

// parseLimit validates a repo list --limit value; "" means 30.
func parseLimit(v string) (int, error) {
	if v == "" {
		return 30, nil
	}
	return parsePositiveInt(v, "--limit")
}

// repoListEndpoint picks the list-repos endpoint for owner. Orgs go
// through /orgs (private repos the token can see are included); the
// authenticated user goes through /user/repos for the same reason;
// anyone else only exposes public repos via /users.
func repoListEndpoint(owner, ownerType, me string) string {
	switch {
	case ownerType == "Organization":
		return fmt.Sprintf("/orgs/%s/repos", owner)
	case owner == me:
		return "/user/repos?affiliation=owner"
	default:
		return fmt.Sprintf("/users/%s/repos", owner)
	}
}

func repoVisibility(repo map[string]any) string {
	if v := str(repo, "visibility"); v != "" {
		return v
	}
	if priv, _ := repo["private"].(bool); priv {
		return "private"
	}
	return "public"
}

func formatRepoLine(repo map[string]any) string {
	updated := str(repo, "updated_at")
	if len(updated) > 10 {
		updated = updated[:10]
	}
	line := fmt.Sprintf("%-30s %-8s %s  %s",
		str(repo, "name"), repoVisibility(repo), updated, str(repo, "description"))
	var marks []string
	if fork, _ := repo["fork"].(bool); fork {
		marks = append(marks, "fork")
	}
	if archived, _ := repo["archived"].(bool); archived {
		marks = append(marks, "archived")
	}
	if len(marks) > 0 {
		line = strings.TrimRight(line, " ") + "  [" + strings.Join(marks, ", ") + "]"
	}
	return strings.TrimRight(line, " ")
}

func cmdRepoList(owner string, limit int) {
	if owner == "" || strings.Contains(owner, "/") {
		fatal("expected OWNER, got: %q", owner)
	}
	account, err := callMap("GET", fmt.Sprintf("/users/%s", owner), nil)
	if err != nil {
		fatal("%v", err)
	}
	me := ""
	if str(account, "type") != "Organization" {
		if user, err := callMap("GET", "/user", nil); err == nil {
			me = str(user, "login")
		}
	}
	endpoint := repoListEndpoint(owner, str(account, "type"), me)
	sep := "?"
	if strings.Contains(endpoint, "?") {
		sep = "&"
	}
	var repos []map[string]any
	for page := 1; len(repos) < limit; page++ {
		perPage := limit - len(repos)
		if perPage > 100 {
			perPage = 100
		}
		_, body, err := call("GET",
			fmt.Sprintf("%s%ssort=updated&per_page=%d&page=%d", endpoint, sep, perPage, page),
			nil, "", false)
		if err != nil {
			fatal("%v", err)
		}
		list := toList(body)
		repos = append(repos, list...)
		if len(list) < perPage {
			break
		}
	}
	if jsonOut {
		list := []map[string]any{}
		for _, repo := range repos {
			fork, _ := repo["fork"].(bool)
			archived, _ := repo["archived"].(bool)
			priv, _ := repo["private"].(bool)
			list = append(list, map[string]any{"name": str(repo, "name"),
				"full_name":  str(repo, "full_name"),
				"visibility": repoVisibility(repo), "private": priv,
				"fork": fork, "archived": archived,
				"description": str(repo, "description"),
				"updated_at":  str(repo, "updated_at"),
				"url":         str(repo, "html_url")})
		}
		emit(map[string]any{"owner": owner, "repositories": list})
		return
	}
	if len(repos) == 0 {
		fmt.Printf("%s has no repositories\n", owner)
		return
	}
	for _, repo := range repos {
		fmt.Println(formatRepoLine(repo))
	}
}
