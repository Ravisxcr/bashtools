package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("uname")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func out(t *testing.T, args ...string) string {
	t.Helper()
	r := bin.Run(t, testutil.Opts{}, args...)
	if r.Code != 0 || r.Stderr != "" || !strings.HasSuffix(r.Stdout, "\n") {
		t.Fatalf("uname %q: code %d, stdout %q, stderr %q", args, r.Code, r.Stdout, r.Stderr)
	}
	return strings.TrimSuffix(r.Stdout, "\n")
}

func TestFields(t *testing.T) {
	host, _ := os.Hostname()
	for _, args := range [][]string{nil, {"-s"}, {"--kernel-name"}} {
		if got := out(t, args...); got != "Windows_NT" {
			t.Errorf("uname %q = %q", args, got)
		}
	}
	if got := out(t, "-n"); !strings.EqualFold(got, host) {
		t.Errorf("-n = %q, want %q", got, host)
	}
	if got := out(t, "-r"); !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(got) {
		t.Errorf("-r = %q", got)
	}
	if got := out(t, "-v"); !regexp.MustCompile(`^Build \d+(\.\d+)?$`).MatchString(got) {
		t.Errorf("-v = %q", got)
	}
	m := out(t, "-m")
	switch m {
	case "x86_64", "aarch64", "i686", "armv7l":
	default:
		t.Errorf("-m = %q", m)
	}
	if got := out(t, "-p"); got != m {
		t.Errorf("-p = %q", got)
	}
	if got := out(t, "-i"); got != m {
		t.Errorf("-i = %q", got)
	}
	if got := out(t, "-o"); got != "Windows" {
		t.Errorf("-o = %q", got)
	}
}

func TestOrderAndAll(t *testing.T) {
	all := out(t, "-a")
	f := strings.Fields(all)
	if len(f) != 9 || f[0] != "Windows_NT" || f[8] != "Windows" || f[3] != "Build" {
		t.Errorf("-a = %q", all)
	}
	if got := out(t, "--all"); got != all {
		t.Errorf("--all = %q, -a = %q", got, all)
	}
	if got := out(t, "-snrvmpio"); got != all {
		t.Errorf("all letters = %q", got)
	}
	// Order is fixed regardless of option order.
	want := out(t, "-s") + " " + out(t, "-r") + " " + out(t, "-m")
	for _, args := range [][]string{{"-msr"}, {"-m", "-r", "-s"}, {"--machine", "-s", "--kernel-release"}} {
		if got := out(t, args...); got != want {
			t.Errorf("uname %q = %q, want %q", args, got, want)
		}
	}
}

func TestErrors(t *testing.T) {
	cases := []struct{ arg, msg string }{
		{"-x", "uname: invalid option -- 'x'\n"},
		{"--bogus", "uname: unrecognized option '--bogus'\n"},
		{"extra", "uname: extra operand 'extra'\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, c.arg)
		if r.Code != 1 || r.Stderr != c.msg+"Try 'uname --help' for more information.\n" {
			t.Errorf("uname %s: code %d, stderr %q", c.arg, r.Code, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: uname") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "uname (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestFormat(t *testing.T) {
	si := sysInfo{"K", "N", "R", "V", "M", "", "I", "O"}
	cases := []struct {
		sel  int
		all  bool
		want string
	}{
		{fKernel, false, "K"},
		{fOS | fKernel, false, "K O"},
		{fProcessor, false, "unknown"},
		{fKernel | fNode | fRelease | fVersion | fMachine | fProcessor | fPlatform | fOS, true, "K N R V M I O"},
		{fKernel | fNode | fRelease | fVersion | fMachine | fProcessor | fPlatform | fOS, false, "K N R V M unknown I O"},
	}
	for _, c := range cases {
		if got := format(si, c.sel, c.all); got != c.want {
			t.Errorf("format(%b, %v) = %q, want %q", c.sel, c.all, got, c.want)
		}
	}
}

func TestMachineName(t *testing.T) {
	cases := []struct {
		m      uint16
		goarch string
		want   string
	}{
		{0x8664, "386", "x86_64"},
		{0xAA64, "amd64", "aarch64"},
		{0x014C, "", "i686"},
		{0x01C4, "", "armv7l"},
		{0, "amd64", "x86_64"},
		{0, "arm64", "aarch64"},
		{0, "386", "i686"},
		{0, "arm", "armv7l"},
		{0, "riscv64", "riscv64"},
	}
	for _, c := range cases {
		if got := machineName(c.m, c.goarch); got != c.want {
			t.Errorf("machineName(%#x, %q) = %q", c.m, c.goarch, got)
		}
	}
}

func TestWindowsVersion(t *testing.T) {
	major, _, build := windowsVersion()
	if major < 6 || build == 0 {
		t.Errorf("windowsVersion = %d, build %d", major, build)
	}
}
