package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("less")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// env returns the environment without LESS, so the user's settings cannot
// change the results.
func env(extra ...string) []string {
	var out []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "LESS=") {
			out = append(out, e)
		}
	}
	return append(out, extra...)
}

func TestCatModeFiles(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "a.txt", "alpha\nbeta\n")
	testutil.WriteFile(t, dir, "b.txt", "gamma\x1b[31m red\x1b[0m\r\nno newline")
	o := testutil.Opts{Dir: dir, Env: env()}

	r := bin.Run(t, o, "a.txt", "b.txt")
	if r.Code != 0 || r.Stdout != "alpha\nbeta\ngamma\x1b[31m red\x1b[0m\r\nno newline" {
		t.Errorf("two files: code %d, %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	// Options that change the display have no effect when not on a console.
	r = bin.Run(t, o, "-N", "-S", "-R", "+2", "-p", "beta", "a.txt")
	if r.Code != 0 || r.Stdout != "alpha\nbeta\n" {
		t.Errorf("-N cat mode: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, o, "*.txt")
	if !strings.HasPrefix(r.Stdout, "alpha\nbeta\ngamma") {
		t.Errorf("wildcard: %q", r.Stdout)
	}
	r = bin.Run(t, o, "a.txt", "missing.txt", "b.txt")
	if r.Code != 1 || !strings.Contains(r.Stderr, "less: missing.txt: No such file or directory") ||
		!strings.HasPrefix(r.Stdout, "alpha") || !strings.HasSuffix(r.Stdout, "no newline") {
		t.Errorf("missing file: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, o, ".")
	if r.Code != 1 || !strings.Contains(r.Stderr, "is a directory") {
		t.Errorf("directory: code %d, %q", r.Code, r.Stderr)
	}
}

func TestCatModeStdin(t *testing.T) {
	big := strings.Repeat("0123456789abcdef\n", 20000)
	for _, args := range [][]string{nil, {"-"}, {"-N"}} {
		r := bin.Run(t, testutil.Opts{Stdin: big, Env: env()}, args...)
		if r.Code != 0 || r.Stdout != big {
			t.Errorf("stdin %q: code %d, %d bytes, stderr %q", args, r.Code, len(r.Stdout), r.Stderr)
		}
	}
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", "file\n")
	r := bin.Run(t, testutil.Opts{Dir: dir, Stdin: "in\n", Env: env()}, "f", "-", "f")
	if r.Stdout != "file\nin\nfile\n" {
		t.Errorf("file - file: %q", r.Stdout)
	}
}

// TestPipeIntoLess runs the cat-mode binary at the end of a real pipe, as in
// "type file | less | more".
func TestPipeIntoLess(t *testing.T) {
	cmd := exec.Command(bin.Path)
	cmd.Env = env()
	cmd.Stdin = strings.NewReader("piped\n")
	out, err := cmd.Output()
	if err != nil || string(out) != "piped\n" {
		t.Errorf("pipe: %v %q", err, out)
	}
}

func TestOptions(t *testing.T) {
	o := testutil.Opts{Env: env()}
	r := bin.Run(t, o, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: less") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, o, "-?")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: less") {
		t.Errorf("-?: %d", r.Code)
	}
	r = bin.Run(t, o, "--version")
	if r.Code != 0 || r.Stdout != "less (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", r.Code, r.Stdout)
	}
	bad := []struct {
		args []string
		msg  string
	}{
		{[]string{"-Z"}, "invalid option -- 'Z'"},
		{[]string{"-NZ"}, "invalid option -- 'Z'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"-x"}, "option requires an argument -- 'x'"},
		{[]string{"-x", "abc"}, "invalid number 'abc'"},
		{[]string{"--tabs"}, "requires an argument"},
		{[]string{"+abc"}, "unsupported start command"},
	}
	for _, b := range bad {
		r = bin.Run(t, o, b.args...)
		if r.Code != 2 || !strings.Contains(r.Stderr, b.msg) ||
			!strings.Contains(r.Stderr, "Try 'less --help' for more information.") || r.Stdout != "" {
			t.Errorf("%q: code %d, stdout %q, stderr %q", b.args, r.Code, r.Stdout, r.Stderr)
		}
	}
	// Good options are accepted (cat mode makes them observable as success).
	for _, args := range [][]string{
		{"-NSRiIsFEeKXmMqQ"}, {"-x4"}, {"-x", "4"}, {"--tabs=2"}, {"-pfoo"}, {"--pattern", "foo"},
		{"+G"}, {"+F"}, {"+/x"}, {"+10"}, {"--mouse"}, {"--no-mouse"}, {"--LINE-NUMBERS"},
		{"--chop-long-lines"}, {"--RAW-CONTROL-CHARS"}, {"--quit-if-one-screen"}, {"-#", "8"},
	} {
		r = bin.Run(t, testutil.Opts{Env: env(), Stdin: "x\n"}, args...)
		if r.Code != 0 || r.Stdout != "x\n" {
			t.Errorf("%q: code %d, %q, %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}
	// LESS from the environment is parsed (GNU style: no leading dash).
	r = bin.Run(t, testutil.Opts{Env: env("LESS=FRX"), Stdin: "y\n"})
	if r.Code != 0 || r.Stdout != "y\n" {
		t.Errorf("LESS=FRX: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Env: env("LESS=-Z"), Stdin: "y\n"})
	if r.Code != 2 || !strings.Contains(r.Stderr, "invalid option -- 'Z'") {
		t.Errorf("LESS=-Z: %d %q", r.Code, r.Stderr)
	}
}

func TestParseArgs(t *testing.T) {
	o, start, files := parseArgs([]string{"-NS", "-x4", "+20", "-p", "pat", "--", "-file"})
	if !o.number || !o.chop || o.tabs != 4 || len(files) != 1 || files[0] != "-file" {
		t.Errorf("options %+v files %q", o, files)
	}
	if len(start) != 2 || start[0] != (startCmd{kind: 'n', n: 20}) || start[1].pat != "pat" {
		t.Errorf("start %+v", start)
	}
	o, _, _ = parseArgs([]string{"-i", "-n", "--no-mouse"})
	if o.icase != 1 || o.number || o.mouse {
		t.Errorf("options %+v", o)
	}
	o, _, _ = parseArgs([]string{"-I"})
	if o.icase != 2 || !o.mouse || o.tabs != 8 {
		t.Errorf("options %+v", o)
	}
}
