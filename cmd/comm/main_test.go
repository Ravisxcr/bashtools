package main

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("comm")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		ic   bool
		want int
	}{
		{"a", "b", false, -1},
		{"b", "a", false, 1},
		{"a", "a", false, 0},
		{"A", "a", false, -1},
		{"A", "a", true, 0},
		{"ab", "A", true, 1},
		{"a", "AB", true, -1},
		{"[", "a", true, 1}, // '[' > 'A' once case is folded to upper
	}
	for _, c := range cases {
		if got := compare([]byte(c.a), []byte(c.b), c.ic); got != c.want {
			t.Errorf("compare(%q, %q, %v) = %d, want %d", c.a, c.b, c.ic, got, c.want)
		}
	}
}

func TestCommFunc(t *testing.T) {
	var sb strings.Builder
	w := bufio.NewWriter(&sb)
	rd := func(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }
	o := options{delim: "|", eol: '\n', check: checkOff}
	comm(w, [2]*bufio.Reader{rd("a\nc\n"), rd("b\nc\n")}, o, func(string) {})
	w.Flush()
	if want := "a\n|b\n||c\n"; sb.String() != want {
		t.Errorf("comm = %q, want %q", sb.String(), want)
	}
}

func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "apple\nbanana\ncherry\n")
	testutil.WriteFile(t, dir, "b.txt", "banana\ncherry\ndate\n")
	testutil.WriteFile(t, dir, "crlf.txt", "banana\r\ndate\r\n")
	testutil.WriteFile(t, dir, "up.txt", "APPLE\nBANANA\n")
	testutil.WriteFile(t, dir, "empty.txt", "")
	testutil.WriteFile(t, dir, "z.txt", "banana\x00cherry\x00")
	cases := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"default", []string{"a.txt", "b.txt"}, "", "apple\n\t\tbanana\n\t\tcherry\n\tdate\n"},
		{"suppress 1", []string{"-1", "a.txt", "b.txt"}, "", "\tbanana\n\tcherry\ndate\n"},
		{"suppress 2", []string{"-2", "a.txt", "b.txt"}, "", "apple\n\tbanana\n\tcherry\n"},
		{"suppress 3", []string{"-3", "a.txt", "b.txt"}, "", "apple\n\tdate\n"},
		{"common only", []string{"-12", "a.txt", "b.txt"}, "", "banana\ncherry\n"},
		{"unique 1", []string{"-23", "a.txt", "b.txt"}, "", "apple\n"},
		{"unique 2", []string{"-1", "-3", "a.txt", "b.txt"}, "", "date\n"},
		{"all suppressed", []string{"-123", "a.txt", "b.txt"}, "", ""},
		{"output delimiter", []string{"--output-delimiter=|", "a.txt", "b.txt"}, "", "apple\n||banana\n||cherry\n|date\n"},
		{"output delimiter separate", []string{"--output-delimiter", "::", "-1", "a.txt", "b.txt"}, "", "::banana\n::cherry\ndate\n"},
		{"output delimiter empty", []string{"--output-delimiter=", "a.txt", "b.txt"}, "", "apple\nbanana\ncherry\ndate\n"},
		{"total", []string{"--total", "a.txt", "b.txt"}, "", "apple\n\t\tbanana\n\t\tcherry\n\tdate\n1\t1\t2\ttotal\n"},
		{"total suppressed", []string{"--total", "-123", "a.txt", "b.txt"}, "", "1\t1\t2\ttotal\n"},
		{"ignore case", []string{"-i", "a.txt", "up.txt"}, "", "\t\tapple\n\t\tbanana\ncherry\n"},
		{"ignore case long", []string{"--ignore-case", "-12", "up.txt", "a.txt"}, "", "APPLE\nBANANA\n"},
		{"case sensitive", []string{"-12", "a.txt", "up.txt"}, "", ""},
		{"stdin first", []string{"-12", "-", "b.txt"}, "cherry\nzebra\n", "cherry\n"},
		{"stdin second", []string{"-3", "a.txt", "-"}, "banana\n", "apple\ncherry\n"},
		{"no trailing newline", []string{"-12", "-", "b.txt"}, "banana\ncherry", "banana\ncherry\n"},
		{"empty input", []string{"-", "b.txt"}, "", "\tbanana\n\tcherry\n\tdate\n"},
		{"both empty", []string{"empty.txt", "empty.txt"}, "", ""},
		{"crlf", []string{"-12", "crlf.txt", "b.txt"}, "", "banana\ndate\n"},
		{"zero terminated", []string{"-z", "-12", "-", "z.txt"}, "banana\x00", "banana\x00"},
		{"nocheck order", []string{"--nocheck-order", "-", "b.txt"}, "zz\naa\n", "\tbanana\n\tcherry\n\tdate\nzz\naa\n"},
		{"double dash", []string{"-12", "--", "a.txt", "b.txt"}, "", "banana\ncherry\n"},
		{"glob", []string{"-12", "[a].txt", "b.txt"}, "", "banana\ncherry\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.stdin}, c.args...)
		if r.Code != 0 || r.Stdout != c.want || r.Stderr != "" {
			t.Errorf("%s: comm %q = %q (code %d, stderr %q), want %q", c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want)
		}
	}
}

func TestOrderCheck(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "b.txt", "a\nb\n")
	// Default: warn once, keep going, exit 1.
	r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: "c\nb\nd\n"}, "-", "b.txt")
	if r.Code != 1 || r.Stdout != "\ta\n\tb\nc\nb\nd\n" ||
		strings.Count(r.Stderr, "comm: file 1 is not in sorted order") != 1 ||
		!strings.Contains(r.Stderr, "comm: input is not in sorted order") {
		t.Errorf("default check: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	// --check-order: stop at the first problem.
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "b\na\n"}, "--check-order", "b.txt", "-")
	if r.Code != 1 || r.Stdout != "a\n\t\tb\n" || !strings.Contains(r.Stderr, "comm: file 2 is not in sorted order") {
		t.Errorf("--check-order: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "a\n")
	cases := []struct {
		args []string
		msg  string
		hint bool
	}{
		{nil, "missing operand", true},
		{[]string{"a.txt"}, "missing operand after 'a.txt'", true},
		{[]string{"a.txt", "a.txt", "x"}, "extra operand 'x'", true},
		{[]string{"-", "-"}, "both files cannot be standard input", false},
		{[]string{"a.txt", "missing.txt"}, "comm: missing.txt: No such file or directory", false},
		{[]string{".", "a.txt"}, "comm: .: Is a directory", false},
		{[]string{"--output-delimiter=a", "--output-delimiter=b", "a.txt", "a.txt"}, "multiple output delimiters specified", false},
		{[]string{"-4"}, "invalid option -- '4'", true},
		{[]string{"--bogus"}, "unrecognized option '--bogus'", true},
		{[]string{"--output-delimiter"}, "option '--output-delimiter' requires an argument", true},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || r.Stdout != "" {
			t.Errorf("comm %q: code %d, stdout %q, stderr %q; want %q", c.args, r.Code, r.Stdout, r.Stderr, c.msg)
		}
		if c.hint != strings.Contains(r.Stderr, "Try 'comm --help'") {
			t.Errorf("comm %q: help hint presence wrong: %q", c.args, r.Stderr)
		}
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: comm") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "comm (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
