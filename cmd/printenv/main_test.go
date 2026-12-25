package main

import (
	"os"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("printenv")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func env() []string {
	return []string{"SystemRoot=" + os.Getenv("SystemRoot"), "FOO=foo", "BAR=bar value", "EMPTY=", "EQ=a=b"}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: printenv") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "printenv (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestInvalidOptions(t *testing.T) {
	tests := []struct{ arg, msg string }{
		{"-x", "invalid option -- 'x'"},
		{"-0x", "invalid option -- 'x'"},
		{"--bogus", "unrecognized option '--bogus'"},
		{"--null=1", "unrecognized option '--null=1'"},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Env: env()}, tt.arg, "FOO")
		if r.Code != 2 || r.Stdout != "" || !strings.Contains(r.Stderr, "printenv: "+tt.msg) ||
			!strings.Contains(r.Stderr, "Try 'printenv --help' for more information.") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", tt.arg, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestPrintAll(t *testing.T) {
	for _, tt := range []struct {
		args []string
		sep  string
	}{{nil, "\n"}, {[]string{"-0"}, "\x00"}, {[]string{"--null"}, "\x00"}, {[]string{"-00"}, "\x00"}} {
		r := bin.Run(t, testutil.Opts{Env: env()}, tt.args...)
		if r.Code != 0 || r.Stderr != "" {
			t.Errorf("%q: code %d, stderr %q", tt.args, r.Code, r.Stderr)
			continue
		}
		if !strings.HasSuffix(r.Stdout, tt.sep) || (tt.sep == "\x00" && strings.Contains(r.Stdout, "\n")) {
			t.Errorf("%q: bad separators in %q", tt.args, r.Stdout)
		}
		lines := strings.Split(strings.TrimSuffix(r.Stdout, tt.sep), tt.sep)
		set := map[string]bool{}
		for _, l := range lines {
			if strings.HasPrefix(l, "=") {
				t.Errorf("%q: per-drive entry printed: %q", tt.args, l)
			}
			set[l] = true
		}
		for _, want := range []string{"FOO=foo", "BAR=bar value", "EMPTY=", "EQ=a=b"} {
			if !set[want] {
				t.Errorf("%q: missing %q in %q", tt.args, want, r.Stdout)
			}
		}
	}
}

func TestPrintNamed(t *testing.T) {
	tests := []struct {
		name string
		args []string
		out  string
		code int
	}{
		{"one", []string{"FOO"}, "foo\n", 0},
		{"several in order", []string{"BAR", "FOO"}, "bar value\nfoo\n", 0},
		{"repeated", []string{"FOO", "FOO"}, "foo\nfoo\n", 0},
		{"case-insensitive", []string{"foo"}, "foo\n", 0},
		{"empty value", []string{"EMPTY"}, "\n", 0},
		{"value with =", []string{"EQ"}, "a=b\n", 0},
		{"missing", []string{"NOPE"}, "", 1},
		{"missing among set", []string{"FOO", "NOPE", "BAR"}, "foo\nbar value\n", 1},
		{"name with =", []string{"EQ=a"}, "", 1},
		{"empty name", []string{""}, "", 1},
		{"dash is a name", []string{"-"}, "", 1},
		{"null", []string{"-0", "FOO", "BAR"}, "foo\x00bar value\x00", 0},
		{"null after names", []string{"FOO", "--null"}, "foo\x00", 0},
		{"double dash", []string{"--", "-0"}, "", 1},
		{"double dash then name", []string{"--", "FOO"}, "foo\n", 0},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{Env: env()}, tt.args...)
		if r.Code != tt.code || r.Stdout != tt.out || r.Stderr != "" {
			t.Errorf("%s: printenv %q = code %d, stdout %q, stderr %q; want %d, %q",
				tt.name, tt.args, r.Code, r.Stdout, r.Stderr, tt.code, tt.out)
		}
	}
}
