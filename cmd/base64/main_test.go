package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("base64")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestEncodeStreamUnit(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 20000) // spans several read chunks
	for _, wrap := range []int{0, 1, 4, 76, 1000} {
		var out bytes.Buffer
		if err := encodeStream(bytes.NewReader(data), &out, wrap); err != nil {
			t.Fatal(err)
		}
		want := base64.StdEncoding.EncodeToString(data)
		got := out.String()
		if wrap > 0 {
			lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
			for i, l := range lines[:len(lines)-1] {
				if len(l) != wrap {
					t.Fatalf("wrap %d: line %d has length %d", wrap, i, len(l))
				}
			}
			got = strings.ReplaceAll(got, "\n", "")
		}
		if got != want {
			t.Fatalf("wrap %d: encoding mismatch", wrap)
		}
	}
}

func TestDecodeStreamUnit(t *testing.T) {
	cases := []struct {
		in, want string
		ignore   bool
		err      bool
	}{
		{"YWJj\n", "abc", false, false},
		{"YW\r\nJj\r\n", "abc", false, false},
		{"YQ==", "a", false, false},
		{"YQ==YQ==", "aa", false, false},
		{"YWJj!", "abc", false, true},
		{"Y!W*Jj", "abc", true, false},
		{"YQ", "a", false, true},
		{"Y", "", false, true},
		{"", "", false, false},
		{"=YWJ", "", false, true},
	}
	for _, c := range cases {
		var out bytes.Buffer
		err := decodeStream(strings.NewReader(c.in), &out, c.ignore)
		if (err != nil) != c.err || out.String() != c.want {
			t.Errorf("decode(%q, %v) = %q, %v", c.in, c.ignore, out.String(), err)
		}
	}
}

func TestEncode(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "f", "hello world")
	r := bin.Run(t, testutil.Opts{Stdin: "abc"})
	if r.Code != 0 || r.Stdout != "YWJj\n" {
		t.Errorf("stdin: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Stdin: ""})
	if r.Code != 0 || r.Stdout != "" {
		t.Errorf("empty: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir}, "f")
	if r.Stdout != "aGVsbG8gd29ybGQ=\n" {
		t.Errorf("file: %q", r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Dir: dir, Stdin: "abc"}, "-")
	if r.Stdout != "YWJj\n" {
		t.Errorf("-: %q", r.Stdout)
	}
	long := strings.Repeat("x", 100)
	enc := base64.StdEncoding.EncodeToString([]byte(long))
	r = bin.Run(t, testutil.Opts{Stdin: long})
	if r.Stdout != enc[:76]+"\n"+enc[76:]+"\n" {
		t.Errorf("default wrap: %q", r.Stdout)
	}
	for _, args := range [][]string{{"-w", "0"}, {"-w0"}, {"--wrap=0"}, {"--wrap", "0"}} {
		r = bin.Run(t, testutil.Opts{Stdin: long}, args...)
		if r.Stdout != enc {
			t.Errorf("%q: %q", args, r.Stdout)
		}
	}
	r = bin.Run(t, testutil.Opts{Stdin: "abcdef"}, "-w4")
	if r.Stdout != "YWJj\nZGVm\n" {
		t.Errorf("-w4: %q", r.Stdout)
	}
}

func TestDecode(t *testing.T) {
	for _, args := range [][]string{{"-d"}, {"--decode"}} {
		r := bin.Run(t, testutil.Opts{Stdin: "aGVsbG8g\r\nd29ybGQ=\r\n"}, args...)
		if r.Code != 0 || r.Stdout != "hello world" {
			t.Errorf("%q: %d %q %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{Stdin: "YWJj*ZGVm"}, "-d")
	if r.Code != 1 || r.Stdout != "abc" || r.Stderr != "base64: invalid input\n" {
		t.Errorf("garbage: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	for _, args := range [][]string{{"-di"}, {"-d", "-i"}, {"--decode", "--ignore-garbage"}} {
		r = bin.Run(t, testutil.Opts{Stdin: "YWJj*ZGVm"}, args...)
		if r.Code != 0 || r.Stdout != "abcdef" {
			t.Errorf("%q: %d %q %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}
	// round trip of binary data
	data := make([]byte, 1000)
	for i := range data {
		data[i] = byte(i * 7)
	}
	dir := t.TempDir()
	testutil.WriteFile(t, dir, "bin", string(data))
	enc := bin.Run(t, testutil.Opts{Dir: dir}, "bin")
	r = bin.Run(t, testutil.Opts{Stdin: enc.Stdout}, "-d")
	if r.Stdout != string(data) {
		t.Errorf("binary round trip failed")
	}
}

func TestErrors(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "nope")
	if r.Code != 1 || r.Stderr != "base64: nope: No such file or directory\n" {
		t.Errorf("missing: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "a", "b")
	if r.Code != 1 || !strings.Contains(r.Stderr, "extra operand 'b'") || !strings.Contains(r.Stderr, "Try 'base64 --help'") {
		t.Errorf("extra: %d %q", r.Code, r.Stderr)
	}
	for _, args := range [][]string{{"-w", "x"}, {"--wrap=-1"}} {
		r = bin.Run(t, testutil.Opts{}, args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, "invalid wrap size") {
			t.Errorf("%q: %d %q", args, r.Code, r.Stderr)
		}
	}
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{[]string{"-x"}, "invalid option -- 'x'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"-w"}, "option requires an argument -- 'w'"},
		{[]string{"--wrap"}, "option '--wrap' requires an argument"},
	} {
		r = bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) {
			t.Errorf("%q: %d %q", c.args, r.Code, r.Stderr)
		}
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: base64") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "base64 (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{Stdin: "abc"}, "--", "-")
	if r.Stdout != "YWJj\n" {
		t.Errorf("-- -: %q", r.Stdout)
	}
}
