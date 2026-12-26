package mgit

import "testing"

func TestParseLimit(t *testing.T) {
	for in, want := range map[string]int{"": 30, "1": 1, "100": 100, "250": 250} {
		got, err := parseLimit(in)
		if err != nil || got != want {
			t.Errorf("parseLimit(%q) = %d,%v want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"0", "-5", "x", "1.5"} {
		if _, err := parseLimit(in); err == nil {
			t.Errorf("parseLimit(%q): want error", in)
		}
	}
}

func TestRepoListEndpoint(t *testing.T) {
	cases := []struct{ owner, ownerType, me, want string }{
		{"zakonet", "Organization", "someone", "/orgs/zakonet/repos"},
		{"zakonet", "Organization", "zakonet", "/orgs/zakonet/repos"},
		{"alice", "User", "alice", "/user/repos?affiliation=owner"},
		{"alice", "User", "bob", "/users/alice/repos"},
		{"alice", "User", "", "/users/alice/repos"},
	}
	for _, c := range cases {
		if got := repoListEndpoint(c.owner, c.ownerType, c.me); got != c.want {
			t.Errorf("repoListEndpoint(%q,%q,%q) = %q, want %q",
				c.owner, c.ownerType, c.me, got, c.want)
		}
	}
}

func TestRepoVisibility(t *testing.T) {
	cases := []struct {
		repo map[string]any
		want string
	}{
		{map[string]any{"visibility": "internal", "private": true}, "internal"},
		{map[string]any{"visibility": "public", "private": false}, "public"},
		{map[string]any{"private": true}, "private"},
		{map[string]any{"private": false}, "public"},
		{map[string]any{}, "public"},
	}
	for _, c := range cases {
		if got := repoVisibility(c.repo); got != c.want {
			t.Errorf("repoVisibility(%v) = %q, want %q", c.repo, got, c.want)
		}
	}
}

func TestFormatRepoLine(t *testing.T) {
	repo := map[string]any{
		"name": "mgit", "visibility": "public",
		"updated_at":  "2026-12-26T05:58:00Z",
		"description": "A tiny git-like CLI",
	}
	want := "mgit                           public   2026-12-26  A tiny git-like CLI"
	if got := formatRepoLine(repo); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// Null description, fork + archived markers, no trailing spaces.
	repo = map[string]any{
		"name": "old-thing", "private": true,
		"updated_at": "2025-01-02T00:00:00Z",
		"fork":       true, "archived": true,
	}
	want = "old-thing                      private  2025-01-02  [fork, archived]"
	if got := formatRepoLine(repo); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
