package main

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"wintools/internal/testutil"
)

var (
	bin    *testutil.Bin
	helper string // this test binary, which acts as a child command
)

// TestMain doubles as the child command for xargs: with XARGS_TEST_HELPER
// set, it prints its arguments as "[a|b|c]" and obeys a few directives:
// exit=N exits with N, barrier=DIR=N waits (up to 5s) until N helpers have
// started (to prove they run in parallel), stdin=1 echoes its stdin.
func TestMain(m *testing.M) {
	if os.Getenv("XARGS_TEST_HELPER") != "" {
		os.Exit(helperMain(os.Args[1:]))
	}
	var err error
	if helper, err = os.Executable(); err != nil {
		panic(err)
	}
	bin = testutil.MustBuild("xargs")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func helperMain(args []string) int {
	os.Stdout.WriteString("[" + strings.Join(args, "|") + "]\n")
	code := 0
	for _, a := range args {
		k, v, _ := strings.Cut(a, "=")
		switch k {
		case "exit":
			code, _ = strconv.Atoi(v)
		case "stdin":
			b, _ := io.ReadAll(os.Stdin)
			os.Stdout.WriteString("stdin:" + string(b) + "\n")
		case "barrier":
			dir, n, _ := strings.Cut(v, "=")
			want, _ := strconv.Atoi(n)
			f, err := os.CreateTemp(dir, "started")
			if err != nil {
				return 99
			}
			f.Close()
			deadline := time.Now().Add(5 * time.Second)
			for {
				entries, _ := os.ReadDir(dir)
				if len(entries) >= want {
					break
				}
				if time.Now().After(deadline) {
					return 98
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
	if code < 0 {
		os.Exit(code) // e.g. -1073741819 = 0xC0000005
	}
	return code
}

func helperEnv(extra ...string) []string {
	return append(append(os.Environ(), "XARGS_TEST_HELPER=1"), extra...)
}

// runH runs xargs with the helper as COMMAND (prefixed to args after opts).
func runH(t *testing.T, stdin string, opts []string, initial ...string) testutil.Result {
	t.Helper()
	args := append(append(append([]string{}, opts...), helper), initial...)
	return bin.Run(t, testutil.Opts{Stdin: stdin, Env: helperEnv()}, args...)
}

func check(t *testing.T, what string, r testutil.Result, code int, stdout string) {
	t.Helper()
	if r.Code != code || r.Stdout != stdout {
		t.Errorf("%s: code %d, stdout %q, stderr %q; want %d %q", what, r.Code, r.Stdout, r.Stderr, code, stdout)
	}
}

func TestDefaultEcho(t *testing.T) {
	for _, tc := range []struct {
		stdin string
		args  []string
		want  string
	}{
		{"a b\nc\n", nil, "a b c\n"},
		{"  a\t\tb  \n\n  c", nil, "a b c\n"},
		{"", nil, "\n"},
		{"", []string{"-r"}, ""},
		{"   \n\n", []string{"--no-run-if-empty"}, ""},
		{"a b c d e", []string{"-n", "2"}, "a b\nc d\ne\n"},
		{"a b c", []string{"-n1"}, "a\nb\nc\n"},
		{"a b c", []string{"--max-args=2"}, "a b\nc\n"},
		{"a b c", []string{"--max-args", "5"}, "a b c\n"},
		{"a\r\nb\r\n", nil, "a b\n"},
	} {
		r := bin.Run(t, testutil.Opts{Stdin: tc.stdin}, tc.args...)
		check(t, strings.Join(tc.args, " ")+" <"+strconv.Quote(tc.stdin), r, 0, tc.want)
	}
}

func TestQuoting(t *testing.T) {
	r := runH(t, `a "b c" 'd e' f\ g h\\i "it's" 'say "hi"' ""`+"\n", nil)
	check(t, "quotes", r, 0, `[a|b c|d e|f g|h\i|it's|say "hi"|]`+"\n")

	r = runH(t, `x"y z"w`, nil)
	check(t, "embedded quotes", r, 0, "[xy zw]\n")

	r = runH(t, "a\\\nb", nil)
	check(t, "escaped newline", r, 0, "[a\nb]\n")

	for _, tc := range []struct{ in, kind string }{
		{`a "b`, "double"}, {`a 'b`, "single"}, {"\"a\nb\"", "double"},
	} {
		r = runH(t, tc.in, nil)
		if r.Code != 1 || !strings.Contains(r.Stderr, "xargs: unmatched "+tc.kind+" quote") {
			t.Errorf("%q: code %d, stderr %q", tc.in, r.Code, r.Stderr)
		}
	}
}

func TestQuoteErrorAfterRuns(t *testing.T) {
	// Complete batches before the error still run.
	r := runH(t, "a b 'c", []string{"-n1"})
	if r.Code != 1 || r.Stdout != "[a]\n[b]\n" || !strings.Contains(r.Stderr, "unmatched single quote") {
		t.Errorf("code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestInitialArgs(t *testing.T) {
	r := runH(t, "x y", nil, "-flag", "a b")
	check(t, "initial args", r, 0, "[-flag|a b|x|y]\n")
	r = runH(t, "", nil, "only")
	check(t, "empty input runs once", r, 0, "[only]\n")
	r = runH(t, "", []string{"-r"}, "only")
	check(t, "-r", r, 0, "")
}

func TestMaxLines(t *testing.T) {
	in := "a b\nc\n\nd e f\ng"
	r := runH(t, in, []string{"-L", "1"})
	check(t, "-L 1", r, 0, "[a|b]\n[c]\n[d|e|f]\n[g]\n")
	r = runH(t, in, []string{"-L2"})
	check(t, "-L2", r, 0, "[a|b|c]\n[d|e|f|g]\n")
	r = runH(t, in, []string{"--max-lines=3"})
	check(t, "--max-lines=3", r, 0, "[a|b|c|d|e|f]\n[g]\n")
	r = runH(t, in, []string{"--max-lines"})
	check(t, "--max-lines", r, 0, "[a|b]\n[c]\n[d|e|f]\n[g]\n")
	r = runH(t, in, []string{"-l"})
	check(t, "-l", r, 0, "[a|b]\n[c]\n[d|e|f]\n[g]\n")
	r = runH(t, in, []string{"-l2"})
	check(t, "-l2", r, 0, "[a|b|c]\n[d|e|f|g]\n")
	// A trailing blank continues the line.
	r = runH(t, "a b \nc\nd", []string{"-L1"})
	check(t, "continuation", r, 0, "[a|b|c]\n[d]\n")
}

func TestReplace(t *testing.T) {
	in := "one\n  two words  \n\nthree\n"
	r := runH(t, in, []string{"-I", "{}"}, "pre-{}-post", "{}", "x")
	check(t, "-I {}", r, 0, "[pre-one-post|one|x]\n[pre-two words  -post|two words  |x]\n[pre-three-post|three|x]\n")
	r = runH(t, "a\nb\n", []string{"-IXX"}, "<XX>")
	check(t, "-IXX", r, 0, "[<a>]\n[<b>]\n")
	r = runH(t, "a\n", []string{"-i"}, "{}{}")
	check(t, "-i", r, 0, "[aa]\n")
	r = runH(t, "a\n", []string{"-i@@"}, "@@")
	check(t, "-i@@", r, 0, "[a]\n")
	r = runH(t, "a\n", []string{"--replace"}, "[{}]")
	check(t, "--replace", r, 0, "[[a]]\n")
	r = runH(t, "a\n", []string{"--replace=%"}, "%")
	check(t, "--replace=%", r, 0, "[a]\n")
	r = runH(t, `"quoted  item" x`+"\n", []string{"-I{}"}, "{}")
	check(t, "-I quoting", r, 0, "[quoted  item x]\n")
	r = runH(t, "", []string{"-I{}"}, "{}")
	check(t, "-I empty input", r, 0, "")
	r = bin.Run(t, testutil.Opts{Stdin: "a\nb\n"}, "-I{}")
	check(t, "-I echo", r, 0, "\n\n")
}

func TestMutuallyExclusive(t *testing.T) {
	r := runH(t, "a b\nc", []string{"-n1", "-L1"})
	if r.Code != 0 || r.Stdout != "[a|b]\n[c]\n" || !strings.Contains(r.Stderr, "mutually exclusive") {
		t.Errorf("-n1 -L1: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	r = runH(t, "a b\nc", []string{"-I{}", "-n1"}, "{}")
	if r.Code != 0 || r.Stdout != "[{}|a]\n[{}|b]\n[{}|c]\n" || !strings.Contains(r.Stderr, "mutually exclusive") {
		t.Errorf("-I -n1: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestNullAndDelimiter(t *testing.T) {
	r := runH(t, "a b\x00c\"d\x00\x00e\n", []string{"-0"})
	check(t, "-0", r, 0, "[a b|c\"d||e\n]\n")
	r = runH(t, "a\x00b\x00", []string{"--null", "-n1"})
	check(t, "--null -n1", r, 0, "[a]\n[b]\n")
	r = runH(t, "a,b c,'d'", []string{"-d,"})
	check(t, "-d,", r, 0, "[a|b c|'d']\n")
	r = runH(t, "x y\nz\n", []string{"-d", `\n`})
	check(t, `-d \n`, r, 0, "[x y|z]\n")
	r = runH(t, "a\tb", []string{`--delimiter=\t`})
	check(t, `--delimiter=\t`, r, 0, "[a|b]\n")
	r = runH(t, "a:b", []string{`-d\x3a`})
	check(t, `-d \x3a`, r, 0, "[a|b]\n")
	r = runH(t, "a:b", []string{`-d\072`})
	check(t, `-d \072`, r, 0, "[a|b]\n")
	r = runH(t, "a\x00b", []string{`-d\0`})
	check(t, `-d \0`, r, 0, "[a|b]\n")
	r = runH(t, "a\nb\n", []string{"-d\\n", "-I{}"}, "<{}>")
	check(t, "-d with -I", r, 0, "[<a>]\n[<b>]\n")
	r = runH(t, "a,b,c", []string{"-d,", "-L2"})
	check(t, "-d with -L", r, 0, "[a|b]\n[c]\n")
	r = bin.Run(t, testutil.Opts{}, "-d", "ab")
	if r.Code != 1 || !strings.Contains(r.Stderr, "invalid input delimiter specification ab") {
		t.Errorf("-d ab: code %d, %q", r.Code, r.Stderr)
	}
}

func TestDelimValue(t *testing.T) {
	good := map[string]byte{",": ',', `\n`: '\n', `\t`: '\t', `\\`: '\\', `\0`: 0, `\x41`: 'A', `\101`: 'A',
		`\a`: '\a', `\b`: '\b', `\f`: '\f', `\r`: '\r', `\v`: '\v', `\`: '\\'}
	for in, want := range good {
		if got, err := delimValue(in); err != nil || got != want {
			t.Errorf("delimValue(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "ab", `\q`, `\x`, `\xZZ`, `\777`, `\x100`} {
		if _, err := delimValue(in); err == nil {
			t.Errorf("delimValue(%q) succeeded", in)
		}
	}
}

func TestEOFString(t *testing.T) {
	in := "a b\nSTOP\nc"
	for _, opts := range [][]string{{"-E", "STOP"}, {"-ESTOP"}, {"-eSTOP"}, {"--eof=STOP"}} {
		r := runH(t, in, opts)
		check(t, strings.Join(opts, " "), r, 0, "[a|b]\n")
	}
	r := runH(t, "a STOP b", []string{"-E", "STOP"})
	check(t, "-E mid-line", r, 0, "[a]\n")
	r = runH(t, in, []string{"-E", "STOP", "-e"})
	check(t, "-e clears", r, 0, "[a|b|STOP|c]\n")
	r = runH(t, "a\x00STOP\x00b", []string{"-0", "-E", "STOP"})
	check(t, "-E ignored with -0", r, 0, "[a|STOP|b]\n")
}

func TestArgFile(t *testing.T) {
	dir := t.TempDir()
	p := testutil.WriteFile(t, dir, "args.txt", "f1 f2\nf3\n")
	r := runH(t, "ignored", []string{"-a", p})
	check(t, "-a", r, 0, "[f1|f2|f3]\n")
	r = runH(t, "", []string{"--arg-file=" + p, "-n2"})
	check(t, "--arg-file", r, 0, "[f1|f2]\n[f3]\n")
	// With -a, the child gets xargs' standard input.
	r = runH(t, "from-stdin", []string{"-a", p, "-n3"}, "stdin=1")
	check(t, "-a child stdin", r, 0, "[stdin=1|f1|f2|f3]\nstdin:from-stdin\n")
	// Without -a, the child's stdin is NUL.
	r = runH(t, "x", nil, "stdin=1")
	check(t, "child stdin NUL", r, 0, "[stdin=1|x]\nstdin:\n")

	r = bin.Run(t, testutil.Opts{}, "-a", filepath.Join(dir, "missing"))
	if r.Code != 1 || !strings.Contains(r.Stderr, "cannot open input file") || !strings.Contains(r.Stderr, "No such file or directory") {
		t.Errorf("missing -a: code %d, %q", r.Code, r.Stderr)
	}
}

func TestVerbose(t *testing.T) {
	r := bin.Run(t, testutil.Opts{Stdin: "a b"}, "-t")
	if r.Code != 0 || r.Stdout != "a b\n" || r.Stderr != "echo a b\n" {
		t.Errorf("-t echo: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	r = runH(t, "a b", []string{"--verbose", "-n1"}, "x")
	if r.Code != 0 || r.Stdout != "[x|a]\n[x|b]\n" || r.Stderr != helper+" x a\n"+helper+" x b\n" {
		t.Errorf("--verbose: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestInteractive(t *testing.T) {
	dir := t.TempDir()
	tty := testutil.WriteFile(t, dir, "tty", "y\nno\nYes\n")
	r := bin.Run(t, testutil.Opts{Stdin: "a b c", Env: helperEnv("WINTOOLS_XARGS_TTY=" + tty)}, "-p", "-n1", helper)
	want := helper + " a ?..." + helper + " b ?..." + helper + " c ?..."
	if r.Code != 0 || r.Stdout != "[a]\n[c]\n" || r.Stderr != want {
		t.Errorf("-p: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Stdin: "a", Env: helperEnv("WINTOOLS_XARGS_TTY=" + tty)}, "--interactive")
	if r.Code != 0 || r.Stdout != "a\n" || r.Stderr != "echo a ?..." {
		t.Errorf("--interactive: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Stdin: "a", Env: helperEnv("WINTOOLS_XARGS_TTY=" + filepath.Join(dir, "none"))}, "-p")
	if r.Code != 1 || !strings.Contains(r.Stderr, "failed to open the console") {
		t.Errorf("-p no tty: code %d, %q", r.Code, r.Stderr)
	}
}

func TestMaxChars(t *testing.T) {
	// "echo" (5) + "a " (2) + "b " (2) = 9 <= 10; adding "c " makes 11.
	r := bin.Run(t, testutil.Opts{Stdin: "a b c d e"}, "-s", "10")
	check(t, "-s 10", r, 0, "a b\nc d\ne\n")
	r = bin.Run(t, testutil.Opts{Stdin: "a b c"}, "--max-chars=7")
	check(t, "--max-chars=7", r, 0, "a\nb\nc\n")
	r = bin.Run(t, testutil.Opts{Stdin: "abcdefgh"}, "-s7")
	if r.Code != 1 || !strings.Contains(r.Stderr, "argument line too long") {
		t.Errorf("item too long: code %d, %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Stdin: "a"}, "-s", "3")
	if r.Code != 1 || !strings.Contains(r.Stderr, "argument line too long") {
		t.Errorf("command too long: code %d, %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Stdin: "a b"}, "-s", "99999")
	if r.Code != 0 || r.Stdout != "a b\n" || !strings.Contains(r.Stderr, "value for -s option should be <= 32767") {
		t.Errorf("-s too big: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	// -x with -n: a group of 3 does not fit in 10 chars.
	r = bin.Run(t, testutil.Opts{Stdin: "a b c d"}, "-x", "-n3", "-s10")
	if r.Code != 1 || !strings.Contains(r.Stderr, "argument list too long") {
		t.Errorf("-x: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Stdin: "a b c d"}, "--exit", "-n2", "-s10")
	check(t, "--exit fits", r, 0, "a b\nc d\n")
	// -I implies -x.
	r = bin.Run(t, testutil.Opts{Stdin: "abcdefgh\n"}, "-I{}", "-s", "12", "echo", "{}")
	if r.Code != 1 || !strings.Contains(r.Stderr, "argument list too long") {
		t.Errorf("-I too long: code %d, %q", r.Code, r.Stderr)
	}
}

func TestDefaultSizeSplits(t *testing.T) {
	// 5000 items of 9 chars (+1) = 50000 chars: needs at least two commands.
	var sb strings.Builder
	for i := 0; i < 5000; i++ {
		sb.WriteString("item" + strconv.Itoa(10000+i) + "\n")
	}
	r := runH(t, sb.String(), nil)
	if r.Code != 0 {
		t.Fatalf("code %d, %q", r.Code, r.Stderr)
	}
	lines := strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n")
	if len(lines) < 2 {
		t.Fatalf("got %d invocations, want >= 2", len(lines))
	}
	total := 0
	for _, l := range lines {
		total += len(strings.Split(strings.Trim(l, "[]"), "|"))
		if len(l) > defaultMaxSize {
			t.Errorf("invocation of %d chars exceeds the limit", len(l))
		}
	}
	if total != 5000 {
		t.Errorf("got %d items, want 5000", total)
	}
}

func TestParallel(t *testing.T) {
	dir := t.TempDir()
	in := "1 2 3"
	r := runH(t, in, []string{"-P", "3", "-n1"}, "barrier="+dir+"=3")
	if r.Code != 0 {
		t.Fatalf("-P 3: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	lines := strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n")
	if len(lines) != 3 {
		t.Errorf("-P 3: %q", r.Stdout)
	}
	dir = t.TempDir()
	r = runH(t, "1 2", []string{"--max-procs=0", "-n1"}, "barrier="+dir+"=2")
	if r.Code != 0 {
		t.Errorf("-P 0: code %d, %q", r.Code, r.Stderr)
	}
	// Exit statuses are still collected.
	r = runH(t, "exit=0 exit=3 exit=0", []string{"-P2", "-n1"})
	if r.Code != 123 {
		t.Errorf("-P2 with failure: code %d", r.Code)
	}
}

func TestExitCodes(t *testing.T) {
	r := runH(t, "exit=0 exit=2 exit=0", []string{"-n1"})
	check(t, "nonzero", r, 123, "[exit=0]\n[exit=2]\n[exit=0]\n")
	r = runH(t, "exit=125", nil)
	check(t, "125", r, 123, "[exit=125]\n")
	r = runH(t, "exit=0 exit=255 exit=0", []string{"-n1"})
	check(t, "255", r, 124, "[exit=0]\n[exit=255]\n")
	if !strings.Contains(r.Stderr, "exited with status 255; aborting") {
		t.Errorf("255 stderr %q", r.Stderr)
	}
	r = runH(t, "exit=-1073741819 exit=0", []string{"-n1"})
	check(t, "exception", r, 125, "[exit=-1073741819]\n")
	if !strings.Contains(r.Stderr, "terminated by exception 0xC0000005") {
		t.Errorf("exception stderr %q", r.Stderr)
	}

	r = bin.Run(t, testutil.Opts{Stdin: "a"}, "no-such-command-wintools-xyz")
	if r.Code != 127 || !strings.Contains(r.Stderr, "xargs: no-such-command-wintools-xyz: No such file or directory") {
		t.Errorf("not found: code %d, %q", r.Code, r.Stderr)
	}

	dir := t.TempDir()
	bad := testutil.WriteFile(t, dir, "bad.exe", "this is not a program")
	r = bin.Run(t, testutil.Opts{Stdin: "a b", Dir: dir}, "-n1", bad)
	if r.Code != 126 || r.Stdout != "" || !strings.Contains(r.Stderr, "xargs: "+bad+": ") {
		t.Errorf("cannot run: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestBatchFiles(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "hello.bat", "@echo off\r\necho bat:%*\r\nexit /b 0\r\n")
	testutil.WriteFile(t, dir, "fail.cmd", "@echo off\r\nexit /b 3\r\n")
	env := append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	r := bin.Run(t, testutil.Opts{Stdin: "a b\nc", Env: env}, "-n2", "hello")
	check(t, "hello via PATH", r, 0, "bat:a b\r\nbat:c\r\n")
	r = bin.Run(t, testutil.Opts{Stdin: "x"}, filepath.Join(dir, "hello.bat"), "y")
	check(t, "hello.bat by path", r, 0, "bat:y x\r\n")
	r = bin.Run(t, testutil.Opts{Stdin: "x", Env: env}, "fail")
	check(t, "fail.cmd", r, 123, "")
	// Like cmd.exe, the current directory is searched unless
	// NoDefaultCurrentDirectoryInExePath is set.
	var cwdEnv []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "NODEFAULTCURRENTDIRECTORYINEXEPATH=") {
			cwdEnv = append(cwdEnv, kv)
		}
	}
	r = bin.Run(t, testutil.Opts{Stdin: "q", Dir: dir, Env: cwdEnv}, "hello")
	check(t, "hello in cwd", r, 0, "bat:q\r\n")
	r = bin.Run(t, testutil.Opts{Stdin: "q", Dir: dir, Env: append(cwdEnv, "NoDefaultCurrentDirectoryInExePath=1")}, "hello")
	if r.Code != 127 {
		t.Errorf("hello in cwd with NoDefaultCurrentDirectoryInExePath: code %d, %q", r.Code, r.Stdout)
	}
}

func TestOptionsEndAtCommand(t *testing.T) {
	r := runH(t, "x", nil, "-n", "1")
	check(t, "options after command", r, 0, "[-n|1|x]\n")
	r = bin.Run(t, testutil.Opts{Stdin: "x", Env: helperEnv()}, "--", helper, "-t")
	check(t, "--", r, 0, "[-t|x]\n")
}

func TestUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		msg  string
		try  bool
	}{
		{[]string{"-y"}, "invalid option -- 'y'", true},
		{[]string{"-ty"}, "invalid option -- 'y'", true},
		{[]string{"--bogus"}, "unrecognized option '--bogus'", true},
		{[]string{"-n"}, "option requires an argument -- 'n'", true},
		{[]string{"-I"}, "option requires an argument -- 'I'", true},
		{[]string{"--max-args"}, "option '--max-args' requires an argument", true},
		{[]string{"-n", "x"}, `invalid number "x" for -n option`, false},
		{[]string{"-n0"}, "value 0 for -n option should be >= 1", false},
		{[]string{"-L0"}, "value 0 for -L option should be >= 1", false},
		{[]string{"-P", "-1"}, "value -1 for -P option should be >= 0", false},
		{[]string{"-s0"}, "value 0 for -s option should be >= 1", false},
		{[]string{"--max-procs=z"}, `invalid number "z" for -P option`, false},
	} {
		r := bin.Run(t, testutil.Opts{Stdin: "a"}, tc.args...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "xargs: "+tc.msg) ||
			strings.Contains(r.Stderr, "Try 'xargs --help'") != tc.try {
			t.Errorf("xargs %q: code %d, stdout %q, stderr %q", tc.args, r.Code, r.Stdout, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: xargs") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "xargs (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func readAll(t *testing.T, rd itemReader) []item {
	t.Helper()
	var out []item
	for {
		it, err := rd.next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, it)
	}
}

func TestQuoteReader(t *testing.T) {
	rd := &quoteReader{r: bufio.NewReader(strings.NewReader("a b \nc\n'd e'"))}
	got := readAll(t, rd)
	want := []item{{"a", false}, {"b", false}, {"c", true}, {"d e", true}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("item %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	rd = &quoteReader{r: bufio.NewReader(strings.NewReader("  x  y \n\n z")), lineMode: true}
	got = readAll(t, rd)
	if len(got) != 2 || got[0].s != "x  y " || got[1].s != "z" {
		t.Errorf("line mode: %v", got)
	}
}

func TestDelimReader(t *testing.T) {
	rd := &delimReader{r: bufio.NewReader(strings.NewReader("a,,b,")), delim: ','}
	got := readAll(t, rd)
	if len(got) != 3 || got[0].s != "a" || got[1].s != "" || got[2].s != "b" {
		t.Errorf("got %v", got)
	}
}

func TestArgLen(t *testing.T) {
	for in, want := range map[string]int{"abc": 3, "": 2, "a b": 5, `a"b`: 6, `a\b`: 3, `a b\`: 7} {
		if got := argLen(in); got != want {
			t.Errorf("argLen(%q) = %d, want %d", in, got, want)
		}
	}
}
