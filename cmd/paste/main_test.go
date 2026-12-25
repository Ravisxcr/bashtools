package main

import (
	"bufio"
	"os"
	"reflect"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("paste")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestParseDelims(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", []string{""}},
		{",", []string{","}},
		{",;", []string{",", ";"}},
		{`\n\t\\\0`, []string{"\n", "\t", "\\", ""}},
		{`\x`, []string{"x"}},
		{`a\r`, []string{"a", "\r"}},
	}
	for _, c := range cases {
		got, err := parseDelims(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("parseDelims(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := parseDelims(`a\`); err == nil {
		t.Error("trailing backslash accepted")
	}
}

func TestPasteHelpers(t *testing.T) {
	rd := func(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }
	var sb strings.Builder
	w := bufio.NewWriter(&sb)
	pasteParallel(w, []*bufio.Reader{rd("a\nb\n"), rd("1\r\n")}, []string{","}, '\n')
	w.Flush()
	if sb.String() != "a,1\nb,\n" {
		t.Errorf("parallel: %q", sb.String())
	}
	sb.Reset()
	pasteSerial(w, []*bufio.Reader{rd("a\nb\nc"), rd("")}, []string{",", ";"}, '\n')
	w.Flush()
	if sb.String() != "a,b;c\n\n" {
		t.Errorf("serial: %q", sb.String())
	}
}

func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "1\n2\n3\n")
	testutil.WriteFile(t, dir, "b.txt", "x\ny\n")
	testutil.WriteFile(t, dir, "c.txt", "p\r\nq\r\n")
	testutil.WriteFile(t, dir, "e.txt", "")
	cases := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"parallel", []string{"a.txt", "b.txt"}, "", "1\tx\n2\ty\n3\t\n"},
		{"shorter first", []string{"b.txt", "a.txt"}, "", "x\t1\ny\t2\n\t3\n"},
		{"glob", []string{"[ab].txt"}, "", "1\tx\n2\ty\n3\t\n"},
		{"delimiter", []string{"-d,", "a.txt", "b.txt"}, "", "1,x\n2,y\n3,\n"},
		{"delimiter cycle", []string{"-d", ",;", "a.txt", "a.txt", "a.txt", "a.txt"}, "", "1,1;1,1\n2,2;2,2\n3,3;3,3\n"},
		{"delimiter long", []string{"--delimiters=:", "a.txt", "b.txt"}, "", "1:x\n2:y\n3:\n"},
		{"delimiter long separate", []string{"--delimiters", "|", "a.txt", "b.txt"}, "", "1|x\n2|y\n3|\n"},
		{"delimiter empty", []string{"-d", "", "a.txt", "b.txt"}, "", "1x\n2y\n3\n"},
		{"delimiter backslash0", []string{"-d", `\0`, "a.txt", "b.txt"}, "", "1x\n2y\n3\n"},
		{"delimiter newline", []string{"-d", `\n`, "b.txt", "b.txt"}, "", "x\nx\ny\ny\n"},
		{"serial", []string{"-s", "a.txt", "b.txt"}, "", "1\t2\t3\nx\ty\n"},
		{"serial long", []string{"--serial", "-d,", "a.txt"}, "", "1,2,3\n"},
		{"serial cycle", []string{"-sd", `,\t`, "a.txt"}, "", "1,2\t3\n"},
		{"serial empty file", []string{"-s", "e.txt"}, "", "\n"},
		{"parallel empty file", []string{"e.txt", "e.txt"}, "", ""},
		{"stdin columns", []string{"-", "-"}, "a\nb\nc\nd\ne\n", "a\tb\nc\td\ne\t\n"},
		{"stdin columns three", []string{"-d,", "-", "-", "-"}, "1\n2\n3\n4\n", "1,2,3\n4,,\n"},
		{"stdin default", nil, "a\nb\n", "a\nb\n"},
		{"stdin serial", []string{"-s"}, "a\nb\n", "a\tb\n"},
		{"stdin and file", []string{"a.txt", "-"}, "z\n", "1\tz\n2\t\n3\t\n"},
		{"no trailing newline", []string{"-", "b.txt"}, "a\nb", "a\tx\nb\ty\n"},
		{"empty input", nil, "", ""},
		{"crlf", []string{"c.txt", "b.txt"}, "", "p\tx\nq\ty\n"},
		{"crlf serial", []string{"-s", "c.txt"}, "", "p\tq\n"},
		{"zero terminated", []string{"-z", "-d,", "-", "-"}, "a\x00b\x00", "a,b\x00"},
		{"zero long", []string{"--zero-terminated", "-s"}, "a\nb\x00c\x00", "a\nb\tc\x00"},
		{"double dash", []string{"--", "b.txt"}, "", "x\ny\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.stdin}, c.args...)
		if r.Code != 0 || r.Stdout != c.want || r.Stderr != "" {
			t.Errorf("%s: paste %q = %q (code %d, stderr %q), want %q", c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "1\n")
	cases := []struct {
		args []string
		msg  string
		hint bool
	}{
		{[]string{"a.txt", "missing.txt"}, "paste: missing.txt: No such file or directory", false},
		{[]string{"."}, "paste: .: Is a directory", false},
		{[]string{"-d", `a\`, "a.txt"}, "unescaped backslash", false},
		{[]string{"-x"}, "invalid option -- 'x'", true},
		{[]string{"--bogus"}, "unrecognized option '--bogus'", true},
		{[]string{"-d"}, "option requires an argument -- 'd'", true},
		{[]string{"--delimiters"}, "option '--delimiters' requires an argument", true},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || r.Stdout != "" {
			t.Errorf("paste %q: code %d, stdout %q, stderr %q; want %q", c.args, r.Code, r.Stdout, r.Stderr, c.msg)
		}
		if c.hint != strings.Contains(r.Stderr, "Try 'paste --help'") {
			t.Errorf("paste %q: help hint presence wrong: %q", c.args, r.Stderr)
		}
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: paste") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "paste (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
