package main

import (
	"bufio"
	"strings"
	"testing"
)

func run(in string, o options) string {
	var sb strings.Builder
	o.checkChars = max(o.checkChars, -1)
	process(bufio.NewReader(strings.NewReader(in)), &sb, o)
	return sb.String()
}

func TestCompareKey(t *testing.T) {
	cases := []struct {
		line string
		o    options
		want string
	}{
		{"a  b c", options{skipFields: 1, checkChars: -1}, "  b c"},
		{"abcdef", options{skipChars: 2, checkChars: 2}, "cd"},
		{"AbC", options{ignoreCase: true, checkChars: -1}, "ABC"},
		{"héllo", options{skipChars: 1, checkChars: 2}, "él"},
	}
	for _, c := range cases {
		if got := compareKey(c.line, c.o); got != c.want {
			t.Errorf("%q: got %q want %q", c.line, got, c.want)
		}
	}
}

func TestProcess(t *testing.T) {
	in := "a\na\nb\nc\nc\nc\n"
	if got := run(in, options{checkChars: -1}); got != "a\nb\nc\n" {
		t.Errorf("plain: %q", got)
	}
	if got := run(in, options{count: true, checkChars: -1}); got != "      2 a\n      1 b\n      3 c\n" {
		t.Errorf("count: %q", got)
	}
	if got := run(in, options{repeated: true, checkChars: -1}); got != "a\nc\n" {
		t.Errorf("-d: %q", got)
	}
	if got := run(in, options{unique: true, checkChars: -1}); got != "b\n" {
		t.Errorf("-u: %q", got)
	}
	if got := run("x\r\nx", options{checkChars: -1}); got != "x\r\n" {
		t.Errorf("crlf: %q", got)
	}
}
