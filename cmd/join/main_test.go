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
	bin = testutil.MustBuild("join")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestParseFormat(t *testing.T) {
	got, err := parseFormat("0,1.2 2.3")
	if want := []spec{{0, 0}, {1, 1}, {2, 2}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("parseFormat = %v, %v; want %v", got, err, want)
	}
	for _, bad := range []string{"", "x", "3.1", "1.0", "1.x", "1"} {
		if _, err := parseFormat(bad); err == nil {
			t.Errorf("parseFormat(%q) succeeded", bad)
		}
	}
}

func TestSplitFields(t *testing.T) {
	cases := []struct {
		line, sep string
		sepSet    bool
		want      []string
	}{
		{"  a  b\tc ", "", false, []string{"a", "b", "c"}},
		{"a,,b", ",", true, []string{"a", "", "b"}},
		{"a b", "", true, []string{"a b"}},
		{"", "", false, []string{}},
	}
	for _, c := range cases {
		got := splitFields(c.line, c.sep, c.sepSet)
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("splitFields(%q, %q) = %q, want %q", c.line, c.sep, got, c.want)
		}
	}
}

func TestCompareKeys(t *testing.T) {
	if compareKeys(false)("a", "A") == 0 {
		t.Error("case-sensitive compare equal")
	}
	if compareKeys(true)("abc", "ABC") != 0 {
		t.Error("case-insensitive compare differs")
	}
	if compareKeys(false)("a", "b") >= 0 {
		t.Error("a !< b")
	}
}

func TestJoinFunc(t *testing.T) {
	var sb strings.Builder
	w := bufio.NewWriter(&sb)
	rd := func(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }
	join(w, rd("1 a\n2 b\n"), rd("1 x\n1 y\n3 z\n"), options{unpaired: [2]bool{true, true}})
	w.Flush()
	if want := "1 a x\n1 a y\n2 b\n3 z\n"; sb.String() != want {
		t.Errorf("join = %q, want %q", sb.String(), want)
	}
}

func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "1 apple red\n2 banana yellow\n4 date brown\n")
	testutil.WriteFile(t, dir, "b.txt", "1 one\n3 three\n4 four\n4 FOUR\n")
	testutil.WriteFile(t, dir, "c.csv", "k1,x,,y\nk2,z\n")
	testutil.WriteFile(t, dir, "d.csv", "k1,10\nk3,30\n")
	testutil.WriteFile(t, dir, "e.txt", "one 1\nthree 3\n")
	testutil.WriteFile(t, dir, "up.txt", "A 1\nB 2\n")
	testutil.WriteFile(t, dir, "low.txt", "a x\nb y\n")
	testutil.WriteFile(t, dir, "crlf.txt", "1 one\r\n4 four\r\n")
	testutil.WriteFile(t, dir, "h1.txt", "id name\n1 ann\n")
	testutil.WriteFile(t, dir, "h2.txt", "id age\n1 30\n")
	testutil.WriteFile(t, dir, "empty.txt", "")
	cases := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"default", []string{"a.txt", "b.txt"}, "", "1 apple red one\n4 date brown four\n4 date brown FOUR\n"},
		{"unpaired 1", []string{"-a", "1", "a.txt", "b.txt"}, "", "1 apple red one\n2 banana yellow\n4 date brown four\n4 date brown FOUR\n"},
		{"unpaired 2", []string{"-a2", "a.txt", "b.txt"}, "", "1 apple red one\n3 three\n4 date brown four\n4 date brown FOUR\n"},
		{"unpaired both", []string{"-a1", "-a", "2", "a.txt", "b.txt"}, "", "1 apple red one\n2 banana yellow\n3 three\n4 date brown four\n4 date brown FOUR\n"},
		{"only unpaired 1", []string{"-v", "1", "a.txt", "b.txt"}, "", "2 banana yellow\n"},
		{"only unpaired 2", []string{"-v2", "a.txt", "b.txt"}, "", "3 three\n"},
		{"only unpaired both", []string{"-v1", "-v2", "a.txt", "b.txt"}, "", "2 banana yellow\n3 three\n"},
		{"format", []string{"-o", "1.2,2.2", "a.txt", "b.txt"}, "", "apple one\ndate four\ndate FOUR\n"},
		{"format zero blank", []string{"-o", "0 2.2 1.3", "a.txt", "b.txt"}, "", "1 one red\n4 four brown\n4 FOUR brown\n"},
		{"format repeated", []string{"-o", "0", "-o", "1.2", "a.txt", "b.txt"}, "", "1 apple\n4 date\n4 date\n"},
		{"format empty fill", []string{"-a1", "-o", "0,2.2", "-e", "NONE", "a.txt", "b.txt"}, "", "1 one\n2 NONE\n4 four\n4 FOUR\n"},
		{"format unpaired 2 key", []string{"-v2", "-o", "0,1.2", "-e-", "a.txt", "b.txt"}, "", "3 -\n"},
		{"format auto", []string{"-a2", "-o", "auto", "-e", "?", "a.txt", "b.txt"}, "", "1 apple red one\n3 ? ? three\n4 date brown four\n4 date brown FOUR\n"},
		{"empty without format", []string{"-a1", "-e", "X", "a.txt", "b.txt"}, "", "1 apple red one\n2 banana yellow\n4 date brown four\n4 date brown FOUR\n"},
		{"field 2", []string{"-2", "2", "a.txt", "e.txt"}, "", "1 apple red one\n"},
		{"fields 1 and 2", []string{"-1", "2", "-2", "1", "e.txt", "b.txt"}, "", "1 one one\n3 three three\n"},
		{"field attached", []string{"-12", "-21", "e.txt", "b.txt"}, "", "1 one one\n3 three three\n"},
		{"join field j", []string{"-j", "1", "a.txt", "b.txt"}, "", "1 apple red one\n4 date brown four\n4 date brown FOUR\n"},
		{"separator", []string{"-t", ",", "c.csv", "d.csv"}, "", "k1,x,,y,10\n"},
		{"separator attached", []string{"-t,", "-a2", "c.csv", "d.csv"}, "", "k1,x,,y,10\nk3,30\n"},
		{"separator format empty", []string{"-t,", "-o", "1.3,2.2", "-e", "E", "c.csv", "d.csv"}, "", ",10\n"},
		{"ignore case", []string{"-i", "up.txt", "low.txt"}, "", "A 1 x\nB 2 y\n"},
		{"ignore case long", []string{"--ignore-case", "up.txt", "low.txt"}, "", "A 1 x\nB 2 y\n"},
		{"case sensitive", []string{"up.txt", "low.txt"}, "", ""},
		{"stdin first", []string{"-", "b.txt"}, "1 x\n3 y\n", "1 x one\n3 y three\n"},
		{"stdin second", []string{"b.txt", "-"}, "4 z\n", "4 four z\n4 FOUR z\n"},
		{"no trailing newline", []string{"-", "b.txt"}, "1 x", "1 x one\n"},
		{"empty input", []string{"-", "b.txt"}, "", ""},
		{"empty file unpaired", []string{"-a2", "empty.txt", "e.txt"}, "", "one 1\nthree 3\n"},
		{"crlf", []string{"crlf.txt", "b.txt"}, "", "1 one one\n4 four four\n4 four FOUR\n"},
		{"header", []string{"--header", "h1.txt", "h2.txt"}, "", "id name age\n1 ann 30\n"},
		{"nocheck order", []string{"--nocheck-order", "e.txt", "e.txt"}, "", "one 1 1\nthree 3 3\n"},
		{"double dash", []string{"--", "e.txt", "e.txt"}, "", "one 1 1\nthree 3 3\n"},
		{"glob", []string{"[h]1.txt", "h2.txt"}, "", "id name age\n1 ann 30\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.stdin}, c.args...)
		if r.Code != 0 || r.Stdout != c.want || r.Stderr != "" {
			t.Errorf("%s: join %q = %q (code %d, stderr %q), want %q", c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "1 a\n")
	cases := []struct {
		args []string
		msg  string
		hint bool
	}{
		{nil, "missing operand", true},
		{[]string{"a.txt"}, "missing operand after 'a.txt'", true},
		{[]string{"a.txt", "a.txt", "x"}, "extra operand 'x'", true},
		{[]string{"-", "-"}, "both files cannot be standard input", false},
		{[]string{"a.txt", "missing.txt"}, "join: missing.txt: No such file or directory", false},
		{[]string{"a.txt", "."}, "join: .: Is a directory", false},
		{[]string{"-1", "0", "a.txt", "a.txt"}, "invalid field number: '0'", false},
		{[]string{"-j", "x", "a.txt", "a.txt"}, "invalid field number: 'x'", false},
		{[]string{"-a", "3", "a.txt", "a.txt"}, "invalid file number: '3'", false},
		{[]string{"-v", "0", "a.txt", "a.txt"}, "invalid file number: '0'", false},
		{[]string{"-o", "3.1", "a.txt", "a.txt"}, "invalid file number in field spec: '3.1'", false},
		{[]string{"-o", "x", "a.txt", "a.txt"}, "invalid field specifier: 'x'", false},
		{[]string{"-o", "auto", "-o", "1.1", "a.txt", "a.txt"}, "conflicting output formats", false},
		{[]string{"-t", "ab", "a.txt", "a.txt"}, "multi-character tab 'ab'", false},
		{[]string{"-t,", "-t;", "a.txt", "a.txt"}, "incompatible tabs", false},
		{[]string{"-x"}, "invalid option -- 'x'", true},
		{[]string{"--bogus"}, "unrecognized option '--bogus'", true},
		{[]string{"-o"}, "option requires an argument -- 'o'", true},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || r.Stdout != "" {
			t.Errorf("join %q: code %d, stdout %q, stderr %q; want %q", c.args, r.Code, r.Stdout, r.Stderr, c.msg)
		}
		if c.hint != strings.Contains(r.Stderr, "Try 'join --help'") {
			t.Errorf("join %q: help hint presence wrong: %q", c.args, r.Stderr)
		}
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: join") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "join (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
