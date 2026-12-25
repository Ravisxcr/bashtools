package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

const (
	emptySum = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	abcSum   = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	tag      = "SHA256"
	cmdName  = "sha256sum"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild(cmdName)
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestAlgoUnit(t *testing.T) {
	got, err := algo.Sum(strings.NewReader("abc"))
	if err != nil || got != abcSum {
		t.Fatalf("Sum(abc) = %q, %v", got, err)
	}
}

func TestStdinAndFiles(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "abc.txt", "abc")
	testutil.WriteFile(t, dir, "empty", "")

	r := bin.Run(t, testutil.Opts{Stdin: "abc"})
	if r.Code != 0 || r.Stdout != abcSum+"  -\n" {
		t.Errorf("stdin: %q code %d", r.Stdout, r.Code)
	}
	r = bin.Run(t, testutil.Opts{Stdin: ""}, "-")
	if r.Stdout != emptySum+"  -\n" {
		t.Errorf("empty stdin: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "abc.txt", "empty")
	want := abcSum + "  abc.txt\n" + emptySum + "  empty\n"
	if r.Code != 0 || r.Stdout != want {
		t.Errorf("files: %q", r.Stdout)
	}
	for _, args := range [][]string{{"-b", "abc.txt"}, {"--binary", "abc.txt"}, {"-tb", "abc.txt"}} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, args...)
		if r.Stdout != abcSum+" *abc.txt\n" {
			t.Errorf("%q: %q", args, r.Stdout)
		}
	}
	for _, args := range [][]string{{"-t", "abc.txt"}, {"--text", "abc.txt"}, {"-bt", "abc.txt"}} {
		r = bin.Run(t, testutil.Opts{Dir: dir}, args...)
		if r.Stdout != abcSum+"  abc.txt\n" {
			t.Errorf("%q: %q", args, r.Stdout)
		}
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "*.txt")
	if r.Stdout != abcSum+"  abc.txt\n" {
		t.Errorf("wildcard: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--", "abc.txt")
	if r.Stdout != abcSum+"  abc.txt\n" {
		t.Errorf("--: %q", r.Stdout)
	}
}

func TestTagAndZero(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "abc.txt", "abc")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "--tag", "abc.txt")
	if r.Stdout != tag+" (abc.txt) = "+abcSum+"\n" {
		t.Errorf("--tag: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-z", "abc.txt")
	if r.Stdout != abcSum+"  abc.txt\x00" {
		t.Errorf("-z: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--zero", "--tag", "abc.txt")
	if r.Stdout != tag+" (abc.txt) = "+abcSum+"\x00" {
		t.Errorf("--zero --tag: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--tag", "--text", "abc.txt")
	if r.Code != 1 || !strings.Contains(r.Stderr, "--tag does not support --text mode") {
		t.Errorf("--tag --text: %d %q", r.Code, r.Stderr)
	}
}

func TestEscapedNames(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "sub/abc.txt", "abc")
	r := bin.Run(t, testutil.Opts{Dir: dir}, `sub\abc.txt`)
	if r.Stdout != `\`+abcSum+`  sub\\abc.txt`+"\n" {
		t.Errorf("escaped: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-z", `sub\abc.txt`)
	if r.Stdout != abcSum+`  sub\abc.txt`+"\x00" {
		t.Errorf("-z unescaped: %q", r.Stdout)
	}
	// round trip through -c
	full := bin.Run(t, testutil.Opts{Dir: dir}, `sub\abc.txt`)
	testutil.WriteFile(t, dir, "list", full.Stdout)
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "list")
	if r.Code != 0 || r.Stdout != `\sub\\abc.txt: OK`+"\n" {
		t.Errorf("check escaped: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestMissingAndDirectory(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "abc.txt", "abc")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "nope", "abc.txt")
	if r.Code != 1 || r.Stderr != cmdName+": nope: No such file or directory\n" || r.Stdout != abcSum+"  abc.txt\n" {
		t.Errorf("missing: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, ".")
	if r.Code != 1 || !strings.Contains(r.Stderr, "Is a directory") {
		t.Errorf("dir: %d %q", r.Code, r.Stderr)
	}
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "abc.txt", "abc")
	testutil.WriteFile(t, dir, "empty", "")
	testutil.WriteFile(t, dir, "good", abcSum+"  abc.txt\n"+emptySum+" *empty\n")
	testutil.WriteFile(t, dir, "bsd", tag+" (abc.txt) = "+strings.ToUpper(abcSum)+"\r\n")
	testutil.WriteFile(t, dir, "bad", abcSum+"  empty\n"+emptySum+"  empty\n")
	testutil.WriteFile(t, dir, "missing", emptySum+"  gone\n"+abcSum+"  abc.txt\n")
	testutil.WriteFile(t, dir, "allmissing", emptySum+"  gone\n")
	testutil.WriteFile(t, dir, "garbage", "hello\nworld\n")
	testutil.WriteFile(t, dir, "mixed", "# comment\nnot a line\n"+abcSum+"  abc.txt\n")

	run := func(args ...string) testutil.Result { return bin.Run(t, testutil.Opts{Dir: dir}, args...) }

	r := run("-c", "good")
	if r.Code != 0 || r.Stdout != "abc.txt: OK\nempty: OK\n" || r.Stderr != "" {
		t.Errorf("good: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = run("--check", "bsd")
	if r.Code != 0 || r.Stdout != "abc.txt: OK\n" {
		t.Errorf("bsd: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: abcSum + "  abc.txt\n"}, "-c")
	if r.Code != 0 || r.Stdout != "abc.txt: OK\n" {
		t.Errorf("stdin list: %d %q", r.Code, r.Stdout)
	}
	r = run("-c", "bad")
	if r.Code != 1 || r.Stdout != "empty: FAILED\nempty: OK\n" ||
		!strings.Contains(r.Stderr, "WARNING: 1 computed checksum did NOT match") {
		t.Errorf("bad: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = run("-c", "--quiet", "bad")
	if r.Code != 1 || r.Stdout != "empty: FAILED\n" {
		t.Errorf("quiet: %d %q", r.Code, r.Stdout)
	}
	r = run("-c", "--status", "bad")
	if r.Code != 1 || r.Stdout != "" || r.Stderr != "" {
		t.Errorf("status bad: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = run("-c", "--status", "good")
	if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
		t.Errorf("status good: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = run("-c", "missing")
	if r.Code != 1 || r.Stdout != "gone: FAILED open or read\nabc.txt: OK\n" ||
		!strings.Contains(r.Stderr, "gone: No such file or directory") ||
		!strings.Contains(r.Stderr, "WARNING: 1 listed file could not be read") {
		t.Errorf("missing: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = run("-c", "--ignore-missing", "missing")
	if r.Code != 0 || r.Stdout != "abc.txt: OK\n" || r.Stderr != "" {
		t.Errorf("ignore-missing: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = run("-c", "--ignore-missing", "allmissing")
	if r.Code != 1 || !strings.Contains(r.Stderr, "allmissing: no file was verified") {
		t.Errorf("ignore-missing none: %d %q", r.Code, r.Stderr)
	}
	r = run("-c", "garbage")
	if r.Code != 1 || !strings.Contains(r.Stderr, "garbage: no properly formatted checksum lines found") {
		t.Errorf("garbage: %d %q", r.Code, r.Stderr)
	}
	r = run("-c", "mixed")
	if r.Code != 0 || r.Stdout != "abc.txt: OK\n" || !strings.Contains(r.Stderr, "WARNING: 1 line is improperly formatted") {
		t.Errorf("mixed: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = run("-c", "--strict", "mixed")
	if r.Code != 1 {
		t.Errorf("strict: %d", r.Code)
	}
	r = run("-cw", "mixed")
	if !strings.Contains(r.Stderr, "mixed: 2: improperly formatted "+tag+" checksum line") {
		t.Errorf("warn: %q", r.Stderr)
	}
	r = run("-c", "--warn", "mixed")
	if !strings.Contains(r.Stderr, "mixed: 2: improperly formatted") {
		t.Errorf("--warn: %q", r.Stderr)
	}
	r = run("-c", "nolist")
	if r.Code != 1 || !strings.Contains(r.Stderr, "nolist: No such file or directory") {
		t.Errorf("no list: %d %q", r.Code, r.Stderr)
	}
}

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	for i, s := range []string{"one", "two\n", "three\r\n"} {
		os.WriteFile(filepath.Join(dir, string(rune('a'+i))), []byte(s), 0o644)
	}
	r := bin.Run(t, testutil.Opts{Dir: dir}, "a", "b", "c")
	testutil.WriteFile(t, dir, "sums", r.Stdout)
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "sums")
	if r.Code != 0 || r.Stdout != "a: OK\nb: OK\nc: OK\n" {
		t.Errorf("round trip: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "--tag", "a", "b")
	testutil.WriteFile(t, dir, "tags", r.Stdout)
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-c", "tags")
	if r.Code != 0 || r.Stdout != "a: OK\nb: OK\n" {
		t.Errorf("tag round trip: %d %q", r.Code, r.Stdout)
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: "+cmdName) {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != cmdName+" (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", r.Code, r.Stdout)
	}
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{[]string{"-x"}, "invalid option -- 'x'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"--tag=1"}, "doesn't allow an argument"},
		{[]string{"--quiet"}, "the --quiet option is meaningful only when verifying checksums"},
		{[]string{"--status"}, "the --status option is meaningful only"},
		{[]string{"--strict"}, "the --strict option is meaningful only"},
		{[]string{"-w"}, "the --warn option is meaningful only"},
		{[]string{"--ignore-missing"}, "the --ignore-missing option is meaningful only"},
		{[]string{"-c", "--tag"}, "the --tag option is meaningless when verifying checksums"},
		{[]string{"-c", "-b"}, "meaningless when verifying checksums"},
	} {
		r = bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try '"+cmdName+" --help'") {
			t.Errorf("%q: %d %q", c.args, r.Code, r.Stderr)
		}
	}
}
