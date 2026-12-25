package main

import (
	"math/rand"
	"strings"
	"testing"
)

func lcsLen(a, b []int) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else {
				cur[j] = max(prev[j], cur[j-1])
			}
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// checkScript verifies the script is valid and minimal.
func checkScript(t *testing.T, a, b []int) {
	t.Helper()
	del, ins := diffSeq(a, b)
	var ka, kb []int
	for i, d := range del {
		if !d {
			ka = append(ka, a[i])
		}
	}
	for j, s := range ins {
		if !s {
			kb = append(kb, b[j])
		}
	}
	if len(ka) != len(kb) {
		t.Fatalf("kept lengths differ for %v / %v", a, b)
	}
	for i := range ka {
		if ka[i] != kb[i] {
			t.Fatalf("kept lines differ for %v / %v", a, b)
		}
	}
	if want := lcsLen(a, b); len(ka) != want {
		t.Fatalf("not minimal for %v / %v: kept %d, LCS %d", a, b, len(ka), want)
	}
}

func TestDiffSeqRandom(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for iter := 0; iter < 5000; iter++ {
		alpha := 1 + r.Intn(5)
		a := make([]int, r.Intn(25))
		b := make([]int, r.Intn(25))
		for i := range a {
			a[i] = r.Intn(alpha)
		}
		for i := range b {
			b[i] = r.Intn(alpha)
		}
		checkScript(t, a, b)
	}
}

func TestDiffSeqEdges(t *testing.T) {
	checkScript(t, nil, nil)
	checkScript(t, []int{1, 2, 3}, nil)
	checkScript(t, nil, []int{1, 2, 3})
	checkScript(t, []int{1, 2, 3}, []int{1, 2, 3})
	checkScript(t, []int{1, 2, 3}, []int{4, 5, 6})
}

func TestDiffSeqLargeSimilar(t *testing.T) {
	n := 200000
	a := make([]int, n)
	for i := range a {
		a[i] = i
	}
	b := append([]int{}, a...)
	b = append(b[:1000], b[1010:]...)
	b[50000] = -1
	del, ins := diffSeq(a, b)
	nd, ni := 0, 0
	for _, d := range del {
		if d {
			nd++
		}
	}
	for _, s := range ins {
		if s {
			ni++
		}
	}
	if nd != 11 || ni != 1 {
		t.Errorf("deleted %d inserted %d", nd, ni)
	}
}

func render(t *testing.T, a, b string, opt *options) string {
	t.Helper()
	var sb strings.Builder
	fa, fb := splitLines([]byte(a)), splitLines([]byte(b))
	changes := computeChanges(fa, fb, opt)
	writeDiff(&sb, fa, fb, changes, opt)
	return sb.String()
}

func TestNormalFormat(t *testing.T) {
	opt := &options{format: fmtNormal}
	got := render(t, "a\nb\nc\n", "a\nx\nc\nd\n", opt)
	want := "2c2\n< b\n---\n> x\n3a4\n> d\n"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
	got = render(t, "a\nb\nc\n", "a\nc\n", opt)
	if got != "2d1\n< b\n" {
		t.Errorf("got %q", got)
	}
}

func TestUnifiedFormat(t *testing.T) {
	opt := &options{format: fmtUnified, context: 1}
	got := render(t, "1\n2\n3\n4\n5\n6\n7\n8\n", "1\n2\n3\nX\n5\n6\n7\n8\n", opt)
	want := "@@ -3,3 +3,3 @@\n 3\n-4\n+X\n 5\n"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
	// Two distant changes produce two hunks; close ones merge.
	got = render(t, "1\n2\n3\n4\n5\n6\n7\n8\n9\n", "X\n2\n3\n4\n5\n6\n7\n8\nY\n", opt)
	if strings.Count(got, "@@ -") != 2 {
		t.Errorf("expected 2 hunks: %q", got)
	}
	got = render(t, "1\n2\n3\n4\n5\n", "X\n2\n3\n4\nY\n", &options{format: fmtUnified, context: 3})
	if strings.Count(got, "@@ -") != 1 {
		t.Errorf("expected merged hunk: %q", got)
	}
}

func TestNoNewlineAtEOF(t *testing.T) {
	opt := &options{format: fmtNormal}
	got := render(t, "a\nb", "a\nb\n", opt)
	if !strings.Contains(got, `\ No newline at end of file`) {
		t.Errorf("missing marker: %q", got)
	}
}

func TestIgnoreOptions(t *testing.T) {
	cases := []struct {
		name string
		opt  options
		a, b string
		same bool
	}{
		{"-i", options{ignoreCase: true}, "Hello\n", "hELLO\n", true},
		{"no -i", options{}, "Hello\n", "hELLO\n", false},
		{"-w", options{ignoreAllSpace: true}, "a b  c\n", "abc\n", true},
		{"-b", options{ignoreSpaceChange: true}, "a  b \n", "a b\n", true},
		{"-b keeps gap", options{ignoreSpaceChange: true}, "ab\n", "a b\n", false},
		{"cr", options{stripCR: true}, "a\r\nb\r\n", "a\nb\n", true},
		{"no cr", options{}, "a\r\n", "a\n", false},
		{"-B", options{ignoreBlank: true}, "a\n\n\nb\n", "a\nb\n", true},
		{"-B real change", options{ignoreBlank: true}, "a\n\nb\n", "a\nc\nb\n", false},
	}
	for _, c := range cases {
		opt := c.opt
		opt.format = fmtNormal
		fa, fb := splitLines([]byte(c.a)), splitLines([]byte(c.b))
		same := len(computeChanges(fa, fb, &opt)) == 0
		if same != c.same {
			t.Errorf("%s: same=%v want %v", c.name, same, c.same)
		}
	}
}

func TestContextFormat(t *testing.T) {
	opt := &options{format: fmtContext, context: 1}
	got := render(t, "a\nb\nc\n", "a\nX\nc\n", opt)
	want := "***************\n*** 1,3 ****\n  a\n! b\n  c\n--- 1,3 ----\n  a\n! X\n  c\n"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestSplitLinesAndBinary(t *testing.T) {
	l := splitLines([]byte("a\nb"))
	if len(l.text) != 2 || !l.noNL {
		t.Errorf("bad split %+v", l)
	}
	if len(splitLines(nil).text) != 0 {
		t.Error("empty should have no lines")
	}
	if !isBinary([]byte("ab\x00c")) || isBinary([]byte("abc")) {
		t.Error("binary detection")
	}
}
