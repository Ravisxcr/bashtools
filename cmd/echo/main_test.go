package main

import (
	"bufio"
	"bytes"
	"os"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("echo")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: echo") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "echo (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	// Long options are only recognised as the sole argument.
	for _, args := range [][]string{{"--help", "x"}, {"x", "--version"}, {"-n", "--help"}} {
		r = bin.Run(t, testutil.Opts{}, args...)
		want := strings.Join(args, " ") + "\n"
		if args[0] == "-n" {
			want = "--help"
		}
		if r.Code != 0 || r.Stdout != want {
			t.Errorf("echo %q = %q, want %q", args, r.Stdout, want)
		}
	}
}

func TestEcho(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{nil, "\n"},
		{[]string{""}, "\n"},
		{[]string{"hello"}, "hello\n"},
		{[]string{"a", "b", "c"}, "a b c\n"},
		{[]string{"a  b"}, "a  b\n"},
		{[]string{"", ""}, " \n"},
		{[]string{"-n", "x"}, "x"},
		{[]string{"-n"}, ""},
		{[]string{"-n", "-n", "x"}, "x"},
		{[]string{"-nn", "x"}, "x"},
		{[]string{"-", "x"}, "- x\n"},
		{[]string{"--", "x"}, "-- x\n"},
		{[]string{"-x", "y"}, "-x y\n"},
		{[]string{"-nx", "y"}, "-nx y\n"},
		{[]string{"--bogus"}, "--bogus\n"},
		{[]string{"x", "-n"}, "x -n\n"},
		{[]string{`a\tb`}, `a\tb` + "\n"},
		{[]string{"-E", `a\tb`}, `a\tb` + "\n"},
		{[]string{"-e", `a\tb`}, "a\tb\n"},
		{[]string{"-eE", `a\tb`}, `a\tb` + "\n"},
		{[]string{"-Ee", `a\tb`}, "a\tb\n"},
		{[]string{"-e", "-E", `a\tb`}, `a\tb` + "\n"},
		{[]string{"-ne", `a\n`}, "a\n"},
		{[]string{"-en", `a\n`}, "a\n"},
		{[]string{"-e", "-n", `x`}, "x"},
		{[]string{"-e", `a\cb`, "c"}, "a"},
		{[]string{"-e", "a", `b\c`, "c"}, "a b"},
		{[]string{"-e", `\x41\0102\101`}, "AB\\101\n"},
		{[]string{"-e", "-x"}, "-x\n"},
		{[]string{"-e", "--"}, "--\n"},
		{[]string{"ünïcødé"}, "ünïcødé\n"},
	}
	for _, tt := range tests {
		r := bin.Run(t, testutil.Opts{}, tt.args...)
		if r.Code != 0 || r.Stdout != tt.want || r.Stderr != "" {
			t.Errorf("echo %q: code %d, stdout %q, stderr %q; want %q", tt.args, r.Code, r.Stdout, r.Stderr, tt.want)
		}
	}
}

func TestIgnoresStdin(t *testing.T) {
	r := bin.Run(t, testutil.Opts{Stdin: "input\n"}, "out")
	if r.Code != 0 || r.Stdout != "out\n" {
		t.Errorf("got %q", r.Stdout)
	}
}

func TestIsOptionCluster(t *testing.T) {
	tests := []struct {
		s    string
		want bool
	}{
		{"-n", true}, {"-e", true}, {"-E", true}, {"-neE", true}, {"-nnn", true},
		{"", false}, {"-", false}, {"--", false}, {"n", false}, {"-x", false},
		{"-nx", false}, {"--n", false}, {"-N", false}, {"- n", false},
	}
	for _, tt := range tests {
		if got := isOptionCluster(tt.s); got != tt.want {
			t.Errorf("isOptionCluster(%q) = %v, want %v", tt.s, got, tt.want)
		}
	}
}

func TestWriteEscaped(t *testing.T) {
	tests := []struct {
		in   string
		want string
		cont bool
	}{
		{"", "", true},
		{"plain", "plain", true},
		{`\\`, `\`, true},
		{`\a\b\e\f\n\r\t\v`, "\a\b\x1b\f\n\r\t\v", true},
		{`a\cb`, "a", false},
		{`\c`, "", false},
		{`trailing\`, `trailing\`, true},
		{`\q`, `\q`, true},
		{`\"`, `\"`, true},
		{`\0`, "\x00", true},
		{`\07`, "\a", true},
		{`\0101`, "A", true},
		{`\01010`, "A0", true},
		{`\0377`, "\xff", true},
		{`\08`, "\x008", true},
		{`\101`, `\101`, true},
		{`\x41`, "A", true},
		{`\x4`, "\x04", true},
		{`\x4g`, "\x04g", true},
		{`\xfF`, "\xff", true},
		{`\xAb`, "\xab", true},
		{`\x414`, "A4", true},
		{`\x`, `\x`, true},
		{`\xg`, `\xg`, true},
		{`\\n`, `\n`, true},
	}
	for _, tt := range tests {
		var buf bytes.Buffer
		w := bufio.NewWriter(&buf)
		cont := writeEscaped(w, tt.in)
		w.Flush()
		if buf.String() != tt.want || cont != tt.cont {
			t.Errorf("writeEscaped(%q) = %q, %v; want %q, %v", tt.in, buf.String(), cont, tt.want, tt.cont)
		}
	}
}

func TestHex(t *testing.T) {
	for c := 0; c < 256; c++ {
		b := byte(c)
		want := strings.IndexByte("0123456789abcdefABCDEF", b) >= 0
		if isHex(b) != want {
			t.Errorf("isHex(%q) = %v", b, !want)
		}
	}
	for s, v := range map[byte]int{'0': 0, '9': 9, 'a': 10, 'f': 15, 'A': 10, 'F': 15} {
		if got := hexVal(s); got != v {
			t.Errorf("hexVal(%q) = %d, want %d", s, got, v)
		}
	}
}
