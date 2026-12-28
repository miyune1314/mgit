package mgit

import (
	"os"
	"path/filepath"
	"strings"
)

// .gitignore support, following git's pattern semantics
// (gitignore(5)) as closely as a directory walk allows:
//
//   - Blank lines and #-comments are skipped; \# and \! escape
//     the leading character, trailing spaces are ignored unless
//     backslash-escaped.
//   - A leading ! negates the pattern; the last matching pattern
//     decides, and patterns from deeper .gitignore files take
//     precedence over shallower ones.
//   - A trailing / matches directories only. Excluding a
//     directory excludes everything under it, and (as in git) a
//     negation cannot re-include a file whose parent directory
//     is excluded — use "dir/*" plus "!dir/keep" for that.
//   - A pattern containing a slash (other than a trailing one)
//     is anchored to the directory holding the .gitignore;
//     otherwise it matches the basename at any depth below it.
//   - *, ? and [...] never match /; ** matches across
//     directories ("**/foo", "abc/**", "a/**/b").
//
// Only per-directory .gitignore files are read; the global
// excludes file and .git/info/exclude are not (mgit working
// copies usually have no .git at all). Tracked files are exempt
// — see scanLocal.

type ignorePattern struct {
	base     string // slash rel dir holding the .gitignore, "" for root
	negate   bool
	dirOnly  bool
	anchored bool
	segments []string
}

// parseGitignore parses one .gitignore file's content; base is
// the slash-separated directory (relative to the repo root)
// containing it.
func parseGitignore(content, base string) []ignorePattern {
	var out []ignorePattern
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		// Trailing spaces are ignored unless escaped.
		for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, `\ `) {
			line = line[:len(line)-1]
		}
		line = strings.ReplaceAll(line, `\ `, " ")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p := ignorePattern{base: base}
		switch {
		case strings.HasPrefix(line, `\!`):
			line = line[1:]
		case strings.HasPrefix(line, `\#`):
			line = line[1:]
		case strings.HasPrefix(line, "!"):
			p.negate = true
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			p.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if line == "" {
			continue
		}
		if strings.Contains(line, "/") {
			p.anchored = true
			line = strings.TrimPrefix(line, "/")
		}
		if line == "" {
			continue
		}
		p.segments = strings.Split(line, "/")
		out = append(out, p)
	}
	return out
}

// loadGitignore reads dir/.gitignore if present.
func loadGitignore(absDir, relDir string) ([]ignorePattern, error) {
	content, err := os.ReadFile(filepath.Join(absDir, ".gitignore"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseGitignore(string(content), relDir), nil
}

// match reports whether the pattern matches rel (slash path
// relative to the repo root).
func (p ignorePattern) match(rel string, isDir bool) bool {
	if p.dirOnly && !isDir {
		return false
	}
	sub := rel
	if p.base != "" {
		if !strings.HasPrefix(rel, p.base+"/") {
			return false
		}
		sub = rel[len(p.base)+1:]
	}
	if !p.anchored {
		base := sub
		if i := strings.LastIndexByte(sub, '/'); i >= 0 {
			base = sub[i+1:]
		}
		return matchSegment(p.segments[0], base)
	}
	return matchSegments(p.segments, strings.Split(sub, "/"))
}

// gitignored applies the pattern stack in order; the last
// matching pattern decides.
func gitignored(patterns []ignorePattern, rel string, isDir bool) bool {
	ignored := false
	for _, p := range patterns {
		if p.match(rel, isDir) {
			ignored = !p.negate
		}
	}
	return ignored
}

// matchSegments matches anchored pattern segments against path
// segments, with ** crossing directories. A trailing /**
// requires at least one segment under it ("abc/**" matches
// everything inside abc, not abc itself); a middle or leading
// ** may match zero segments.
func matchSegments(pat, path []string) bool {
	if len(pat) == 0 {
		return len(path) == 0
	}
	if pat[0] == "**" {
		if len(pat) == 1 {
			return len(path) > 0
		}
		for i := 0; i <= len(path); i++ {
			if matchSegments(pat[1:], path[i:]) {
				return true
			}
		}
		return false
	}
	if len(path) == 0 {
		return false
	}
	return matchSegment(pat[0], path[0]) && matchSegments(pat[1:], path[1:])
}

// matchSegment is fnmatch for one path segment: *, ? and [...]
// (ranges, [!...] / [^...] negation), backslash escapes. The
// segment contains no /, so * cannot cross directories.
func matchSegment(pat, s string) bool {
	for len(pat) > 0 {
		switch pat[0] {
		case '*':
			// Collapse consecutive stars; try every split.
			rest := strings.TrimLeft(pat, "*")
			if rest == "" {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if matchSegment(rest, s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if s == "" {
				return false
			}
			pat, s = pat[1:], s[1:]
		case '[':
			if s == "" {
				return false
			}
			matched, consumed := matchClass(pat, s[0])
			if consumed == 0 {
				// Unterminated class: literal '['.
				if s[0] != '[' {
					return false
				}
				pat, s = pat[1:], s[1:]
				continue
			}
			if !matched {
				return false
			}
			pat, s = pat[consumed:], s[1:]
		case '\\':
			if len(pat) < 2 || s == "" || s[0] != pat[1] {
				return false
			}
			pat, s = pat[2:], s[1:]
		default:
			if s == "" || s[0] != pat[0] {
				return false
			}
			pat, s = pat[1:], s[1:]
		}
	}
	return s == ""
}

// matchClass matches c against a [...] class at the start of
// pat, returning whether it matched and the class length in
// bytes (0 if the class is unterminated).
func matchClass(pat string, c byte) (bool, int) {
	i := 1
	negate := false
	if i < len(pat) && (pat[i] == '!' || pat[i] == '^') {
		negate = true
		i++
	}
	matched := false
	first := true
	for i < len(pat) {
		if pat[i] == ']' && !first {
			if negate {
				matched = !matched
			}
			return matched, i + 1
		}
		first = false
		lo := pat[i]
		if lo == '\\' && i+1 < len(pat) {
			i++
			lo = pat[i]
		}
		// Range, unless the '-' is last before ']'.
		if i+2 < len(pat) && pat[i+1] == '-' && pat[i+2] != ']' {
			hi := pat[i+2]
			step := 3
			if hi == '\\' && i+3 < len(pat) {
				hi = pat[i+3]
				step = 4
			}
			if lo <= c && c <= hi {
				matched = true
			}
			i += step
			continue
		}
		if c == lo {
			matched = true
		}
		i++
	}
	return false, 0
}
