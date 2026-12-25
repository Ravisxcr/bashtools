package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCount(t *testing.T) {
	cases := []struct {
		in  string
		out count
		bad bool
	}{
		{"5", count{5, false}, false},
		{"-5", count{5, false}, false},
		{"+5", count{5, true}, false},
		{"2k", count{2048, false}, false},
		{"x", count{}, true},
	}
	for _, c := range cases {
		got, err := parseCount(c.in)
		if (err != nil) != c.bad || (!c.bad && got != c.out) {
			t.Errorf("parseCount(%q) = %v, %v", c.in, got, err)
		}
	}
}

func TestLastLinesOffset(t *testing.T) {
	tests := []struct {
		in   string
		n    int64
		want string
	}{
		{"a\nb\nc\n", 2, "b\nc\n"},
		{"a\nb\nc", 2, "b\nc"},
		{"a\nb\nc\n", 10, "a\nb\nc\n"},
		{"a\nb\nc\n", 0, ""},
		{"\n\n\n", 2, "\n\n"},
		{"", 3, ""},
		{strings.Repeat("x\n", 100000), 3, "x\nx\nx\n"},
	}
	for _, tc := range tests {
		off, err := lastLinesOffset(strings.NewReader(tc.in), int64(len(tc.in)), tc.n)
		if err != nil || tc.in[off:] != tc.want {
			t.Errorf("lastLinesOffset(%.10q, %d) -> %q err=%v, want %q", tc.in, tc.n, tc.in[off:], err, tc.want)
		}
	}
}

func runStream(in string, c count, bytes bool) string {
	var sb strings.Builder
	tailStream(strings.NewReader(in), &sb, c, bytes)
	return sb.String()
}

func TestTailStream(t *testing.T) {
	in := "a\nb\nc\nd\n"
	tests := []struct {
		c     count
		bytes bool
		want  string
	}{
		{count{2, false}, false, "c\nd\n"},
		{count{0, false}, false, ""},
		{count{99, false}, false, in},
		{count{3, true}, false, "c\nd\n"},
		{count{1, true}, false, in},
		{count{9, true}, false, ""},
		{count{3, false}, true, "\nd\n"},
		{count{3, true}, true, "b\nc\nd\n"},
	}
	for _, tc := range tests {
		if got := runStream(in, tc.c, tc.bytes); got != tc.want {
			t.Errorf("tailStream(%v,bytes=%v) = %q, want %q", tc.c, tc.bytes, got, tc.want)
		}
	}
}

func TestTailFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(p, []byte("1\n2\n3\n4\n"), 0o644)
	f, _ := os.Open(p)
	defer f.Close()
	var sb strings.Builder
	off, err := tail(f, &sb, count{n: 2}, false)
	if err != nil || sb.String() != "3\n4\n" || off != 8 {
		t.Errorf("got %q off=%d err=%v", sb.String(), off, err)
	}
}
