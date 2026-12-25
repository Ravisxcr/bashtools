package main

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("tac")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestMatches(t *testing.T) {
	if got := matches([]byte("a\nb\n"), "\n", nil); !reflect.DeepEqual(got, [][2]int{{1, 2}, {3, 4}}) {
		t.Errorf("plain: %v", got)
	}
	if got := matches([]byte("aXYbXY"), "XY", nil); !reflect.DeepEqual(got, [][2]int{{1, 3}, {4, 6}}) {
		t.Errorf("multi-byte: %v", got)
	}
	re := regexp.MustCompile("[0-9]*")
	if got := matches([]byte("a12b3"), "", re); !reflect.DeepEqual(got, [][2]int{{1, 3}, {4, 5}}) {
		t.Errorf("regex skips empty matches: %v", got)
	}
}

func TestReverse(t *testing.T) {
	join := func(recs [][]byte) string {
		var sb strings.Builder
		for _, r := range recs {
			sb.Write(r)
		}
		return sb.String()
	}
	cases := []struct {
		in     string
		before bool
		want   string
	}{
		{"a\nb\nc\n", false, "c\nb\na\n"},
		{"a\nb\nc", false, "cb\na\n"},
		{"a\nb\nc", true, "\nc\nba"},
		{"\na\nb", true, "\nb\na"},
		{"", false, ""},
		{"\n\n", false, "\n\n"},
	}
	for _, c := range cases {
		d := []byte(c.in)
		if got := join(reverse(d, matches(d, "\n", nil), c.before)); got != c.want {
			t.Errorf("reverse(%q, before=%v) = %q, want %q", c.in, c.before, got, c.want)
		}
	}
}

func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "1\n2\n")
	testutil.WriteFile(t, dir, "b.txt", "3\n4\n")
	cases := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"stdin", nil, "a\nb\nc\n", "c\nb\na\n"},
		{"no trailing newline", nil, "a\nb\nc", "cb\na\n"},
		{"empty input", nil, "", ""},
		{"single line", nil, "only\n", "only\n"},
		{"files each reversed", []string{"a.txt", "b.txt"}, "", "2\n1\n4\n3\n"},
		{"glob", []string{"*.txt"}, "", "2\n1\n4\n3\n"},
		{"stdin dash", []string{"a.txt", "-"}, "x\ny\n", "2\n1\ny\nx\n"},
		{"crlf", nil, "a\r\nb\r\n", "b\r\na\r\n"},
		{"separator", []string{"-s", ","}, "a,b,c,", "c,b,a,"},
		{"separator attached", []string{"-s,"}, "a,b,c", "cb,a,"},
		{"separator long", []string{"--separator=XY"}, "aXYbXY", "bXYaXY"},
		{"separator long space", []string{"--separator", ";"}, "a;b;", "b;a;"},
		{"before", []string{"-b"}, "a\nb\nc", "\nc\nba"},
		{"before long", []string{"--before", "-s", "#"}, "#a#b", "#b#a"},
		{"regex", []string{"-r", "-s", "[0-9]+"}, "a1b22c333", "c333b22a1"},
		{"regex long", []string{"--regex", "--separator=, *"}, "a, b,c,  ", "c,  b,a, "},
		{"regex before cluster", []string{"-brs", "[,;]"}, "a,b;c", ";c,ba"},
		{"double dash", []string{"--", "a.txt"}, "", "2\n1\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.stdin}, c.args...)
		if r.Code != 0 || r.Stdout != c.want || r.Stderr != "" {
			t.Errorf("%s: tac %q = %q (code %d, stderr %q), want %q", c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "1\n2\n")
	cases := []struct {
		args []string
		msg  string
		hint bool
	}{
		{[]string{"-s", ""}, "separator cannot be empty", false},
		{[]string{"-r", "-s", "("}, "invalid regular expression", false},
		{[]string{"-x"}, "invalid option -- 'x'", true},
		{[]string{"--bogus"}, "unrecognized option '--bogus'", true},
		{[]string{"-s"}, "option requires an argument -- 's'", true},
		{[]string{"--separator"}, "option '--separator' requires an argument", true},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || r.Stdout != "" {
			t.Errorf("tac %q: code %d, stdout %q, stderr %q; want %q", c.args, r.Code, r.Stdout, r.Stderr, c.msg)
		}
		if c.hint != strings.Contains(r.Stderr, "Try 'tac --help'") {
			t.Errorf("tac %q: help hint presence wrong: %q", c.args, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "missing.txt", "a.txt")
	if r.Code != 1 || r.Stdout != "2\n1\n" || !strings.Contains(r.Stderr, "tac: missing.txt: No such file or directory") {
		t.Errorf("missing file: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, ".")
	if r.Code != 1 || !strings.Contains(r.Stderr, "Is a directory") {
		t.Errorf("directory: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: tac") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "tac (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
