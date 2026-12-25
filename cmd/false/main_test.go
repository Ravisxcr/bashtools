package main

import (
	"os"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("false")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

const want = 1

func TestExitStatus(t *testing.T) {
	for _, args := range [][]string{nil, {"x"}, {"-x", "--bogus"}, {"--help", "x"}, {"x", "--version"}, {"--"}, {"--helpx"}} {
		r := bin.Run(t, testutil.Opts{}, args...)
		if r.Code != want || r.Stdout != "" || r.Stderr != "" {
			t.Errorf("false %q: code %d, stdout %q, stderr %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != want || !strings.HasPrefix(r.Stdout, "Usage: false") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != want || r.Stdout != "false (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}
