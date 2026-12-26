package main

import (
	"fmt"
	"strings"
)

// releasePayload builds the create-release request body. Name and
// notes are only sent when given, so GitHub's own defaults apply
// otherwise. A tag that does not exist yet is created from the
// default branch by the API.
func releasePayload(tag, name, notes string, prerelease, draft bool) map[string]any {
	payload := map[string]any{
		"tag_name":   tag,
		"draft":      draft,
		"prerelease": prerelease,
	}
	if name != "" {
		payload["name"] = name
	}
	if notes != "" {
		payload["body"] = notes
	}
	return payload
}

func formatReleaseLine(release map[string]any) string {
	name := str(release, "name")
	if name == "" {
		name = str(release, "tag_name")
	}
	line := fmt.Sprintf("release %s: %s", name, str(release, "html_url"))
	var marks []string
	if draft, _ := release["draft"].(bool); draft {
		marks = append(marks, "draft")
	}
	if prerelease, _ := release["prerelease"].(bool); prerelease {
		marks = append(marks, "prerelease")
	}
	if len(marks) > 0 {
		line += "  [" + strings.Join(marks, ", ") + "]"
	}
	return line
}

func cmdReleaseCreate(repoSpec, tag, name, notesFile string, prerelease, draft bool) {
	owner, repo := splitRepo(repoSpec)
	body, err := callMap("POST", fmt.Sprintf("/repos/%s/%s/releases", owner, repo),
		releasePayload(tag, name, readBodyFile(notesFile), prerelease, draft))
	if err != nil {
		fatal("%v", err)
	}
	relName := str(body, "name")
	if relName == "" {
		relName = str(body, "tag_name")
	}
	isDraft, _ := body["draft"].(bool)
	isPrerelease, _ := body["prerelease"].(bool)
	if !emit(map[string]any{"tag": str(body, "tag_name"), "name": relName,
		"url": str(body, "html_url"), "draft": isDraft, "prerelease": isPrerelease}) {
		fmt.Println(formatReleaseLine(body))
	}
}
