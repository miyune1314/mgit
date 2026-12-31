package mgit

import (
	"net/url"
	"strings"
	"testing"
)

func TestCommitsPath(t *testing.T) {
	p := commitsPath("zakonet", "mgit", "main", 5)
	if p != "/repos/zakonet/mgit/commits?per_page=5&sha=main" {
		t.Errorf("commitsPath = %q", p)
	}
	plain := commitsPath("o", "r", "", 10)
	if strings.Contains(plain, "sha=") {
		t.Errorf("empty branch should be omitted: %q", plain)
	}
	// Branch names may legally contain '#', '&' and '+'; they must
	// survive as one sha value instead of truncating the query,
	// injecting parameters, or decoding as a space.
	for _, branch := range []string{"fix#123", "release+hotfix", "a&per_page=1", "feat/x"} {
		p := commitsPath("o", "r", branch, 5)
		u, err := url.Parse(p)
		if err != nil {
			t.Fatalf("parse %q: %v", p, err)
		}
		if got := u.Query().Get("sha"); got != branch {
			t.Errorf("branch %q: sha = %q (path %q)", branch, got, p)
		}
		if got := u.Query().Get("per_page"); got != "5" {
			t.Errorf("branch %q: per_page = %q (path %q)", branch, got, p)
		}
		if u.Fragment != "" {
			t.Errorf("branch %q: fragment %q leaked (path %q)", branch, u.Fragment, p)
		}
	}
}
