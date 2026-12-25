package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("env")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func sysRoot() string {
	if s := os.Getenv("SystemRoot"); s != "" {
		return s
	}
	return `C:\Windows`
}

func system32() string { return filepath.Join(sysRoot(), "System32") }

// baseEnv is a small deterministic environment that can still run cmd.exe.
func baseEnv(extra ...string) []string {
	return append([]string{"SystemRoot=" + sysRoot(), "PATH=" + system32(), "FOO=foo", "BAR=bar"}, extra...)
}

// parseEnv splits env output into entries; keys are upper-cased because
// variable names are case-insensitive on Windows.
func parseEnv(out, sep string) map[string]string {
	m := map[string]string{}
	for _, kv := range strings.Split(out, sep) {
		if kv == "" {
			continue
		}
		k, v, _ := strings.Cut(kv, "=")
		m[strings.ToUpper(k)] = v
	}
	return m
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: env") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "env (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		args []string
		msg  string
	}{
		{[]string{"-x"}, "invalid option -- 'x'"},
		{[]string{"-iz"}, "invalid option -- 'z'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"-u"}, "option requires an argument -- 'u'"},
		{[]string{"-C"}, "option requires an argument -- 'C'"},
		{[]string{"--unset"}, "option requires an argument"},
		{[]string{"--chdir"}, "option requires an argument"},
		{[]string{"--unset="}, "cannot unset '': Invalid argument"},
		{[]string{"-u", "A=B"}, "cannot unset 'A=B': Invalid argument"},
		{[]string{"-0", "cmd", "/c", "echo"}, "cannot specify --null (-0) with command"},
		{[]string{"--null", "cmd"}, "cannot specify --null (-0) with command"},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Env: baseEnv()}, tt.args...)
		if r.Code != 125 || r.Stdout != "" || !strings.Contains(r.Stderr, "env: "+tt.msg) ||
			!strings.Contains(r.Stderr, "Try 'env --help' for more information.") {
			t.Errorf("env %q: code %d, stdout %q, stderr %q", tt.args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestPrintEnvironment(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		want  map[string]string // must be present
		gone  []string          // must be absent
		exact bool              // nothing beyond want (ignoring SYSTEMROOT)
	}{
		{"inherit", nil, map[string]string{"FOO": "foo", "BAR": "bar"}, nil, false},
		{"assign", []string{"NEW=1", "FOO=over"}, map[string]string{"NEW": "1", "FOO": "over", "BAR": "bar"}, nil, false},
		{"case-insensitive override", []string{"foo=lower"}, map[string]string{"FOO": "lower"}, nil, false},
		{"value with equals", []string{"X=a=b"}, map[string]string{"X": "a=b"}, nil, false},
		{"empty value", []string{"E="}, map[string]string{"E": ""}, nil, false},
		{"-i", []string{"-i", "A=1"}, map[string]string{"A": "1"}, []string{"FOO", "BAR", "PATH"}, true},
		{"--ignore-environment", []string{"--ignore-environment"}, map[string]string{}, []string{"FOO"}, true},
		{"dash implies -i", []string{"-", "A=1"}, map[string]string{"A": "1"}, []string{"FOO"}, true},
		{"-u", []string{"-u", "FOO"}, map[string]string{"BAR": "bar"}, []string{"FOO"}, false},
		{"-u attached", []string{"-uFOO"}, map[string]string{"BAR": "bar"}, []string{"FOO"}, false},
		{"-u case-insensitive", []string{"-u", "foo"}, map[string]string{"BAR": "bar"}, []string{"FOO"}, false},
		{"--unset=", []string{"--unset=FOO", "--unset", "BAR"}, nil, []string{"FOO", "BAR"}, false},
		{"-u missing var ok", []string{"-u", "NOPE"}, map[string]string{"FOO": "foo"}, nil, false},
		{"unset then assign", []string{"-u", "FOO", "FOO=again"}, map[string]string{"FOO": "again"}, nil, false},
		{"-- then assign", []string{"--", "Z=9"}, map[string]string{"Z": "9"}, nil, false},
		{"combined -iu", []string{"-iuFOO", "Q=1"}, map[string]string{"Q": "1"}, nil, true},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Env: baseEnv()}, tt.args...)
		if r.Code != 0 || r.Stderr != "" {
			t.Errorf("%s: code %d, stderr %q", tt.name, r.Code, r.Stderr)
			continue
		}
		got := parseEnv(r.Stdout, "\n")
		for k, v := range tt.want {
			if gv, ok := got[k]; !ok || gv != v {
				t.Errorf("%s: %s = %q (present %v), want %q; output %q", tt.name, k, gv, ok, v, r.Stdout)
			}
		}
		for _, k := range tt.gone {
			if _, ok := got[k]; ok {
				t.Errorf("%s: %s should be absent; output %q", tt.name, k, r.Stdout)
			}
		}
		if tt.exact {
			delete(got, "SYSTEMROOT")
			if len(got) != len(tt.want) {
				t.Errorf("%s: extra variables in %q", tt.name, r.Stdout)
			}
		}
		if strings.Contains(r.Stdout, "\n=") || strings.HasPrefix(r.Stdout, "=") {
			t.Errorf("%s: per-drive '=' entries printed: %q", tt.name, r.Stdout)
		}
	}
}

func TestNull(t *testing.T) {
	for _, args := range [][]string{{"-0"}, {"--null"}, {"-i0", "A=1", "B=2"}} {
		r := bin.Run(t, testutil.Opts{Env: baseEnv()}, args...)
		if r.Code != 0 || strings.Contains(r.Stdout, "\n") || !strings.HasSuffix(r.Stdout, "\x00") {
			t.Errorf("env %q: code %d, %q", args, r.Code, r.Stdout)
		}
		got := parseEnv(r.Stdout, "\x00")
		if args[0] == "-i0" {
			if got["A"] != "1" || got["B"] != "2" || got["FOO"] != "" {
				t.Errorf("env %q: %q", args, r.Stdout)
			}
		} else if got["FOO"] != "foo" {
			t.Errorf("env %q: %q", args, r.Stdout)
		}
	}
}

func TestRunCommand(t *testing.T) {
	r := bin.Run(t, testutil.Opts{Env: baseEnv()}, "cmd", "/c", "echo %FOO%-%NEW%")
	if r.Code != 0 || strings.TrimSpace(r.Stdout) != "foo-%NEW%" {
		t.Errorf("plain: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Env: baseEnv()}, "NEW=x", "-u", "FOO", "cmd", "/c", "echo %FOO%-%NEW%")
	// -u after an assignment is a command argument, not an option.
	if r.Code == 0 {
		t.Errorf("option after NAME=VALUE should be the command: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Env: baseEnv()}, "-u", "FOO", "NEW=x", "cmd", "/c", "echo %FOO%-%NEW%")
	if r.Code != 0 || strings.TrimSpace(r.Stdout) != "%FOO%-x" {
		t.Errorf("modified: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}

	// The child sees exactly the modified environment.
	r = bin.Run(t, testutil.Opts{Env: baseEnv()}, "-i", "ONLY=1", bin.Path)
	got := parseEnv(r.Stdout, "\n")
	delete(got, "SYSTEMROOT")
	if r.Code != 0 || len(got) != 1 || got["ONLY"] != "1" {
		t.Errorf("-i child env: code %d, %q", r.Code, r.Stdout)
	}

	// Stdin is passed through.
	r = bin.Run(t, testutil.Opts{Env: baseEnv(), Stdin: "piped\r\n"}, "cmd", "/c", "more")
	if r.Code != 0 || !strings.Contains(r.Stdout, "piped") {
		t.Errorf("stdin: code %d, %q", r.Code, r.Stdout)
	}
}

func TestRunsProgramInCurrentDir(t *testing.T) {
	// cmd.exe runs programs from the current directory unless
	// NoDefaultCurrentDirectoryInExePath is set; env should do the same.
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "hello.bat", "@echo hello from bat\r\n")
	r := bin.Run(t, testutil.Opts{Dir: dir, Env: baseEnv("PATHEXT=.COM;.EXE;.BAT;.CMD")}, "hello")
	if r.Code != 0 || strings.TrimSpace(r.Stdout) != "hello from bat" {
		t.Errorf("env hello: code %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir, Env: baseEnv("PATHEXT=.COM;.EXE;.BAT;.CMD", "NoDefaultCurrentDirectoryInExePath=1")}, "hello")
	if r.Code != 127 {
		t.Errorf("with NoDefaultCurrentDirectoryInExePath: code %d, stdout %q", r.Code, r.Stdout)
	}
}

func TestExitStatus(t *testing.T) {
	dir := t.TempDir()
	bogus := testutil.WriteFile(t, dir, "bogus.exe", "not a program")
	tests := []struct {
		name string
		args []string
		code int
		msg  string
	}{
		{"propagates", []string{"cmd", "/c", "exit 7"}, 7, ""},
		{"zero", []string{"cmd", "/c", "exit 0"}, 0, ""},
		{"not found", []string{"no-such-command-xyz"}, 127, "env: 'no-such-command-xyz': No such file or directory"},
		{"not found path", []string{filepath.Join(dir, "nope.exe")}, 127, "No such file or directory"},
		{"bad assignment is command", []string{"=x"}, 127, "env: '=x': No such file or directory"},
		{"cannot run", []string{bogus}, 126, "env: cannot run '" + bogus + "'"},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Env: baseEnv()}, tt.args...)
		if r.Code != tt.code || !strings.Contains(r.Stderr, tt.msg) {
			t.Errorf("%s: code %d (want %d), stderr %q", tt.name, r.Code, tt.code, r.Stderr)
		}
	}
}

func TestChdir(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-C", dir}, {"-C" + dir}, {"--chdir", dir}, {"--chdir=" + dir}} {
		r := bin.Run(t, testutil.Opts{Env: baseEnv()}, append(args, "cmd", "/c", "cd")...)
		got, _ := filepath.EvalSymlinks(strings.TrimSpace(r.Stdout))
		if r.Code != 0 || !strings.EqualFold(got, dir) {
			t.Errorf("env %q: code %d, %q, %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}

	missing := filepath.Join(dir, "missing")
	r := bin.Run(t, testutil.Opts{Env: baseEnv()}, "-C", missing, "cmd", "/c", "cd")
	if r.Code != 125 || r.Stdout != "" ||
		r.Stderr != "env: cannot change directory to '"+missing+"': No such file or directory\n" {
		t.Errorf("missing dir: code %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
}

func TestPathFallback(t *testing.T) {
	// With -i (or an emptied PATH) the command is still found via the
	// original PATH, like execvp's default search path.
	binDir := filepath.Dir(bin.Path)
	env := []string{"SystemRoot=" + sysRoot(), "PATH=" + binDir}
	for _, args := range [][]string{{"-i", "env"}, {"PATH=", "env"}, {"-u", "PATH", "env"}} {
		r := bin.Run(t, testutil.Opts{Env: env}, args...)
		if r.Code != 0 || strings.Contains(strings.ToUpper(r.Stdout), "PATH=") {
			t.Errorf("env %q: code %d, stdout %q, stderr %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}
	// A new non-empty PATH replaces the original for the lookup.
	r := bin.Run(t, testutil.Opts{Env: env}, "PATH="+t.TempDir(), "env")
	if r.Code != 127 {
		t.Errorf("new PATH without env: code %d, %q", r.Code, r.Stderr)
	}
}

func TestChildKeepsSystemRoot(t *testing.T) {
	r := bin.Run(t, testutil.Opts{Env: baseEnv()}, "-i", bin.Path)
	if got := parseEnv(r.Stdout, "\n")["SYSTEMROOT"]; !strings.EqualFold(got, sysRoot()) {
		t.Errorf("child SYSTEMROOT = %q, want %q", got, sysRoot())
	}
}

func TestLookPath(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "fake.exe", "")
	t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD")

	t.Setenv("PATH", "")
	p, err := lookPath("fake", dir)
	if err != nil || !strings.EqualFold(p, filepath.Join(dir, "fake.exe")) {
		t.Errorf("fallback: %q, %v", p, err)
	}
	if _, ok := os.LookupEnv("PATH"); ok {
		t.Errorf("PATH left set after fallback: %q", os.Getenv("PATH"))
	}

	other := t.TempDir()
	t.Setenv("PATH", other)
	if p, err := lookPath("fake", dir); err == nil || errors.Is(err, exec.ErrDot) {
		t.Errorf("non-empty PATH must not fall back: %q, %v", p, err)
	}
	if os.Getenv("PATH") != other {
		t.Errorf("PATH changed to %q", os.Getenv("PATH"))
	}

	t.Setenv("PATH", dir)
	if p, err := lookPath("fake", ""); err != nil || !strings.EqualFold(p, filepath.Join(dir, "fake.exe")) {
		t.Errorf("direct: %q, %v", p, err)
	}

	t.Setenv("PATH", "")
	if _, err := lookPath("nothere", dir); err == nil {
		t.Error("missing command found")
	}
}
