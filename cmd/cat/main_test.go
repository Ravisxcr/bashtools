package main

import (
	"bufio"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("cat")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: cat") || r.Stderr != "" {
		t.Errorf("--help: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	for _, opt := range []string{"-A", "-b", "-e", "-E", "-n", "-s", "-t", "-T", "-u", "-v"} {
		if !strings.Contains(r.Stdout, "  "+opt) {
			t.Errorf("--help does not document %s", opt)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "cat (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestInvalidOptions(t *testing.T) {
	tests := []struct{ arg, msg string }{
		{"-x", "invalid option -- 'x'"},
		{"-nZ", "invalid option -- 'Z'"},
		{"--bogus", "unrecognized option '--bogus'"},
		{"--number=1", "unrecognized option '--number=1'"},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Stdin: "data\n"}, tt.arg)
		if r.Code != 1 || r.Stdout != "" ||
			!strings.Contains(r.Stderr, "cat: "+tt.msg) ||
			!strings.Contains(r.Stderr, "Try 'cat --help' for more information.") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", tt.arg, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestStdin(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"no args", nil, "hello\nworld\n", "hello\nworld\n"},
		{"dash", []string{"-"}, "abc", "abc"},
		{"empty", nil, "", ""},
		{"binary passthrough", nil, "a\x00b\r\n\xff", "a\x00b\r\n\xff"},
		{"dash after --", []string{"--", "-"}, "x\n", "x\n"},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Stdin: tt.stdin}, tt.args...)
		if r.Code != 0 || r.Stdout != tt.want || r.Stderr != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q; want %q", tt.name, r.Code, r.Stdout, r.Stderr, tt.want)
		}
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	a := testutil.WriteFile(t, dir, "a.txt", "A1\nA2\n")
	b := testutil.WriteFile(t, dir, "b.txt", "B1")
	testutil.WriteFile(t, dir, "c.log", "C\n")
	testutil.WriteFile(t, dir, "-dash", "D\n")

	tests := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"single", []string{a}, "", "A1\nA2\n"},
		{"concat no trailing newline", []string{b, a}, "", "B1A1\nA2\n"},
		{"stdin in middle", []string{a, "-", b}, "S\n", "A1\nA2\nS\nB1"},
		{"relative", []string{"a.txt"}, "", "A1\nA2\n"},
		{"wildcard", []string{"*.txt"}, "", "A1\nA2\nB1"},
		{"wildcard question", []string{"?.log"}, "", "C\n"},
		{"dash file after --", []string{"--", "-dash"}, "", "D\n"},
		{"options after files", []string{"a.txt", "-n"}, "", "     1\tA1\n     2\tA2\n"},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: tt.stdin}, tt.args...)
		if r.Code != 0 || r.Stdout != tt.want || r.Stderr != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q; want %q", tt.name, r.Code, r.Stdout, r.Stderr, tt.want)
		}
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	a := testutil.WriteFile(t, dir, "a.txt", "A\n")
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	r := bin.Run(t, testutil.Opts{Dir: dir}, "missing.txt", "a.txt")
	if r.Code != 1 || r.Stdout != "A\n" || r.Stderr != "cat: missing.txt: No such file or directory\n" {
		t.Errorf("missing: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}

	r = bin.Run(t, testutil.Opts{}, sub)
	if r.Code != 1 || r.Stdout != "" || r.Stderr != "cat: "+sub+": Is a directory\n" {
		t.Errorf("dir: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}

	// An unmatched wildcard is passed through literally and reported.
	r = bin.Run(t, testutil.Opts{Dir: dir}, "*.nomatch")
	if r.Code != 1 || !strings.Contains(r.Stderr, "cat: *.nomatch: ") {
		t.Errorf("nomatch glob: code %d, stderr %q", r.Code, r.Stderr)
	}

	// Output from earlier files is flushed before the error message; all
	// files are still processed.
	r = bin.Run(t, testutil.Opts{}, a, filepath.Join(dir, "nope"), a)
	if r.Code != 1 || r.Stdout != "A\nA\n" || strings.Count(r.Stderr, "\n") != 1 {
		t.Errorf("mixed: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestFormattingOptions(t *testing.T) {
	const in = "one\n\n\n\ttab\x01\x7f\xe9\n\nlast"
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"-n"}, "     1\tone\n     2\t\n     3\t\n     4\t\ttab\x01\x7f\xe9\n     5\t\n     6\tlast"},
		{[]string{"--number"}, "     1\tone\n     2\t\n     3\t\n     4\t\ttab\x01\x7f\xe9\n     5\t\n     6\tlast"},
		{[]string{"-b"}, "     1\tone\n\n\n     2\t\ttab\x01\x7f\xe9\n\n     3\tlast"},
		{[]string{"--number-nonblank"}, "     1\tone\n\n\n     2\t\ttab\x01\x7f\xe9\n\n     3\tlast"},
		{[]string{"-bn"}, "     1\tone\n\n\n     2\t\ttab\x01\x7f\xe9\n\n     3\tlast"},
		{[]string{"-n", "-b"}, "     1\tone\n\n\n     2\t\ttab\x01\x7f\xe9\n\n     3\tlast"},
		{[]string{"-s"}, "one\n\n\ttab\x01\x7f\xe9\n\nlast"},
		{[]string{"--squeeze-blank"}, "one\n\n\ttab\x01\x7f\xe9\n\nlast"},
		{[]string{"-sn"}, "     1\tone\n     2\t\n     3\t\ttab\x01\x7f\xe9\n     4\t\n     5\tlast"},
		{[]string{"-E"}, "one$\n$\n$\n\ttab\x01\x7f\xe9$\n$\nlast"},
		{[]string{"--show-ends"}, "one$\n$\n$\n\ttab\x01\x7f\xe9$\n$\nlast"},
		{[]string{"-T"}, "one\n\n\n^Itab\x01\x7f\xe9\n\nlast"},
		{[]string{"--show-tabs"}, "one\n\n\n^Itab\x01\x7f\xe9\n\nlast"},
		{[]string{"-v"}, "one\n\n\n\ttab^A^?M-i\n\nlast"},
		{[]string{"--show-nonprinting"}, "one\n\n\n\ttab^A^?M-i\n\nlast"},
		{[]string{"-e"}, "one$\n$\n$\n\ttab^A^?M-i$\n$\nlast"},
		{[]string{"-t"}, "one\n\n\n^Itab^A^?M-i\n\nlast"},
		{[]string{"-A"}, "one$\n$\n$\n^Itab^A^?M-i$\n$\nlast"},
		{[]string{"--show-all"}, "one$\n$\n$\n^Itab^A^?M-i$\n$\nlast"},
		{[]string{"-vET"}, "one$\n$\n$\n^Itab^A^?M-i$\n$\nlast"},
		{[]string{"-u"}, in},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Stdin: in}, tt.args...)
		if r.Code != 0 || r.Stdout != tt.want || r.Stderr != "" {
			t.Errorf("cat %q: code %d, stderr %q\n got %q\nwant %q", tt.args, r.Code, r.Stderr, r.Stdout, tt.want)
		}
	}
}

func TestCRLF(t *testing.T) {
	const in = "a\r\nb\r\n"
	tests := []struct {
		args []string
		want string
	}{
		{nil, in},
		{[]string{"-E"}, "a\r$\nb\r$\n"},
		{[]string{"-A"}, "a^M$\nb^M$\n"},
		{[]string{"-n"}, "     1\ta\r\n     2\tb\r\n"},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Stdin: in}, tt.args...)
		if r.Code != 0 || r.Stdout != tt.want {
			t.Errorf("cat %q: code %d, got %q, want %q", tt.args, r.Code, r.Stdout, tt.want)
		}
	}
}

func TestNumberingContinuesAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a", "x\ny\n")
	testutil.WriteFile(t, dir, "b", "partial")
	testutil.WriteFile(t, dir, "c", " end\nz\n")
	r := bin.Run(t, testutil.Opts{Dir: dir}, "-n", "a", "b", "c")
	want := "     1\tx\n     2\ty\n     3\tpartial end\n     4\tz\n"
	if r.Code != 0 || r.Stdout != want {
		t.Errorf("got %q, want %q", r.Stdout, want)
	}

	// Squeezing also spans file boundaries.
	testutil.WriteFile(t, dir, "e1", "a\n\n")
	testutil.WriteFile(t, dir, "e2", "\n\nb\n")
	r = bin.Run(t, testutil.Opts{Dir: dir}, "-s", "e1", "e2")
	if r.Code != 0 || r.Stdout != "a\n\nb\n" {
		t.Errorf("-s across files: got %q", r.Stdout)
	}
}

func TestLargeLineNumbers(t *testing.T) {
	in := strings.Repeat("x\n", 1000001)
	r := bin.Run(t, testutil.Opts{Stdin: in}, "-n")
	if r.Code != 0 || !strings.HasSuffix(r.Stdout, "999999\tx\n1000000\tx\n1000001\tx\n") {
		t.Errorf("tail of output: %q", r.Stdout[len(r.Stdout)-60:])
	}
}

func runFormatted(t *testing.T, in string, o options, st *state) string {
	t.Helper()
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	if err := catFormatted(w, strings.NewReader(in), o, st); err != nil {
		t.Fatalf("catFormatted: %v", err)
	}
	w.Flush()
	return buf.String()
}

func TestCatFormatted(t *testing.T) {
	tests := []struct {
		name string
		in   string
		o    options
		want string
	}{
		{"empty", "", options{number: true}, ""},
		{"only newline numbered", "\n", options{number: true}, "     1\t\n"},
		{"only newline nonblank", "\n", options{nonblank: true}, "\n"},
		{"squeeze leading blanks", "\n\n\nx\n", options{squeeze: true}, "\nx\n"},
		{"squeeze keeps single", "a\n\nb\n", options{squeeze: true}, "a\n\nb\n"},
		{"ends no trailing nl", "a", options{ends: true}, "a"},
		{"nonprinting high ctrl", "\x80\x9b\xff", options{nonprinting: true}, "M-^@M-^[M-^?"},
		{"nonprinting keeps tab and lf", "\t\n", options{nonprinting: true}, "\t\n"},
		{"nonprinting off passes bytes", "\x01", options{ends: true}, "\x01"},
		{"utf8 under -v", "é", options{nonprinting: true}, "M-CM-)"},
	}
	for _, tt := range tests {
		got := runFormatted(t, tt.in, tt.o, &state{atLineBeg: true})
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestCatFormattedState(t *testing.T) {
	st := &state{atLineBeg: true}
	o := options{number: true}
	got := runFormatted(t, "a\nb", o, st) + runFormatted(t, "c\nd\n", o, st)
	if want := "     1\ta\n     2\tbc\n     3\td\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if st.lineNo != 3 || !st.atLineBeg {
		t.Errorf("state = %+v", *st)
	}
}

func TestWriteNonPrinting(t *testing.T) {
	tests := []struct {
		c    byte
		want string
	}{
		{0, "^@"}, {1, "^A"}, {9, "^I"}, {10, "^J"}, {27, "^["}, {31, "^_"},
		{' ', " "}, {'A', "A"}, {'~', "~"}, {127, "^?"},
		{128, "M-^@"}, {128 + 'A', "M-A"}, {160, "M- "}, {254, "M-~"}, {255, "M-^?"},
	}
	for _, tt := range tests {
		var buf bytes.Buffer
		w := bufio.NewWriter(&buf)
		writeNonPrinting(w, tt.c)
		w.Flush()
		if buf.String() != tt.want {
			t.Errorf("writeNonPrinting(%d) = %q, want %q", tt.c, buf.String(), tt.want)
		}
	}
}

func TestOptionsPlain(t *testing.T) {
	if !(options{}).plain() {
		t.Error("zero options should be plain")
	}
	for _, o := range []options{{number: true}, {nonblank: true}, {squeeze: true}, {ends: true}, {tabs: true}, {nonprinting: true}} {
		if o.plain() {
			t.Errorf("%+v reported plain", o)
		}
	}
}

func TestReason(t *testing.T) {
	_, err := os.Open(filepath.Join(t.TempDir(), "nope"))
	if got := reason(err); got != "No such file or directory" {
		t.Errorf("reason(not exist) = %q", got)
	}
	pe := &fs.PathError{Op: "read", Path: "x", Err: errors.New("boom")}
	if got := reason(pe); got != "boom" {
		t.Errorf("reason(PathError) = %q", got)
	}
	if got := reason(errors.New("plain")); got != "plain" {
		t.Errorf("reason(plain) = %q", got)
	}
}
