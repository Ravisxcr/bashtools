package main

import (
	"os"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("dirname")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestDirName(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`C:\Windows\System32`, `C:\Windows`},
		{`C:\Windows\System32\`, `C:\Windows`},
		{`C:\Windows`, `C:\`},
		{`C:\\Windows`, `C:\`},
		{`C:/Windows`, `C:/`},
		{`C:\`, `C:\`},
		{`C:`, `C:`},
		{`C:foo`, `C:`},
		{`C:foo\bar`, `C:foo`},
		{"dir1/str", "dir1"},
		{`dir2\str`, "dir2"},
		{`a/b\\c`, "a/b"},
		{"a//b//", "a"},
		{"stdio.h", "."},
		{"stdio.h/", "."},
		{"", "."},
		{"/", "/"},
		{"//", "/"},
		{`\`, `\`},
		{"/usr", "/"},
		{`\usr\`, `\`},
		{"/usr/bin", "/usr"},
		{`\\server\share`, `\\server\share`},
		{`\\server\share\`, `\\server\share\`},
		{`\\server\share\dir`, `\\server\share\`},
		{`\\server\share\dir\f`, `\\server\share\dir`},
		{`//server/share/dir`, `//server/share/`},
	} {
		if got := dirName(tc.in); got != tc.want {
			t.Errorf("dirName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRun(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{`C:\Windows\System32`}, "C:\\Windows\n"},
		{[]string{"dir1/str", `dir2\str`, "stdio.h"}, "dir1\ndir2\n.\n"},
		{[]string{"-z", "a/b", "c/d"}, "a\x00c\x00"},
		{[]string{"a/b", "--zero"}, "a\x00"},
		{[]string{"-zz", "a/b"}, "a\x00"},
		{[]string{"--", "-z/x"}, "-z\n"},
		{[]string{"-"}, ".\n"},
		{[]string{"*/x"}, "*\n"},
	} {
		r := bin.Run(t, testutil.Opts{}, tc.args...)
		if r.Code != 0 || r.Stdout != tc.want || r.Stderr != "" {
			t.Errorf("dirname %q: code %d, stdout %q, stderr %q; want %q", tc.args, r.Code, r.Stdout, r.Stderr, tc.want)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{nil, "missing operand"},
		{[]string{"-z"}, "missing operand"},
		{[]string{"-x", "a"}, "invalid option -- 'x'"},
		{[]string{"-zq", "a"}, "invalid option -- 'q'"},
		{[]string{"--bogus", "a"}, "unrecognized option '--bogus'"},
	} {
		r := bin.Run(t, testutil.Opts{}, tc.args...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "dirname: "+tc.msg) ||
			!strings.Contains(r.Stderr, "Try 'dirname --help' for more information.") {
			t.Errorf("dirname %q: code %d, stdout %q, stderr %q", tc.args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: dirname") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "dirname (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestVolumeLen(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"", 0}, {"C:", 2}, {"c:x", 2}, {`C:\x`, 2}, {"1:", 0}, {"x", 0},
		{`\\server\share`, 14}, {`\\server\share\x`, 14}, {`//s/t/u`, 5},
		{`\\server`, 0}, {`\\server\`, 0}, {`\\\x`, 0}, {"//", 0}, {"///", 0},
		{`\\?\C:\x`, 6},
	} {
		if got := volumeLen(tc.in); got != tc.want {
			t.Errorf("volumeLen(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestDeviceAndOddPaths(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`\\?\C:\x`, `\\?\C:\`},
		{`\\server`, `\`},
		{`\\server\`, `\`},
	} {
		if got := dirName(tc.in); got != tc.want {
			t.Errorf("dirName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
