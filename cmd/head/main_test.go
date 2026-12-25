package main

import (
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
		{"-5", count{5, true}, false},
		{"+5", count{5, false}, false},
		{"2k", count{2048, false}, false},
		{"1M", count{1 << 20, false}, false},
		{"x", count{}, true},
		{"", count{}, true},
	}
	for _, c := range cases {
		got, err := parseCount(c.in)
		if (err != nil) != c.bad || (!c.bad && got != c.out) {
			t.Errorf("parseCount(%q) = %v, %v", c.in, got, err)
		}
	}
}

func run(in string, c count, bytes bool) string {
	var sb strings.Builder
	head(strings.NewReader(in), &sb, c, bytes)
	return sb.String()
}

func TestHead(t *testing.T) {
	in := "a\nb\nc\nd\n"
	tests := []struct {
		c     count
		bytes bool
		want  string
	}{
		{count{2, false}, false, "a\nb\n"},
		{count{10, false}, false, in},
		{count{0, false}, false, ""},
		{count{1, true}, false, "a\nb\nc\n"},
		{count{0, true}, false, in},
		{count{9, true}, false, ""},
		{count{3, false}, true, "a\nb"},
		{count{3, true}, true, "a\nb\nc"},
	}
	for _, tc := range tests {
		if got := run(in, tc.c, tc.bytes); got != tc.want {
			t.Errorf("head(%v,bytes=%v) = %q, want %q", tc.c, tc.bytes, got, tc.want)
		}
	}
	if got := run("a\nb", count{5, true}, false); got != "" {
		t.Errorf("no trailing newline: %q", got)
	}
	if got := run("a\nb", count{1, false}, false); got != "a\n" {
		t.Errorf("got %q", got)
	}
	if got := run("a\nb", count{5, false}, false); got != "a\nb" {
		t.Errorf("got %q", got)
	}
}
