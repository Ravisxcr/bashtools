package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("stat")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestModeString(t *testing.T) {
	cases := map[fs.FileMode]string{
		0o644:                    "-rw-r--r--",
		0o666:                    "-rw-rw-rw-",
		fs.ModeDir | 0o777:       "drwxrwxrwx",
		fs.ModeSymlink | 0o777:   "lrwxrwxrwx",
		fs.ModeNamedPipe | 0o600: "prw-------",
		0o444:                    "-r--r--r--",
	}
	for m, want := range cases {
		if got := modeString(m); got != want {
			t.Errorf("modeString(%v) = %q, want %q", m, got, want)
		}
	}
}

func TestUnescape(t *testing.T) {
	cases := map[string]string{`\n`: "\n", `\t`: "\t", `\\`: `\`, `\x41`: "A", `\101`: "A", `\q`: `\q`, `\`: `\`, `\0`: "\x00"}
	for in, want := range cases {
		if _, got := unescape(in); got != want {
			t.Errorf("unescape(%q) = %q, want %q", in, got, want)
		}
	}
	if n, _ := unescape(`\x41rest`); n != 4 {
		t.Errorf("consumed %d", n)
	}
}

func TestBlocksAndAttrs(t *testing.T) {
	for size, want := range map[int64]int64{0: 0, 1: 8, 4096: 8, 4097: 16} {
		if got := blocks(size); got != want {
			t.Errorf("blocks(%d) = %d", size, got)
		}
	}
	if got := attrNames(attrReadonly | attrArchive); got != "READONLY,ARCHIVE" {
		t.Errorf("attrNames = %q", got)
	}
	if got := attrNames(0); got != "NORMAL" {
		t.Errorf("attrNames(0) = %q", got)
	}
}

func TestDefaultOutput(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f.txt", "hello")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "f.txt")
	if r.Code != 0 {
		t.Fatalf("code %d %q", r.Code, r.Stderr)
	}
	for _, re := range []string{
		`(?m)^  File: f\.txt$`,
		`(?m)^  Size: 5\s+Blocks: 8\s+IO Block: 4096\s+regular file$`,
		`(?m)^Device: [0-9a-f]+h/\d+d\tInode: \d+\s+Links: 1$`,
		`(?m)^Access: \(0666/-rw-rw-rw-\)  Uid: \(S-1-[0-9-]+\)  Owner: \(.+\)$`,
		`(?m)^Attrs: .*ARCHIVE`,
		`(?m)^Access: \d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{9} [+-]\d{4}$`,
		`(?m)^Modify: \d{4}-\d\d-\d\d `,
		`(?m)^Change: \d{4}-\d\d-\d\d `,
		`(?m)^ Birth: \d{4}-\d\d-\d\d `,
	} {
		if !regexp.MustCompile(re).MatchString(r.Stdout) {
			t.Errorf("output does not match %s:\n%s", re, r.Stdout)
		}
	}
	os.Mkdir(filepath.Join(dir, "d"), 0o755)
	testutil.WriteFile(t, dir, "empty", "")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "d", "empty")
	if !strings.Contains(r.Stdout, " directory\n") || !strings.Contains(r.Stdout, "regular empty file") ||
		!strings.Contains(r.Stdout, "drwxrwxrwx") {
		t.Errorf("multi: %s", r.Stdout)
	}
}

func TestFormat(t *testing.T) {
	dir := t.TempDir()
	p := testutil.WriteFile(t, dir, "f.txt", "hello world")
	mt := time.Date(2020, 5, 6, 7, 8, 9, 0, time.Local)
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-c", "%n|%s|%F|%a|%A|%Y|%X|%b|%B|%o|%h|%g|%G|%%|%q", "f.txt")
	want := "f.txt|11|regular file|666|-rw-rw-rw-|" + strconv.FormatInt(mt.Unix(), 10) + "|" + strconv.FormatInt(mt.Unix(), 10) + "|8|512|4096|1|0|-|%|?\n"
	if r.Code != 0 || r.Stdout != want {
		t.Errorf("-c: %q\nwant %q", r.Stdout, want)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--format=%y", "f.txt")
	if r.Stdout != mt.Format("2006-01-02 15:04:05.000000000 -0700")+"\n" {
		t.Errorf("%%y: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c%x", "f.txt")
	if !strings.HasPrefix(r.Stdout, "2020-05-06 07:08:09") {
		t.Errorf("%%x: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "%w %W %z %Z", "f.txt")
	f := strings.Fields(r.Stdout)
	if len(f) != 8 || f[0] == "-" {
		t.Errorf("birth/change: %q", r.Stdout)
	}
	if w, _ := strconv.ParseInt(f[3], 10, 64); w == 0 {
		t.Errorf("%%W = %q", f[3])
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "%U %u %i %d %D %f", "f.txt")
	if f := strings.Fields(r.Stdout); len(f) != 6 || !strings.HasPrefix(f[1], "S-1-") {
		t.Errorf("owner etc: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "[%10s][%-6s][%5n]", "f.txt")
	if r.Stdout != "[        11][11    ][f.txt]\n" {
		t.Errorf("width: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "%N", "f.txt")
	if r.Stdout != "'f.txt'\n" {
		t.Errorf("%%N: %q", r.Stdout)
	}
	// --printf: escapes, no newline
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--printf=%s\\t%n\\n", "f.txt", "f.txt")
	if r.Stdout != "11\tf.txt\n11\tf.txt\n" {
		t.Errorf("--printf: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--printf", "%s", "f.txt")
	if r.Stdout != "11" {
		t.Errorf("--printf no newline: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", `%s\n`, "f.txt")
	if r.Stdout != "11\\n\n" {
		t.Errorf("-c keeps backslashes: %q", r.Stdout)
	}
}

func TestTerse(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f.txt", "abc")
	for _, a := range []string{"-t", "--terse"} {
		r := bin.Run(t, testutil.Opts{Dir: dir}, a, "f.txt")
		f := strings.Fields(r.Stdout)
		if r.Code != 0 || len(f) != 16 || f[0] != "f.txt" || f[1] != "3" || f[2] != "8" {
			t.Errorf("%s: %q", a, r.Stdout)
		}
	}
}

func TestSymlinkAndDereference(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "target.txt", "12345")
	if err := os.Symlink("target.txt", filepath.Join(dir, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-c", "%F|%N", "link")
	if r.Stdout != "symbolic link|'link' -> 'target.txt'\n" {
		t.Errorf("lstat: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "link")
	if !strings.Contains(r.Stdout, "File: link -> target.txt") || !strings.Contains(r.Stdout, "symbolic link") {
		t.Errorf("default symlink: %s", r.Stdout)
	}
	for _, a := range []string{"-L", "--dereference"} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, a, "-c", "%F|%s", "link")
		if r.Stdout != "regular file|5\n" {
			t.Errorf("%s: %q", a, r.Stdout)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", "")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-c", "%n", "missing", "f")
	if r.Code != 1 || r.Stderr != "stat: cannot stat 'missing': No such file or directory\n" || r.Stdout != "f\n" {
		t.Errorf("missing: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{nil, "missing operand"},
		{[]string{"-x", "f"}, "invalid option -- 'x'"},
		{[]string{"--bogus", "f"}, "unrecognized option '--bogus'"},
		{[]string{"-c"}, "option requires an argument -- 'c'"},
		{[]string{"--format"}, "option '--format' requires an argument"},
	} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try 'stat --help'") {
			t.Errorf("%q: %d %q", c.args, r.Code, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-f", "f")
	if r.Code != 1 || !strings.Contains(r.Stderr, "not supported") {
		t.Errorf("-f: %d %q", r.Code, r.Stderr)
	}
}

func TestHelpVersionWildcard(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: stat") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "stat (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", r.Code, r.Stdout)
	}
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "")
	testutil.WriteFile(t, dir, "b.txt", "")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "%n", "*.txt")
	if r.Stdout != "a.txt\nb.txt\n" {
		t.Errorf("wildcard: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "%n", "--", "a.txt")
	if r.Stdout != "a.txt\n" {
		t.Errorf("--: %q", r.Stdout)
	}
}
