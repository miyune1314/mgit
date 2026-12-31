package mgit

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// commitsPath builds the list-commits path. The branch goes through
// url.Values: branch names may legally contain '#', '&' or '+'
// (e.g. fix#123, release+hotfix), which unescaped would truncate
// the sha parameter, inject extra query parameters, or decode as
// a space on the server.
func commitsPath(owner, repo, branch string, n int) string {
	q := url.Values{}
	q.Set("per_page", fmt.Sprint(n))
	if branch != "" {
		q.Set("sha", branch)
	}
	return fmt.Sprintf("/repos/%s/%s/commits?%s", owner, repo, q.Encode())
}

func cmdLog(repoSpec, branch string, n int) {
	owner, repo := splitRepo(repoSpec)
	_, body, err := call("GET", commitsPath(owner, repo, branch, n), nil, "", false)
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
