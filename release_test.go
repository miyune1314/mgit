package main

import (
	"reflect"
	"testing"
)

func TestReleasePayload(t *testing.T) {
	got := releasePayload("v1.2.3", "Release 1.2.3", "notes here", true, false)
	want := map[string]any{
		"tag_name":   "v1.2.3",
		"name":       "Release 1.2.3",
		"body":       "notes here",
		"draft":      false,
		"prerelease": true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestReleasePayloadOmitsEmptyNameAndNotes(t *testing.T) {
	got := releasePayload("v0.1.0", "", "", false, true)
	want := map[string]any{
		"tag_name":   "v0.1.0",
		"draft":      true,
		"prerelease": false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestFormatReleaseLine(t *testing.T) {
	release := map[string]any{
		"tag_name": "v1.0.0", "name": "First",
		"html_url": "https://github.com/o/r/releases/tag/v1.0.0",
	}
	want := "release First: https://github.com/o/r/releases/tag/v1.0.0"
	if got := formatReleaseLine(release); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// No name: fall back to the tag; draft/prerelease are marked.
	release = map[string]any{
		"tag_name": "v1.0.0-rc1", "draft": true, "prerelease": true,
		"html_url": "https://github.com/o/r/releases/tag/v1.0.0-rc1",
	}
	want = "release v1.0.0-rc1: https://github.com/o/r/releases/tag/v1.0.0-rc1  [draft, prerelease]"
	if got := formatReleaseLine(release); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
