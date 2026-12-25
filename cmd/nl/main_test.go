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
	bin = testutil.MustBuild("nl")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestFormatNum(t *testing.T) {
	cases := []struct {
		n      int64
		format string
		width  int
		want   string
	}{
		{1, "rn", 6, "     1"},
		{1, "ln", 6, "1     "},
		{1, "rz", 6, "000001"},
		{-5, "rz", 4, "-005"},
		{1234567, "rn", 3, "1234567"},
	}
	for _, c := range cases {
		if got := formatNum(c.n, c.format, c.width); got != c.want {
			t.Errorf("formatNum(%d, %s, %d) = %q, want %q", c.n, c.format, c.width, got, c.want)
		}
	}
}

func TestSectionOf(t *testing.T) {
	cases := []struct {
		text  string
		sec   int
		match bool
	}{
		{`\:\:\:`, secHeader, true},
		{`\:\:`, secBody, true},
		{`\:`, secFooter, true},
		{`\:\:\:\:`, 0, false},
		{`\:x`, 0, false},
		{``, 0, false},
		{`abc`, 0, false},
	}
	for _, c := range cases {
		sec, ok := sectionOf(c.text, `\:`)
		if ok != c.match || (ok && sec != c.sec) {
			t.Errorf("sectionOf(%q) = %d, %v", c.text, sec, ok)
		}
	}
}

func TestParseStyle(t *testing.T) {
	for _, v := range []string{"a", "t", "n", "p^x"} {
		if _, err := parseStyle(v); err != nil {
			t.Errorf("parseStyle(%q): %v", v, err)
		}
	}
	for _, v := range []string{"", "x", "p("} {
		if _, err := parseStyle(v); err == nil {
			t.Errorf("parseStyle(%q) succeeded", v)
		}
	}
}

func TestNlLine(t *testing.T) {
	var sb strings.Builder
	w := bufio.NewWriter(&sb)
	o := options{body: style{kind: 'a'}, delim: `\:`, incr: 1, start: 1, blankJoin: 1, format: "rn", sep: "|", width: 2}
	st := &state{num: 1, section: secBody}
	nlLine(w, []byte("x\n"), o, st)
	nlLine(w, []byte("y"), o, st)
	w.Flush()
	if sb.String() != " 1|x\n 2|y\n" || st.num != 3 {
		t.Errorf("got %q, num %d", sb.String(), st.num)
	}
}

func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "one\ntwo\n")
	testutil.WriteFile(t, dir, "b.txt", "three\n")
	pages := "\\:\\:\\:\nhead\n\\:\\:\nbody\n\n\\:\nfoot\n\\:\\:\\:\nhead2\n\\:\\:\nbody2\n"
	cases := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"default", nil, "a\n\nb\n", "     1\ta\n       \n     2\tb\n"},
		{"files continue", []string{"a.txt", "b.txt"}, "", "     1\tone\n     2\ttwo\n     3\tthree\n"},
		{"glob", []string{"*.txt"}, "", "     1\tone\n     2\ttwo\n     3\tthree\n"},
		{"stdin dash", []string{"-", "b.txt"}, "x\n", "     1\tx\n     2\tthree\n"},
		{"body all", []string{"-b", "a"}, "a\n\nb\n", "     1\ta\n     2\t\n     3\tb\n"},
		{"body all attached", []string{"-ba"}, "\n", "     1\t\n"},
		{"body none", []string{"--body-numbering=n"}, "a\n", "       a\n"},
		{"body regex", []string{"-bp^b"}, "a\nb\nab\n", "       a\n     1\tb\n       ab\n"},
		{"format ln", []string{"-n", "ln"}, "a\n", "1     \ta\n"},
		{"format rz", []string{"--number-format=rz"}, "a\n", "000001\ta\n"},
		{"width", []string{"-w", "3"}, "a\n", "  1\ta\n"},
		{"width long", []string{"--number-width=2"}, "a\n", " 1\ta\n"},
		{"separator", []string{"-s", ": "}, "a\n", "     1: a\n"},
		{"separator long", []string{"--number-separator=|", "-w1"}, "a\n\nb\n", "1|a\n  \n2|b\n"},
		{"start", []string{"-v", "10"}, "a\nb\n", "    10\ta\n    11\tb\n"},
		{"start negative", []string{"-v-1", "-w2"}, "a\nb\n", "-1\ta\n 0\tb\n"},
		{"increment", []string{"-i", "5"}, "a\nb\n", "     1\ta\n     6\tb\n"},
		{"increment long", []string{"--line-increment=2", "--starting-line-number=0", "-w1"}, "a\nb\n", "0\ta\n2\tb\n"},
		{"join blank", []string{"-ba", "-l2", "-w1"}, "\n\n\n\na\n", "  \n1\t\n  \n2\t\n3\ta\n"},
		{"cluster", []string{"-pw1", "-s:"}, "a\n", "1:a\n"},
		{"no trailing newline", []string{"-w1"}, "a\nb", "1\ta\n2\tb\n"},
		{"empty input", nil, "", ""},
		{"crlf empty", []string{"-w1"}, "a\r\n\r\nb\r\n", "1\ta\r\n  \r\n2\tb\r\n"},
		{"sections", []string{"-w1"}, pages, "\n  head\n\n1\tbody\n  \n\n  foot\n\n  head2\n\n1\tbody2\n"},
		{"sections hf", []string{"-w1", "-ha", "-fa"}, pages, "\n1\thead\n\n2\tbody\n  \n\n3\tfoot\n\n1\thead2\n\n2\tbody2\n"},
		{"sections no renumber", []string{"-w1", "-p"}, pages, "\n  head\n\n1\tbody\n  \n\n  foot\n\n  head2\n\n2\tbody2\n"},
		{"sections long", []string{"-w1", "--header-numbering=t", "--footer-numbering=t", "--no-renumber"}, pages, "\n1\thead\n\n2\tbody\n  \n\n3\tfoot\n\n4\thead2\n\n5\tbody2\n"},
		{"sections crlf", []string{"-w1"}, "\\:\\:\\:\r\nh\r\n\\:\\:\r\nb\r\n", "\n  h\r\n\n1\tb\r\n"},
		{"delimiter", []string{"-w1", "-d", "@@"}, "@@@@\nx\n\\:\\:\n", "\n1\tx\n2\t\\:\\:\n"},
		{"delimiter one char", []string{"-w1", "--section-delimiter=@"}, "@:\nx\n", "\n  x\n"},
		{"double dash", []string{"-w1", "--", "a.txt"}, "", "1\tone\n2\ttwo\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.stdin}, c.args...)
		if r.Code != 0 || r.Stdout != c.want || r.Stderr != "" {
			t.Errorf("%s: nl %q = %q (code %d, stderr %q), want %q", c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "one\n")
	cases := []struct {
		args []string
		msg  string
		hint bool
	}{
		{[]string{"-b", "x"}, "invalid body numbering style: 'x'", true},
		{[]string{"-h", "x"}, "invalid header numbering style: 'x'", true},
		{[]string{"-f", "x"}, "invalid footer numbering style: 'x'", true},
		{[]string{"-bp("}, "invalid regular expression", false},
		{[]string{"-n", "xx"}, "invalid line numbering format: 'xx'", true},
		{[]string{"-w", "0"}, "invalid line number field width: '0'", false},
		{[]string{"-w", "abc"}, "invalid line number field width: 'abc'", false},
		{[]string{"-i", "x"}, "invalid line number increment: 'x'", false},
		{[]string{"-v", "x"}, "invalid starting line number: 'x'", false},
		{[]string{"-l", "0"}, "invalid line number of blank lines: '0'", false},
		{[]string{"-x"}, "invalid option -- 'x'", true},
		{[]string{"--bogus"}, "unrecognized option '--bogus'", true},
		{[]string{"-w"}, "option requires an argument -- 'w'", true},
		{[]string{"--number-width"}, "option '--number-width' requires an argument", true},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || r.Stdout != "" {
			t.Errorf("nl %q: code %d, stdout %q, stderr %q; want %q", c.args, r.Code, r.Stdout, r.Stderr, c.msg)
		}
		if c.hint != strings.Contains(r.Stderr, "Try 'nl --help'") {
			t.Errorf("nl %q: help hint presence wrong: %q", c.args, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-w1", "missing.txt", "a.txt")
	if r.Code != 1 || r.Stdout != "1\tone\n" || !strings.Contains(r.Stderr, "nl: missing.txt: No such file or directory") {
		t.Errorf("missing file: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, ".")
	if r.Code != 1 || !strings.Contains(r.Stderr, "Is a directory") {
		t.Errorf("directory: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: nl") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "nl (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
