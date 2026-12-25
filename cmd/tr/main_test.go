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
	bin = testutil.MustBuild("tr")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestExpandSet(t *testing.T) {
	cases := []struct {
		in     string
		isSet2 bool
		len1   int
		want   string
	}{
		{"abc", false, 0, "abc"},
		{"a-e", false, 0, "abcde"},
		{"a-cx-z", false, 0, "abcxyz"},
		{`\n\t\\\r`, false, 0, "\n\t\\\r"},
		{`\a\b\f\v`, false, 0, "\a\b\f\v"},
		{`\101\60`, false, 0, "A0"},
		{`\400`, false, 0, " 0"},
		{`\q`, false, 0, "q"},
		{`a\`, false, 0, `a\`},
		{"a-", false, 0, "a-"},
		{"-a", false, 0, "-a"},
		{"[:digit:]", false, 0, "0123456789"},
		{"[:upper:]", false, 0, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"},
		{"[:lower:]", false, 0, "abcdefghijklmnopqrstuvwxyz"},
		{"[:xdigit:]", false, 0, "0123456789ABCDEFabcdef"},
		{"[:blank:]", false, 0, "\t "},
		{"[:space:]", false, 0, "\t\n\v\f\r "},
		{"[:punct:]", false, 0, "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"},
		{"[=a=]", false, 0, "a"},
		{"[x*]", true, 4, "xxxx"},
		{"a[x*]b", true, 5, "axxxb"},
		{"[x*3]", true, 0, "xxx"},
		{"[x*010]", true, 0, "xxxxxxxx"},
		{"[x]", false, 0, "[x]"},
	}
	for _, c := range cases {
		got, err := expandSet(c.in, c.isSet2, c.len1)
		if err != nil || string(got) != c.want {
			t.Errorf("expandSet(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if s, _ := expandSet("[:alpha:]", false, 0); len(s) != 52 {
		t.Errorf("alpha has %d", len(s))
	}
	if s, _ := expandSet("[:alnum:]", false, 0); len(s) != 62 {
		t.Errorf("alnum has %d", len(s))
	}
	if s, _ := expandSet("[:print:]", false, 0); len(s) != 95 {
		t.Errorf("print has %d", len(s))
	}
	if s, _ := expandSet("[:graph:]", false, 0); len(s) != 94 {
		t.Errorf("graph has %d", len(s))
	}
	if s, _ := expandSet("[:cntrl:]", false, 0); len(s) != 33 {
		t.Errorf("cntrl has %d", len(s))
	}
	for _, bad := range []struct {
		in     string
		isSet2 bool
	}{{"z-a", false}, {"[:nope:]", false}, {"[x*]", false}, {"[x*][y*]", true}} {
		if _, err := expandSet(bad.in, bad.isSet2, 3); err == nil {
			t.Errorf("expandSet(%q) succeeded", bad.in)
		}
	}
}

func TestTranslatorRun(t *testing.T) {
	var sb strings.Builder
	w := bufio.NewWriter(&sb)
	tr := translator{mapping: buildMap([]byte("abc"), []byte("x")), squeeze: membership([]byte("x"))}
	tr.run(strings.NewReader("aabbcd"), w)
	w.Flush()
	if sb.String() != "xd" {
		t.Errorf("got %q", sb.String())
	}
	if c := complementSet([]byte("ab")); len(c) != 254 || c[0] != 0 || c[96] != 96 || c[97] != 'c' {
		t.Errorf("complementSet wrong: len %d", len(c))
	}
}

func TestEndToEnd(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"upper", []string{"a-z", "A-Z"}, "Hello, World\n", "HELLO, WORLD\n"},
		{"classes", []string{"[:lower:]", "[:upper:]"}, "abc1\n", "ABC1\n"},
		{"classes reverse", []string{"[:upper:]", "[:lower:]"}, "ABC1\n", "abc1\n"},
		{"pad set2", []string{"abcd", "xy"}, "abcde", "xyyye"},
		{"truncate", []string{"-t", "abcd", "xy"}, "abcde", "xycde"},
		{"truncate long", []string{"--truncate-set1", "abcd", "xy"}, "abcde", "xycde"},
		{"delete", []string{"-d", "aeiou"}, "education\n", "dctn\n"},
		{"delete long", []string{"--delete", "[:digit:]"}, "a1b22c\n", "abc\n"},
		{"delete complement", []string{"-cd", "[:alpha:]\\n"}, "a1 b2!\nc\n", "ab\nc\n"},
		{"delete complement C", []string{"-Cd", "a"}, "banana", "aaa"},
		{"complement translate", []string{"-c", "a-z\\n", "_"}, "ab 12c\n", "ab___c\n"},
		{"complement long", []string{"--complement", "--delete", "0-9"}, "x1y2", "12"},
		{"squeeze", []string{"-s", " "}, "a   b  c\n", "a b c\n"},
		{"squeeze long", []string{"--squeeze-repeats", "a-z"}, "aabbccdd  ee", "abcd  e"},
		{"squeeze translate", []string{"-s", "a-z", "x"}, "abc def", "x x"},
		{"delete squeeze", []string{"-ds", "0-9", " "}, "a1  2 b", "a b"},
		{"newlines to spaces", []string{"\\n", " "}, "a\nb\n", "a b "},
		{"octal", []string{"\\101", "b"}, "AAA", "bbb"},
		{"crlf strip", []string{"-d", "\\r"}, "a\r\nb\r\n", "a\nb\n"},
		{"repeat construct", []string{"a-e", "[x*]"}, "abcdef", "xxxxxf"},
		{"repeat count", []string{"abc", "[x*2]y"}, "abc", "xxy"},
		{"last wins", []string{"aa", "xy"}, "a", "y"},
		{"empty input", []string{"a", "b"}, "", ""},
		{"utf8 passthrough", []string{"a", "b"}, "héllo a", "héllo b"},
		{"double dash", []string{"--", "-a", "+b"}, "a-b", "b+b"},
		{"dash operand", []string{"-", "_"}, "a-b", "a_b"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Stdin: c.stdin}, c.args...)
		if r.Code != 0 || r.Stdout != c.want || r.Stderr != "" {
			t.Errorf("%s: tr %q = %q (code %d, stderr %q), want %q", c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		args []string
		msg  string
		hint bool
	}{
		{nil, "missing operand", true},
		{[]string{"abc"}, "Two strings must be given when translating", true},
		{[]string{"-ds", "a"}, "Two strings must be given when both deleting and squeezing", true},
		{[]string{"-d", "a", "b"}, "Only one string may be given when deleting without squeezing", true},
		{[]string{"a", "b", "c"}, "extra operand 'c'", true},
		{[]string{"-x", "a"}, "invalid option -- 'x'", true},
		{[]string{"--bogus", "a"}, "unrecognized option '--bogus'", true},
		{[]string{"z-a", "x"}, "range-endpoints of 'z-a' are in reverse collating sequence order", false},
		{[]string{"[:foo:]", "x"}, "invalid character class 'foo'", false},
		{[]string{"a", ""}, "string2 must be non-empty", false},
		{[]string{"[a*]", "x"}, "may not appear in string1", false},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Stdin: "abc"}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || r.Stdout != "" {
			t.Errorf("tr %q: code %d, stdout %q, stderr %q; want %q", c.args, r.Code, r.Stdout, r.Stderr, c.msg)
		}
		if c.hint != strings.Contains(r.Stderr, "Try 'tr --help'") {
			t.Errorf("tr %q: help hint presence wrong: %q", c.args, r.Stderr)
		}
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: tr") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "tr (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
