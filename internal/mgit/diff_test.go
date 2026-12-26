package mgit

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestSplitLinesKeepEnds(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"a", []string{"a"}},
		{"a\n", []string{"a\n"}},
		{"a\nb\n", []string{"a\n", "b\n"}},
		{"a\nb", []string{"a\n", "b"}},
		{"\n\n", []string{"\n", "\n"}},
		{"a\r\nb\r\n", []string{"a\r\n", "b\r\n"}},
	}
	for _, c := range cases {
		if got := splitLinesKeepEnds(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("splitLinesKeepEnds(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// applyOps replays an edit script over a, verifying context/deleted
// lines match a, and returns the reconstructed b.
func applyOps(t *testing.T, a []string, ops []diffOp) []string {
	t.Helper()
	var out []string
	i := 0
	for _, op := range ops {
		switch op.kind {
		case ' ':
			if i >= len(a) || a[i] != op.line {
				t.Fatalf("context op %q does not match a[%d]", op.line, i)
			}
			out = append(out, op.line)
			i++
		case '-':
			if i >= len(a) || a[i] != op.line {
				t.Fatalf("delete op %q does not match a[%d]", op.line, i)
			}
			i++
		case '+':
			out = append(out, op.line)
		default:
			t.Fatalf("unknown op kind %q", op.kind)
		}
	}
	if i != len(a) {
		t.Fatalf("ops consumed %d of %d lines of a", i, len(a))
	}
	return out
}

func lines(s string) []string { return splitLinesKeepEnds(s) }

func TestMyersOpsReconstructs(t *testing.T) {
	cases := []struct{ name, a, b string }{
		{"both empty", "", ""},
		{"identical", "a\nb\nc\n", "a\nb\nc\n"},
		{"insert only", "", "a\nb\n"},
		{"delete only", "a\nb\n", ""},
		{"append", "a\n", "a\nb\n"},
		{"prepend", "b\n", "a\nb\n"},
		{"replace middle", "a\nb\nc\n", "a\nB\nc\n"},
		{"replace all", "a\nb\n", "x\ny\nz\n"},
		{"no trailing newline", "a\nb", "a\nc"},
		{"repeated lines", "x\nx\nx\n", "x\nx\n"},
		{"move block", "a\nb\nc\nd\n", "c\nd\na\nb\n"},
		{"interleave", "1\n2\n3\n4\n5\n", "1\nx\n3\ny\n5\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, b := lines(c.a), lines(c.b)
			got := applyOps(t, a, myersOps(a, b))
			if len(got) == 0 && len(b) == 0 {
				return
			}
			if !reflect.DeepEqual(got, b) {
				t.Errorf("reconstructed %q, want %q", got, b)
			}
		})
	}
}

func TestMyersOpsMinimal(t *testing.T) {
	// One changed line in the middle: exactly one - and one +.
	a := lines("a\nb\nc\nd\ne\n")
	b := lines("a\nb\nC\nd\ne\n")
	var dels, adds, ctx int
	for _, op := range myersOps(a, b) {
		switch op.kind {
		case '-':
			dels++
		case '+':
			adds++
		case ' ':
			ctx++
		}
	}
	if dels != 1 || adds != 1 || ctx != 4 {
		t.Errorf("dels=%d adds=%d ctx=%d, want 1/1/4", dels, adds, ctx)
	}
}

func numbered(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("l%d\n", i+1)
	}
	return out
}

func TestUnifiedDiffIdenticalHasNoHunks(t *testing.T) {
	out := unifiedDiff(lines("a\nb\n"), lines("a\nb\n"), "a/f", "b/f")
	if out != "--- a/f\n+++ b/f\n" {
		t.Errorf("got %q", out)
	}
}

func TestUnifiedDiffChangeWithContext(t *testing.T) {
	a := numbered(10)
	b := numbered(10)
	b[4] = "L5\n"
	out := unifiedDiff(a, b, "a/f", "b/f")
	for _, want := range []string{
		"--- a/f\n+++ b/f\n", "@@ -2,7 +2,7 @@\n",
		" l2\n", "-l5\n", "+L5\n", " l8\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("diff missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"l1", "l9", "l10"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("diff should not contain %q:\n%s", unwanted, out)
		}
	}
}

func TestUnifiedDiffPureInsertAndDelete(t *testing.T) {
	out := unifiedDiff(nil, lines("a\nb\n"), "a/f", "b/f")
	if !strings.Contains(out, "@@ -0,0 +1,2 @@\n+a\n+b\n") {
		t.Errorf("insert diff:\n%s", out)
	}
	out = unifiedDiff(lines("a\nb\n"), nil, "a/f", "b/f")
	if !strings.Contains(out, "@@ -1,2 +0,0 @@\n-a\n-b\n") {
		t.Errorf("delete diff:\n%s", out)
	}
}

func TestUnifiedDiffDistantChangesSplitHunks(t *testing.T) {
	a := numbered(20)
	b := numbered(20)
	b[1] = "L2\n"
	b[18] = "L19\n"
	out := unifiedDiff(a, b, "a/f", "b/f")
	if n := strings.Count(out, "\n@@ -"); n != 2 {
		t.Errorf("got %d hunks, want 2:\n%s", n, out)
	}
}

func TestUnifiedDiffNearbyChangesMergeHunks(t *testing.T) {
	a := numbered(12)
	b := numbered(12)
	b[1] = "L2\n"
	b[5] = "L6\n"
	out := unifiedDiff(a, b, "a/f", "b/f")
	if n := strings.Count(out, "\n@@ -"); n != 1 {
		t.Errorf("got %d hunks, want 1:\n%s", n, out)
	}
}

func TestUnifiedDiffNoNewlineAtEOF(t *testing.T) {
	out := unifiedDiff(lines("a\nb"), lines("a\nc"), "a/f", "b/f")
	if !strings.Contains(out, "-b\n\\ No newline at end of file\n") ||
		!strings.Contains(out, "+c\n\\ No newline at end of file\n") {
		t.Errorf("diff:\n%s", out)
	}
}
