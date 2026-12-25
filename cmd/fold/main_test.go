package main

import (
	"os"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("fold")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestAdjust(t *testing.T) {
	cases := []struct {
		col   int
		c     rune
		bytes bool
		want  int
	}{
		{0, 'a', false, 1},
		{3, '\t', false, 8},
		{8, '\t', false, 16},
		{3, '\t', true, 4},
		{3, '\b', false, 2},
		{0, '\b', false, 0},
		{5, '\r', false, 0},
		{5, '\r', true, 6},
	}
	for _, c := range cases {
		if got := adjust(c.col, c.c, c.bytes); got != c.want {
			t.Errorf("adjust(%d, %q, %v) = %d, want %d", c.col, c.c, c.bytes, got, c.want)
		}
	}
	if w := width([]byte("a\tb"), false); w != 9 {
		t.Errorf("width = %d", w)
	}
}

func TestFoldLine(t *testing.T) {
	cases := []struct {
		in   string
		o    options
		want string
	}{
		{"abcdefgh", options{width: 3}, "abc|def|gh"},
		{"abc", options{width: 3}, "abc"},
		{"", options{width: 3}, ""},
		{"hello world foo", options{width: 5}, "hello| worl|d foo"},
		{"hello world foo", options{width: 5, spaces: true}, "hello| |world| foo"},
		{"ab cd ef", options{width: 6, spaces: true}, "ab cd |ef"},
		{"a\tbcdef", options{width: 10}, "a\tbc|def"},
		{"a\tbcdef", options{width: 4, bytes: true}, "a\tbc|def"},
		{"ééééé", options{width: 2}, "éé|éé|é"},
		{"éé", options{width: 2, bytes: true}, "\xc3\xa9|\xc3\xa9"},
		{"\tx", options{width: 4}, "\t|x"},
	}
	for _, c := range cases {
		if got := string(foldLine([]byte(c.in), c.o, "|")); got != c.want {
			t.Errorf("foldLine(%q, %+v) = %q, want %q", c.in, c.o, got, c.want)
		}
	}
}

func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "abcdef\n")
	testutil.WriteFile(t, dir, "b.txt", "12345\n")
	long := strings.Repeat("x", 85)
	cases := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"default 80", nil, long + "\n", strings.Repeat("x", 80) + "\nxxxxx\n"},
		{"width", []string{"-w", "4"}, "abcdefghij\n", "abcd\nefgh\nij\n"},
		{"width attached", []string{"-w3"}, "abcdef\n", "abc\ndef\n"},
		{"width long", []string{"--width=2"}, "abc\n", "ab\nc\n"},
		{"width long separate", []string{"--width", "2"}, "abc\n", "ab\nc\n"},
		{"obsolete width", []string{"-3"}, "abcdef\n", "abc\ndef\n"},
		{"spaces", []string{"-s", "-w", "10"}, "the quick brown fox\n", "the quick \nbrown fox\n"},
		{"spaces long", []string{"--spaces", "-w6"}, "ab cd ef\n", "ab cd \nef\n"},
		{"spaces cluster", []string{"-sw6"}, "ab cd ef\n", "ab cd \nef\n"},
		{"bytes", []string{"-b", "-w", "2"}, "éa\n", "\xc3\xa9\na\n"},
		{"bytes long", []string{"--bytes", "-w4"}, "a\tbcdef\n", "a\tbc\ndef\n"},
		{"columns utf8", []string{"-w2"}, "日本語\n", "日本\n語\n"},
		{"tab columns", []string{"-w10"}, "a\tbcdef\n", "a\tbc\ndef\n"},
		{"short lines untouched", []string{"-w5"}, "ab\n\ncd\n", "ab\n\ncd\n"},
		{"no trailing newline", []string{"-w2"}, "abcde", "ab\ncd\ne"},
		{"empty input", []string{"-w2"}, "", ""},
		{"crlf", []string{"-w2"}, "abcd\r\nxy\r\n", "ab\r\ncd\r\nxy\r\n"},
		{"crlf bytes", []string{"-b", "-w2"}, "ab\r\n", "ab\r\n"},
		{"files", []string{"-w3", "a.txt", "b.txt"}, "", "abc\ndef\n123\n45\n"},
		{"glob", []string{"-w3", "*.txt"}, "", "abc\ndef\n123\n45\n"},
		{"stdin dash", []string{"-w3", "-", "b.txt"}, "zz\n", "zz\n123\n45\n"},
		{"double dash", []string{"-w3", "--", "a.txt"}, "", "abc\ndef\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.stdin}, c.args...)
		if r.Code != 0 || r.Stdout != c.want || r.Stderr != "" {
			t.Errorf("%s: fold %q = %q (code %d, stderr %q), want %q", c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "abc\n")
	cases := []struct {
		args []string
		msg  string
		hint bool
	}{
		{[]string{"-w", "0"}, "invalid number of columns: '0'", false},
		{[]string{"-w", "x"}, "invalid number of columns: 'x'", false},
		{[]string{"--width=-1"}, "invalid number of columns: '-1'", false},
		{[]string{"-x"}, "invalid option -- 'x'", true},
		{[]string{"--bogus"}, "unrecognized option '--bogus'", true},
		{[]string{"-w"}, "option requires an argument -- 'w'", true},
		{[]string{"--width"}, "option '--width' requires an argument", true},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || r.Stdout != "" {
			t.Errorf("fold %q: code %d, stdout %q, stderr %q; want %q", c.args, r.Code, r.Stdout, r.Stderr, c.msg)
		}
		if c.hint != strings.Contains(r.Stderr, "Try 'fold --help'") {
			t.Errorf("fold %q: help hint presence wrong: %q", c.args, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "missing.txt", "a.txt")
	if r.Code != 1 || r.Stdout != "abc\n" || !strings.Contains(r.Stderr, "fold: missing.txt: No such file or directory") {
		t.Errorf("missing file: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, ".")
	if r.Code != 1 || !strings.Contains(r.Stderr, "Is a directory") {
		t.Errorf("directory: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: fold") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "fold (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
