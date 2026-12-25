package main

import (
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("cut")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestParseList(t *testing.T) {
	M := math.MaxInt
	cases := []struct {
		in   string
		want []rng
	}{
		{"1", []rng{{1, 1}}},
		{"1,3-5,7-", []rng{{1, 1}, {3, 5}, {7, M}}},
		{"-3", []rng{{1, 3}}},
		{"5,1,2", []rng{{1, 2}, {5, 5}}},
		{"2-4,3-6", []rng{{2, 6}}},
		{"3-,1-2", []rng{{1, M}}},
		{"1 3", []rng{{1, 1}, {3, 3}}},
		{"99999999999999999999999", []rng{{M, M}}},
	}
	for _, c := range cases {
		got, err := parseList(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("parseList(%q) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "0", "a", "3-1", "-", "1-x", ",", "0-2"} {
		if _, err := parseList(bad); err == nil {
			t.Errorf("parseList(%q) succeeded", bad)
		}
	}
}

func TestComplement(t *testing.T) {
	M := math.MaxInt
	cases := []struct{ in, want []rng }{
		{[]rng{{2, 3}}, []rng{{1, 1}, {4, M}}},
		{[]rng{{1, 1}, {3, M}}, []rng{{2, 2}}},
		{[]rng{{1, M}}, nil},
	}
	for _, c := range cases {
		if got := complement(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("complement(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestCutLine(t *testing.T) {
	l, _ := parseList("2-3")
	o := options{mode: modeFields, list: l, delim: ":", outDelim: ":"}
	if got, ok := cutLine([]byte("a:b:c:d"), o); !ok || string(got) != "b:c" {
		t.Errorf("fields: %q %v", got, ok)
	}
	if got, ok := cutLine([]byte("nodelim"), o); !ok || string(got) != "nodelim" {
		t.Errorf("no delim: %q %v", got, ok)
	}
	o.onlyDelim = true
	if _, ok := cutLine([]byte("nodelim"), o); ok {
		t.Error("-s printed non-delimited line")
	}
	o = options{mode: modeChars, list: l}
	if got, _ := cutLine([]byte("héllo"), o); string(got) != "él" {
		t.Errorf("chars: %q", got)
	}
	o.mode = modeBytes
	if got, _ := cutLine([]byte("héllo"), o); string(got) != "\xc3\xa9" {
		t.Errorf("bytes: %q", got)
	}
}

func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f.txt", "a\tb\tc\n1\t2\t3\n")
	testutil.WriteFile(t, dir, "g.txt", "x:y:z\nplain\n")
	testutil.WriteFile(t, dir, "crlf.txt", "a,b,c\r\nd,e,f\r\n")
	cases := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"fields default tab", []string{"-f", "2", "f.txt"}, "", "b\n2\n"},
		{"fields attached", []string{"-f1,3", "f.txt"}, "", "a\tc\n1\t3\n"},
		{"fields long", []string{"--fields=2-", "f.txt"}, "", "b\tc\n2\t3\n"},
		{"delimiter", []string{"-d:", "-f2", "g.txt"}, "", "y\nplain\n"},
		{"delimiter long", []string{"--delimiter=:", "-f", "3", "g.txt"}, "", "z\nplain\n"},
		{"only delimited", []string{"-s", "-d", ":", "-f2", "g.txt"}, "", "y\n"},
		{"only delimited long", []string{"--only-delimited", "-d:", "-f2", "g.txt"}, "", "y\n"},
		{"complement fields", []string{"--complement", "-d:", "-f2", "g.txt"}, "", "x:z\nplain\n"},
		{"output delimiter", []string{"-d:", "-f1,3", "--output-delimiter=|", "g.txt"}, "", "x|z\nplain\n"},
		{"output delimiter separate", []string{"-d:", "-f1-", "--output-delimiter", ", ", "g.txt"}, "", "x, y, z\nplain\n"},
		{"bytes", []string{"-b", "1-3", "-"}, "abcdef\n", "abc\n"},
		{"bytes long", []string{"--bytes=2,4-"}, "abcdef\n", "bdef\n"},
		{"bytes open start", []string{"-b-2"}, "abcdef\n", "ab\n"},
		{"bytes complement", []string{"-b2-3", "--complement"}, "abcdef\n", "adef\n"},
		{"bytes output delimiter", []string{"-b1-2,4,6-", "--output-delimiter=:"}, "abcdefg\n", "ab:d:fg\n"},
		{"bytes split utf8", []string{"-b1"}, "é\n", "\xc3\n"},
		{"chars utf8", []string{"-c", "2"}, "héllo\n", "é\n"},
		{"chars long", []string{"--characters=1,3"}, "abc\n", "ac\n"},
		{"n ignored", []string{"-n", "-b1"}, "xy\n", "x\n"},
		{"past end", []string{"-f5"}, "a\tb\n", "\n"},
		{"no trailing newline", []string{"-f2", "-d,"}, "a,b", "b\n"},
		{"empty input", []string{"-f1"}, "", ""},
		{"empty line", []string{"-f2"}, "\n", "\n"},
		{"crlf fields", []string{"-d,", "-f3", "crlf.txt"}, "", "c\r\nf\r\n"},
		{"crlf bytes", []string{"-b2-"}, "abc\r\n", "bc\r\n"},
		{"zero terminated", []string{"-z", "-d,", "-f2"}, "a,b\x00c,d\x00", "b\x00d\x00"},
		{"stdin dash twice", []string{"-f1", "-", "f.txt"}, "q\n", "q\na\n1\n"},
		{"glob", []string{"-f1", "*.txt"}, "", "a,b,c\r\nd,e,f\r\na\n1\nx:y:z\nplain\n"},
		{"double dash", []string{"-f1", "--", "f.txt"}, "", "a\n1\n"},
		{"cluster", []string{"-sd:", "-f1"}, "a:b\nc\n", "a\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: c.stdin}, c.args...)
		if r.Code != 0 || r.Stdout != c.want || r.Stderr != "" {
			t.Errorf("%s: cut %q = %q (code %d, stderr %q), want %q", c.name, c.args, r.Stdout, r.Code, r.Stderr, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f.txt", "a\tb\n")
	cases := []struct {
		args []string
		msg  string
		code int
	}{
		{nil, "you must specify a list of bytes, characters, or fields", 1},
		{[]string{"-b1", "-f1"}, "only one type of list may be specified", 1},
		{[]string{"-f0"}, "numbered from 1", 1},
		{[]string{"-f3-1"}, "invalid decreasing range", 1},
		{[]string{"-fx"}, "invalid byte, character or field list", 1},
		{[]string{"-d", "ab", "-f1"}, "the delimiter must be a single character", 1},
		{[]string{"-d:", "-b1"}, "an input delimiter may be specified only when operating on fields", 1},
		{[]string{"-s", "-c1"}, "suppressing non-delimited lines", 1},
		{[]string{"-x"}, "invalid option -- 'x'", 1},
		{[]string{"--bogus"}, "unrecognized option '--bogus'", 1},
		{[]string{"-f"}, "option requires an argument -- 'f'", 1},
		{[]string{"--fields"}, "option '--fields' requires an argument", 1},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != c.code || !strings.Contains(r.Stderr, c.msg) || r.Stdout != "" {
			t.Errorf("cut %q: code %d, stdout %q, stderr %q; want %q", c.args, r.Code, r.Stdout, r.Stderr, c.msg)
		}
		if c.code == 1 && !strings.Contains(r.Stderr, "Try 'cut --help'") {
			t.Errorf("cut %q: missing help hint: %q", c.args, r.Stderr)
		}
	}

	r := bin.Run(t, testutil.Opts{Dir: dir}, "-f1", "missing.txt", "f.txt")
	if r.Code != 1 || r.Stdout != "a\n" || !strings.Contains(r.Stderr, "cut: missing.txt: No such file or directory") {
		t.Errorf("missing file: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-f1", ".")
	if r.Code != 1 || !strings.Contains(r.Stderr, "Is a directory") {
		t.Errorf("directory: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: cut") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "cut (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
