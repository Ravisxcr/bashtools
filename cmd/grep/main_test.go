package main

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("grep")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

const poem = "alpha one\nBeta two\ngamma three\nalphabet four\ndelta five\n"

// grep runs the binary in dir and checks code; returns stdout.
func grep(t *testing.T, dir, stdin string, wantCode int, args ...string) string {
	t.Helper()
	r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: stdin}, args...)
	if r.Code != wantCode {
		t.Fatalf("grep %q: code %d, want %d (stdout %q, stderr %q)", args, r.Code, wantCode, r.Stdout, r.Stderr)
	}
	return r.Stdout
}

func eq(t *testing.T, args []string, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("grep %q:\ngot  %q\nwant %q", args, got, want)
	}
}

func TestExitStatus(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", poem)
	eq(t, nil, grep(t, dir, "", 0, "alpha", "f"), "alpha one\nalphabet four\n")
	eq(t, nil, grep(t, dir, "", 1, "zzz", "f"), "")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "alpha", "missing")
	if r.Code != 2 || !strings.Contains(r.Stderr, "grep: missing: No such file or directory") {
		t.Errorf("missing file: code %d, stderr %q", r.Code, r.Stderr)
	}
	// A match plus an error is still status 2 (without -q).
	r = bin.Run(t, testutil.Opts{Dir: dir}, "alpha", "missing", "f")
	if r.Code != 2 || !strings.Contains(r.Stdout, "f:alpha one") {
		t.Errorf("match+error: code %d, stdout %q", r.Code, r.Stdout)
	}
}

func TestStdin(t *testing.T) {
	eq(t, nil, grep(t, "", poem, 0, "two"), "Beta two\n")
	eq(t, nil, grep(t, "", poem, 0, "two", "-"), "Beta two\n")
	eq(t, nil, grep(t, "", poem, 0, "-H", "two"), "(standard input):Beta two\n")
	eq(t, nil, grep(t, "", poem, 0, "-c", "a"), "5\n")
	// No trailing newline on last line, and CRLF input.
	eq(t, nil, grep(t, "", "x\r\nfoo\r\nlast foo", 0, "foo"), "foo\nlast foo\n")
	eq(t, nil, grep(t, "", "foo\r\n", 0, "-x", "foo"), "foo\n")
}

func TestPatternSelection(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", "a.c\nabc\nfoo bar\nfoobar\nFOO\n(x)\n")
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"a.c", "f"}, "a.c\nabc\n"},
		{[]string{"-F", "a.c", "f"}, "a.c\n"},
		{[]string{"--fixed-strings", "(x)", "f"}, "(x)\n"},
		{[]string{"-E", "^(abc|FOO)$", "f"}, "abc\nFOO\n"},
		{[]string{"-G", "^abc", "f"}, "abc\n"},
		{[]string{"-P", "^abc", "f"}, "abc\n"},
		{[]string{"--extended-regexp", "^abc", "f"}, "abc\n"},
		{[]string{"--basic-regexp", "^abc", "f"}, "abc\n"},
		{[]string{"-i", "foo$", "f"}, "FOO\n"},
		{[]string{"-y", "^foo$", "f"}, "FOO\n"},
		{[]string{"--ignore-case", "^foo$", "f"}, "FOO\n"},
		{[]string{"-w", "foo", "f"}, "foo bar\n"},
		{[]string{"--word-regexp", "bar", "f"}, "foo bar\n"},
		{[]string{"-wi", "foo", "f"}, "foo bar\nFOO\n"},
		{[]string{"-x", "foo", "f"}, ""},
		{[]string{"-x", "foo.*", "f"}, "foo bar\nfoobar\n"},
		{[]string{"--line-regexp", "-i", "foo", "f"}, "FOO\n"},
		{[]string{"-e", "abc", "-e", "FOO", "f"}, "abc\nFOO\n"},
		{[]string{"-eabc", "--regexp=FOO", "f"}, "abc\nFOO\n"},
		{[]string{"--regexp", "abc", "f"}, "abc\n"},
		{[]string{"-e", "abc\nFOO", "f"}, "abc\nFOO\n"},
		{[]string{"-e", "-x-", "f"}, ""}, // pattern starting with '-'
		{[]string{"-e", "", "f"}, "a.c\nabc\nfoo bar\nfoobar\nFOO\n(x)\n"},
		{[]string{"-F", "-x", "-e", "(x)", "-e", "abc", "f"}, "abc\n(x)\n"},
	}
	for _, c := range cases {
		code := 0
		if c.want == "" {
			code = 1
		}
		eq(t, c.args, grep(t, dir, "", code, c.args...), c.want)
	}
}

func TestPatternFile(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", poem)
	testutil.WriteFile(t, dir, "pats", "two\r\nfive\r\n")
	for _, args := range [][]string{{"-f", "pats", "f"}, {"-fpats", "f"}, {"--file=pats", "f"}, {"--file", "pats", "f"}} {
		eq(t, args, grep(t, dir, "", 0, args...), "Beta two\ndelta five\n")
	}
	// -f combined with -e.
	args := []string{"-f", "pats", "-e", "one", "f"}
	eq(t, args, grep(t, dir, "", 0, args...), "alpha one\nBeta two\ndelta five\n")

	r := bin.Run(t, testutil.Opts{Dir: dir}, "-f", "nope", "f")
	if r.Code != 2 || !strings.Contains(r.Stderr, "grep: nope: No such file or directory") {
		t.Errorf("-f missing: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestEmptyPatternFile(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", poem)
	testutil.WriteFile(t, dir, "empty", "")
	eq(t, nil, grep(t, dir, "", 1, "-f", "empty", "f"), "")
}

func TestBlankLinePatternFile(t *testing.T) {
	// One blank line is one empty pattern, which matches every line;
	// only a zero-byte file means "no patterns".
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", "x\ny\n")
	for name, content := range map[string]string{"lf": "\n", "crlf": "\r\n"} {
		testutil.WriteFile(t, dir, name, content)
		eq(t, []string{"-f", name}, grep(t, dir, "", 0, "-f", name, "f"), "x\ny\n")
	}
	testutil.WriteFile(t, dir, "empty", "")
	eq(t, []string{"-v", "-f", "empty"}, grep(t, dir, "", 0, "-v", "-f", "empty", "f"), "x\ny\n")
}

func TestOutputControl(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", poem)
	testutil.WriteFile(t, dir, "g", "nothing here\nalpha again\n")
	testutil.WriteFile(t, dir, "h", "zzz\n")
	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"-c", "alpha", "f"}, 0, "2\n"},
		{[]string{"--count", "alpha", "f", "g", "h"}, 0, "f:2\ng:1\nh:0\n"},
		{[]string{"-c", "-v", "alpha", "f"}, 0, "3\n"},
		{[]string{"-ch", "alpha", "f", "g"}, 0, "2\n1\n"},
		{[]string{"-l", "alpha", "f", "g", "h"}, 0, "f\ng\n"},
		{[]string{"--files-with-matches", "alpha", "h"}, 1, ""},
		{[]string{"-L", "alpha", "f", "g", "h"}, 0, "h\n"},
		{[]string{"--files-without-match", "zzz", "f", "h"}, 0, "f\n"},
		{[]string{"-m", "1", "alpha", "f"}, 0, "alpha one\n"},
		{[]string{"-m1", "a", "f", "g"}, 0, "f:alpha one\ng:alpha again\n"},
		{[]string{"--max-count=2", "-c", "a", "f"}, 0, "2\n"},
		{[]string{"-n", "alpha", "f"}, 0, "1:alpha one\n4:alphabet four\n"},
		{[]string{"--line-number", "-H", "five", "f"}, 0, "f:5:delta five\n"},
		{[]string{"-H", "five", "f"}, 0, "f:delta five\n"},
		{[]string{"--with-filename", "five", "f"}, 0, "f:delta five\n"},
		{[]string{"-h", "alpha", "f", "g"}, 0, "alpha one\nalphabet four\nalpha again\n"},
		{[]string{"--no-filename", "-n", "again", "f", "g"}, 0, "2:alpha again\n"},
		{[]string{"-hH", "five", "f", "g"}, 0, "f:delta five\n"},
		{[]string{"-Hh", "five", "f", "g"}, 0, "delta five\n"},
		{[]string{"-o", "al[a-z]*", "f"}, 0, "alpha\nalphabet\n"},
		{[]string{"--only-matching", "-n", "[a-z]+e\\b", "f"}, 0, "1:one\n3:three\n5:five\n"},
		{[]string{"-o", "a", "f"}, 0, strings.Repeat("a\n", 8)},
		{[]string{"-o", "-i", "beta", "f"}, 0, "Beta\n"},
		{[]string{"-o", "x*", "f"}, 0, ""}, // empty matches are never printed, but lines still match
		{[]string{"-o", "-v", "alpha", "f"}, 0, ""},
		{[]string{"-v", "a", "f"}, 1, ""},
		{[]string{"--invert-match", "alpha", "f"}, 0, "Beta two\ngamma three\ndelta five\n"},
		{[]string{"-vn", "t", "f"}, 0, "1:alpha one\n"},
	}
	for _, c := range cases {
		eq(t, c.args, grep(t, dir, "", c.code, c.args...), c.want)
	}
}

func TestQuiet(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", poem)
	for _, opt := range []string{"-q", "--quiet", "--silent"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, opt, "alpha", "f")
		if r.Code != 0 || r.Stdout != "" {
			t.Errorf("%s match: code %d, stdout %q", opt, r.Code, r.Stdout)
		}
		r = bin.Run(t, testutil.Opts{Dir: dir}, opt, "zzz", "f")
		if r.Code != 1 || r.Stdout != "" {
			t.Errorf("%s no match: code %d, stdout %q", opt, r.Code, r.Stdout)
		}
	}
	// -q exits 0 on a match even if another file had an error.
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-q", "alpha", "missing", "f")
	if r.Code != 0 || r.Stdout != "" {
		t.Errorf("-q error+match: code %d, stdout %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-q", "zzz", "missing", "f")
	if r.Code != 2 {
		t.Errorf("-q error+no match: code %d", r.Code)
	}
	// -q stops at the first match: later missing files are never examined.
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-q", "alpha", "f", "missing")
	if r.Code != 0 || r.Stderr != "" {
		t.Errorf("-q early exit: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestNoMessages(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", poem)
	for _, opt := range []string{"-s", "--no-messages"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, opt, "alpha", "missing", "f")
		if r.Code != 2 || r.Stderr != "" || r.Stdout != "f:alpha one\nf:alphabet four\n" {
			t.Errorf("%s: code %d, stdout %q, stderr %q", opt, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestContext(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 10; i++ {
		sb.WriteString("line" + string(rune('0'+i%10)) + "\n")
	}
	in := strings.Replace(sb.String(), "line3", "MATCH3", 1)
	in = strings.Replace(in, "line8", "MATCH8", 1)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"-A", "1", "MATCH"}, "MATCH3\nline4\n--\nMATCH8\nline9\n"},
		{[]string{"-A1", "-n", "MATCH"}, "3:MATCH3\n4-line4\n--\n8:MATCH8\n9-line9\n"},
		{[]string{"--after-context=1", "MATCH"}, "MATCH3\nline4\n--\nMATCH8\nline9\n"},
		{[]string{"-B", "2", "MATCH"}, "line1\nline2\nMATCH3\n--\nline6\nline7\nMATCH8\n"},
		{[]string{"--before-context", "1", "-n", "MATCH"}, "2-line2\n3:MATCH3\n--\n7-line7\n8:MATCH8\n"},
		{[]string{"-C", "1", "MATCH"}, "line2\nMATCH3\nline4\n--\nline7\nMATCH8\nline9\n"},
		{[]string{"--context=1", "MATCH"}, "line2\nMATCH3\nline4\n--\nline7\nMATCH8\nline9\n"},
		// Overlapping/adjacent context merges into one group without "--".
		{[]string{"-C2", "MATCH"}, "line1\nline2\nMATCH3\nline4\nline5\nline6\nline7\nMATCH8\nline9\nline0\n"},
		{[]string{"-A", "4", "MATCH3"}, "MATCH3\nline4\nline5\nline6\nline7\n"},
		// A match inside trailing context extends it.
		{[]string{"-A", "5", "MATCH"}, "MATCH3\nline4\nline5\nline6\nline7\nMATCH8\nline9\nline0\n"},
		// -c ignores context.
		{[]string{"-c", "-C3", "MATCH"}, "2\n"},
		// Context lines use '-' as filename separator.
		{[]string{"-H", "-B1", "MATCH3"}, "(standard input)-line2\n(standard input):MATCH3\n"},
	}
	for _, c := range cases {
		eq(t, c.args, grep(t, "", in, 0, c.args...), c.want)
	}
}

func TestContextAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a", "x\nhit\ny\n")
	testutil.WriteFile(t, dir, "b", "hit\nz\n")
	args := []string{"-A1", "hit", "a", "b"}
	eq(t, args, grep(t, dir, "", 0, args...), "a:hit\na-y\n--\nb:hit\nb-z\n")
}

func TestMaxCountZero(t *testing.T) {
	args := []string{"-m", "0", "a"}
	eq(t, args, grep(t, "", "a\n", 1, args...), "")
}

func TestMaxCountWithTrailingContext(t *testing.T) {
	args := []string{"-m1", "-A1", "a"}
	eq(t, args, grep(t, "", "a1\nb\na2\n", 0, args...), "a1\nb\n")
}

func TestRecursive(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "top.txt", "needle top\n")
	testutil.WriteFile(t, dir, "sub/a.go", "needle go\n")
	testutil.WriteFile(t, dir, "sub/b.txt", "no\n")
	testutil.WriteFile(t, dir, "sub/deep/c.md", "needle md\n")

	sorted := func(s string) string {
		lines := strings.Split(strings.TrimSuffix(filepath.ToSlash(s), "\n"), "\n")
		sort.Strings(lines)
		return strings.Join(lines, "\n")
	}
	for _, opt := range []string{"-r", "-R", "--recursive", "--dereference-recursive"} {
		out := grep(t, dir, "", 0, opt, "needle")
		if got, want := sorted(out), "sub/a.go:needle go\nsub/deep/c.md:needle md\ntop.txt:needle top"; got != want {
			t.Errorf("%s (no operand):\n%s", opt, got)
		}
	}
	out := grep(t, dir, "", 0, "-r", "needle", "sub")
	if got, want := sorted(out), "sub/a.go:needle go\nsub/deep/c.md:needle md"; got != want {
		t.Errorf("-r sub:\n%s", got)
	}
	out = grep(t, dir, "", 0, "-rl", "needle", ".")
	if got, want := sorted(out), "sub/a.go\nsub/deep/c.md\ntop.txt"; got != want {
		t.Errorf("-rl .:\n%s", got)
	}
	// -h suppresses names even in recursive mode.
	out = grep(t, dir, "", 0, "-rh", "needle", "sub")
	if got := sorted(out); got != "needle go\nneedle md" {
		t.Errorf("-rh:\n%s", got)
	}
	// Recursion into a single file operand still shows filename.
	out = grep(t, dir, "", 0, "-r", "needle", "top.txt")
	if out != "top.txt:needle top\n" {
		t.Errorf("-r file: %q", out)
	}
}

func TestIncludeExclude(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.go", "x\n")
	testutil.WriteFile(t, dir, "b.txt", "x\n")
	testutil.WriteFile(t, dir, "sub/c.go", "x\n")
	testutil.WriteFile(t, dir, "sub/d.md", "x\n")
	list := func(args ...string) string {
		r := bin.Run(t, testutil.Opts{Dir: dir}, append([]string{"-rl"}, args...)...)
		lines := strings.Fields(filepath.ToSlash(r.Stdout))
		sort.Strings(lines)
		return strings.Join(lines, " ")
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"x"}, "a.go b.txt sub/c.go sub/d.md"},
		{[]string{"--include=*.go", "x"}, "a.go sub/c.go"},
		{[]string{"--include", "*.go", "--include=*.md", "x"}, "a.go sub/c.go sub/d.md"},
		{[]string{"--exclude=*.go", "x"}, "b.txt sub/d.md"},
		{[]string{"--exclude", "*.go", "--exclude=*.md", "x"}, "b.txt"},
		{[]string{"--include=*.go", "--exclude=c.*", "x"}, "a.go"},
		{[]string{"--include=*.none", "x"}, ""},
	}
	for _, c := range cases {
		if got := list(c.args...); got != c.want {
			t.Errorf("grep -rl %q = %q, want %q", c.args, got, c.want)
		}
	}
}

func TestDirectoryWithoutRecursive(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "sub/a", "x\n")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "x", "sub")
	if r.Code != 2 || !strings.Contains(r.Stderr, "grep: sub: Is a directory") {
		t.Errorf("dir: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestWildcardOperands(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "hit\n")
	testutil.WriteFile(t, dir, "b.txt", "hit\n")
	testutil.WriteFile(t, dir, "c.log", "hit\n")
	args := []string{"hit", "*.txt"}
	eq(t, args, grep(t, dir, "", 0, args...), "a.txt:hit\nb.txt:hit\n")
	// Unmatched wildcard is passed through literally.
	r := bin.Run(t, testutil.Opts{Dir: dir}, "hit", "*.nope")
	if r.Code != 2 || !strings.Contains(r.Stderr, "*.nope") {
		t.Errorf("unmatched glob: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestDoubleDash(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "-v", "has -v inside\nplain\n")
	args := []string{"--", "-v", "-v"}
	eq(t, args, grep(t, dir, "", 0, args...), "has -v inside\n")
}

func TestUsageErrors(t *testing.T) {
	cases := []struct {
		args []string
		msg  string
	}{
		{nil, "missing pattern"},
		{[]string{"-Z", "x"}, "invalid option -- 'Z'"},
		{[]string{"-iZ", "x"}, "invalid option -- 'Z'"},
		{[]string{"--bogus", "x"}, "unrecognized option '--bogus'"},
		{[]string{"-e"}, "option requires an argument -- 'e'"},
		{[]string{"-A"}, "option requires an argument -- 'A'"},
		{[]string{"--regexp"}, "option requires an argument -- 'regexp'"},
		{[]string{"--include"}, "option requires an argument -- 'include'"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 2 || !strings.Contains(r.Stderr, "grep: "+c.msg) || !strings.Contains(r.Stderr, "Try 'grep --help'") || r.Stdout != "" {
			t.Errorf("grep %q: code %d, stdout %q, stderr %q", c.args, r.Code, r.Stdout, r.Stderr)
		}
	}
	for _, args := range [][]string{{"-m", "x", "p"}, {"-A", "-1", "p"}, {"--context=abc", "p"}, {"-Bz", "p"}} {
		r := bin.Run(t, testutil.Opts{}, args...)
		if r.Code != 2 || !strings.Contains(r.Stderr, "invalid number") {
			t.Errorf("grep %q: code %d, stderr %q", args, r.Code, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{Stdin: "x"}, "(")
	if r.Code != 2 || !strings.Contains(r.Stderr, "grep: missing closing )") {
		t.Errorf("bad regexp: code %d, stderr %q", r.Code, r.Stderr)
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: grep") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || !strings.Contains(r.Stdout, "wintools") {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

// ---- unit tests ----

func TestCompile(t *testing.T) {
	cases := []struct {
		pats    []string
		o       options
		in, out []string
	}{
		{[]string{"a.c"}, options{}, []string{"abc", "xa.cx"}, []string{"ac"}},
		{[]string{"a.c"}, options{fixed: true}, []string{"xa.cx"}, []string{"abc"}},
		{[]string{"foo"}, options{word: true}, []string{"a foo b", "foo"}, []string{"foobar", "a_foo"}},
		{[]string{"foo", "bar"}, options{line: true}, []string{"foo", "bar"}, []string{"foobar", " foo"}},
		{[]string{"a|b"}, options{line: true}, []string{"a", "b"}, []string{"ab"}},
		{[]string{"foo"}, options{icase: true, word: true}, []string{"x FOO y"}, []string{"FOOD"}},
		{[]string{"x", "y"}, options{}, []string{"x", "y"}, []string{"z"}},
		{[]string{"a+"}, options{fixed: true, icase: true}, []string{"A+"}, []string{"aa"}},
	}
	for _, c := range cases {
		re, err := compile(c.pats, c.o)
		if err != nil {
			t.Fatalf("compile(%q, %+v): %v", c.pats, c.o, err)
		}
		for _, s := range c.in {
			if !re.MatchString(s) {
				t.Errorf("compile(%q, %+v) should match %q", c.pats, c.o, s)
			}
		}
		for _, s := range c.out {
			if re.MatchString(s) {
				t.Errorf("compile(%q, %+v) should not match %q", c.pats, c.o, s)
			}
		}
	}
	_, err := compile([]string{"a("}, options{})
	if err == nil || strings.HasPrefix(err.Error(), "error parsing regexp") {
		t.Errorf("compile error = %v", err)
	}
}

func TestMatchAny(t *testing.T) {
	cases := []struct {
		globs []string
		name  string
		want  bool
	}{
		{nil, "a.go", false},
		{[]string{"*.go"}, "a.go", true},
		{[]string{"*.go"}, "a.txt", false},
		{[]string{"*.txt", "a.*"}, "a.go", true},
		{[]string{"?.go"}, "ab.go", false},
		{[]string{"["}, "[", false},
	}
	for _, c := range cases {
		if got := matchAny(c.globs, c.name); got != c.want {
			t.Errorf("matchAny(%q, %q) = %v", c.globs, c.name, got)
		}
	}
}

// search runs searchReader over input with the given options and returns
// the output and the result.
func search(t *testing.T, pat string, o options, showName bool, input string) (string, *result) {
	t.Helper()
	wrote = false
	t.Cleanup(func() { wrote = false })
	re, err := compile([]string{pat}, o)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	r := &result{re: re, o: o, out: bufio.NewWriter(&buf), showName: showName}
	r.searchReader(strings.NewReader(input), "name")
	r.out.Flush()
	return buf.String(), r
}

func TestSearchReader(t *testing.T) {
	in := "one\ntwo\nthree\r\nfour"
	cases := []struct {
		pat      string
		o        options
		show     bool
		want     string
		anyMatch bool
	}{
		{"o", options{maxCount: -1}, false, "one\ntwo\nfour\n", true},
		{"o", options{maxCount: -1, number: true}, true, "name:1:one\nname:2:two\nname:4:four\n", true},
		{"o", options{maxCount: 2}, false, "one\ntwo\n", true},
		{"o", options{maxCount: -1, invert: true}, false, "three\n", true},
		{"o", options{maxCount: -1, count: true}, true, "name:3\n", true},
		{"zz", options{maxCount: -1, count: true}, false, "0\n", false},
		{"o", options{maxCount: -1, listMatch: true}, false, "name\n", true},
		{"zz", options{maxCount: -1, listMatch: true}, false, "", false},
		{"zz", options{maxCount: -1, listNoMatch: true}, false, "name\n", false},
		{"o", options{maxCount: -1, quiet: true}, false, "", true},
		{"[a-z]?o", options{maxCount: -1, only: true}, false, "o\nwo\nfo\n", true},
		{"three", options{maxCount: -1, after: 1, before: 1}, false, "two\nthree\nfour\n", true},
	}
	for _, c := range cases {
		got, r := search(t, c.pat, c.o, c.show, in)
		if got != c.want || r.anyMatch != c.anyMatch || r.hadError {
			t.Errorf("searchReader(%q, %+v) = %q (anyMatch %v, err %v); want %q (anyMatch %v)",
				c.pat, c.o, got, r.anyMatch, r.hadError, c.want, c.anyMatch)
		}
	}
}

func TestSearchReaderSeparatorState(t *testing.T) {
	// With context, a second group after earlier output is preceded by "--".
	o := options{maxCount: -1, after: 1}
	got, _ := search(t, "x", o, false, "x\na\n")
	if got != "x\na\n" || !wrote {
		t.Fatalf("first search = %q, wrote = %v", got, wrote)
	}
	re, _ := compile([]string{"x"}, o)
	var buf bytes.Buffer
	r := &result{re: re, o: o, out: bufio.NewWriter(&buf)}
	r.searchReader(strings.NewReader("x\n"), "second")
	r.out.Flush()
	if buf.String() != "--\nx\n" {
		t.Errorf("second search with wrote=true = %q", buf.String())
	}
}

func TestReason(t *testing.T) {
	_, err := os.Open(filepath.Join(t.TempDir(), "nope"))
	if got := reason(err); got != "No such file or directory" {
		t.Errorf("reason(not exist) = %q", got)
	}
	_, err = os.ReadFile(t.TempDir())
	if got := reason(err); got == "" || strings.Contains(got, "open ") {
		t.Errorf("reason(dir read) = %q", got)
	}
}
