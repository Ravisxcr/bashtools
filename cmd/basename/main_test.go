package main

import (
	"os"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("basename")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestBaseName(t *testing.T) {
	for _, tc := range []struct{ in, suffix, want string }{
		{`C:\Windows\notepad.exe`, "", "notepad.exe"},
		{`C:\Windows\notepad.exe`, ".exe", "notepad"},
		{"a/b/c", "", "c"},
		{"a/b/c/", "", "c"},
		{`a\b\c\\`, "", "c"},
		{`a/b\c`, "", "c"},
		{"file", "", "file"},
		{"", "", ""},
		{"/", "", "/"},
		{"///", "", "/"},
		{`\`, "", `\`},
		{`C:`, "", `C:`},
		{`C:\`, "", `C:\`},
		{`C:\\`, "", `C:\`},
		{`C:/`, "", `C:/`},
		{`C:foo`, "", "foo"},
		{`C:foo\bar.txt`, ".txt", "bar"},
		{`\\server\share`, "", `\\server\share`},
		{`\\server\share\`, "", `\\server\share\`},
		{`\\server\share\dir\f.go`, "", "f.go"},
		{`//server/share/x`, "", "x"},
		{"stdio.h", ".h", "stdio"},
		{".h", ".h", ".h"},
		{"a.H", ".h", "a.H"},
		{"dir/", "dir", "dir"},
		{"/", "/", "/"},
	} {
		if got := baseName(tc.in, tc.suffix); got != tc.want {
			t.Errorf("baseName(%q, %q) = %q, want %q", tc.in, tc.suffix, got, tc.want)
		}
	}
}

func TestSingle(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{`C:\x\y.txt`}, "y.txt\n"},
		{[]string{`C:\x\y.txt`, ".txt"}, "y\n"},
		{[]string{"--", "-a"}, "-a\n"},
		{[]string{"--", "-a/-bx", "x"}, "-b\n"},
		{[]string{"-"}, "-\n"},
		{[]string{"-z", "a/b"}, "b\x00"},
		{[]string{"a/b", "--zero"}, "b\x00"},
		{[]string{"*.go"}, "*.go\n"},
	} {
		r := bin.Run(t, testutil.Opts{}, tc.args...)
		if r.Code != 0 || r.Stdout != tc.want || r.Stderr != "" {
			t.Errorf("basename %q: code %d, stdout %q, stderr %q; want %q", tc.args, r.Code, r.Stdout, r.Stderr, tc.want)
		}
	}
}

func TestMultiple(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-a", `any\str1`, "any/str2"}, "str1\nstr2\n"},
		{[]string{"--multiple", "a/x.c", "b/y.c", "z"}, "x.c\ny.c\nz\n"},
		{[]string{"-s", ".h", "include/stdio.h", "x.h"}, "stdio\nx\n"},
		{[]string{"-s.h", "a.h"}, "a\n"},
		{[]string{"--suffix=.h", "a.h", "b.c"}, "a\nb.c\n"},
		{[]string{"--suffix", ".h", "a.h"}, "a\n"},
		{[]string{"-az", "a/b", "c/d"}, "b\x00d\x00"},
		{[]string{"-zs", ".x", "a.x", "b.x"}, "a\x00b\x00"},
		{[]string{"a/b", "-a", "c/d", "e/f"}, "b\nd\nf\n"},
	} {
		r := bin.Run(t, testutil.Opts{}, tc.args...)
		if r.Code != 0 || r.Stdout != tc.want || r.Stderr != "" {
			t.Errorf("basename %q: code %d, stdout %q, stderr %q; want %q", tc.args, r.Code, r.Stdout, r.Stderr, tc.want)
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
		{[]string{"a", "b", "c"}, "extra operand 'c'"},
		{[]string{"-x", "a"}, "invalid option -- 'x'"},
		{[]string{"-ax", "a"}, "invalid option -- 'x'"},
		{[]string{"--bogus", "a"}, "unrecognized option '--bogus'"},
		{[]string{"a", "-s"}, "option requires an argument -- 's'"},
		{[]string{"a", "--suffix"}, "option '--suffix' requires an argument"},
	} {
		r := bin.Run(t, testutil.Opts{}, tc.args...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "basename: "+tc.msg) ||
			!strings.Contains(r.Stderr, "Try 'basename --help' for more information.") {
			t.Errorf("basename %q: code %d, stdout %q, stderr %q", tc.args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: basename") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "basename (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
