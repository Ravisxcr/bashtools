package main

import (
	"os"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("rev")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestReverseRunes(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"abc", "cba"},
		{"héllo", "olléh"},
		{"日本語", "語本日"},
		{"a\xffb", "b\xffa"},
		{"a\tb", "b\ta"},
	}
	for _, c := range cases {
		if got := string(reverseRunes([]byte(c.in))); got != c.want {
			t.Errorf("reverseRunes(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "abc\n")
	testutil.WriteFile(t, dir, "b.txt", "xyz\n")
	cases := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"stdin", nil, "abc\ndef\n", "cba\nfed\n"},
		{"utf8", nil, "héllo wörld\n", "dlröw olléh\n"},
		{"no trailing newline", nil, "abc\nde", "cba\ned"},
		{"empty input", nil, "", ""},
		{"empty lines", nil, "\n\nab\n", "\n\nba\n"},
		{"crlf", nil, "ab\r\ncd\r\n", "ba\r\ndc\r\n"},
		{"files", []string{"a.txt", "b.txt"}, "", "cba\nzyx\n"},
		{"glob", []string{"*.txt"}, "", "cba\nzyx\n"},
		{"stdin dash", []string{"-", "a.txt"}, "12\n", "21\ncba\n"},
		{"zero", []string{"-0"}, "ab\x00cd\x00", "ba\x00dc\x00"},
		{"zero long", []string{"--zero"}, "a\nb\x00", "b\na\x00"},
		{"double dash", []string{"--", "a.txt"}, "", "cba\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.stdin}, c.args...)
		if r.Code != 0 || r.Stdout != c.want || r.Stderr != "" {
			t.Errorf("%s: rev %q = %q (code %d, stderr %q), want %q", c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "abc\n")
	for _, c := range []struct{ arg, msg string }{
		{"-x", "invalid option -- 'x'"},
		{"--bogus", "unrecognized option '--bogus'"},
	} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, c.arg)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try 'rev --help'") || r.Stdout != "" {
			t.Errorf("rev %s: code %d, stdout %q, stderr %q", c.arg, r.Code, r.Stdout, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "missing.txt", "a.txt")
	if r.Code != 1 || r.Stdout != "cba\n" || !strings.Contains(r.Stderr, "rev: cannot open missing.txt: No such file or directory") {
		t.Errorf("missing file: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, ".")
	if r.Code != 1 || !strings.Contains(r.Stderr, "Is a directory") {
		t.Errorf("directory: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestHelpVersion(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		r := bin.Run(t, testutil.Opts{}, arg)
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: rev") {
			t.Errorf("%s: code %d, %q", arg, r.Code, r.Stdout)
		}
	}
	for _, arg := range []string{"--version", "-V"} {
		r := bin.Run(t, testutil.Opts{}, arg)
		if r.Code != 0 || r.Stdout != "rev (wintools) 0.1\n" {
			t.Errorf("%s: code %d, %q", arg, r.Code, r.Stdout)
		}
	}
}
