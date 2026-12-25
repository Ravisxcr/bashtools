package main

import (
	"bytes"
	"io/fs"
	"testing"
	"time"
)

type fakeInfo struct {
	name string
	size int64
	mode fs.FileMode
	mod  time.Time
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return f.size }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return f.mod }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

func evalWith(t *testing.T, toks []string, path string, fi fakeInfo) (bool, *config) {
	t.Helper()
	cfg := &config{maxDepth: 1 << 30, now: time.Date(2024, 1, 10, 0, 0, 0, 0, time.UTC)}
	n, err := parseExpr(toks, cfg)
	if err != nil {
		t.Fatalf("parse %v: %v", toks, err)
	}
	return n.eval(&entry{path: path, info: fi}), cfg
}

func TestGlob(t *testing.T) {
	cases := []struct {
		pat, s string
		fold   bool
		want   bool
	}{
		{"*.go", "main.go", false, true},
		{"*.go", "main.GO", false, false},
		{"*.go", "main.GO", true, true},
		{"m?in.*", "main.go", false, true},
		{"[a-c]x", "bx", false, true},
		{"[!a-c]x", "bx", false, false},
		{"*/cmd/*", "a/cmd/b/c", false, true},
		{"a*b*c", "aXXbYYc", false, true},
		{"a*b*c", "aXXbYY", false, false},
		{`\*`, "*", false, true},
	}
	for _, c := range cases {
		if got := globMatch(c.pat, c.s, c.fold); got != c.want {
			t.Errorf("globMatch(%q,%q,%v)=%v", c.pat, c.s, c.fold, got)
		}
	}
}

func TestExpressions(t *testing.T) {
	file := fakeInfo{name: "a.go", size: 1500, mode: 0o644, mod: time.Date(2024, 1, 7, 0, 0, 0, 0, time.UTC)}
	dir := fakeInfo{name: "d", mode: fs.ModeDir | 0o755, mod: file.mod}
	cases := []struct {
		toks []string
		path string
		fi   fakeInfo
		want bool
	}{
		{[]string{"-name", "*.go"}, "x/a.go", file, true},
		{[]string{"-name", "*.c"}, "x/a.go", file, false},
		{[]string{"-type", "f"}, "x/a.go", file, true},
		{[]string{"-type", "d"}, "x/a.go", file, false},
		{[]string{"-type", "d"}, "x", dir, true},
		{[]string{"-not", "-type", "d"}, "x/a.go", file, true},
		{[]string{"!", "-name", "*.go"}, "x/a.go", file, false},
		{[]string{"-name", "*.c", "-o", "-name", "*.go"}, "x/a.go", file, true},
		{[]string{"-name", "*.c", "-or", "-name", "*.h"}, "x/a.go", file, false},
		{[]string{"-name", "*.go", "-and", "-type", "f"}, "x/a.go", file, true},
		// precedence: a -o b -a c  ==  a -o (b -a c)
		{[]string{"-name", "*.go", "-o", "-name", "*.c", "-a", "-type", "d"}, "x/a.go", file, true},
		{[]string{"(", "-name", "*.c", "-o", "-name", "*.go", ")", "-a", "-type", "d"}, "x/a.go", file, false},
		{[]string{"-path", "*/x/*"}, "r/x/a.go", file, true},
		{[]string{"-regex", `.*/a\.go`}, "x/a.go", file, true},
		{[]string{"-regex", `a\.go`}, "x/a.go", file, false},
		{[]string{"-iregex", `.*/A\.GO`}, "x/a.go", file, true},
		{[]string{"-size", "+1k"}, "a", file, true},  // 1500B -> 2 KiB units > 1
		{[]string{"-size", "-2k"}, "a", file, false}, // 2 < 2
		{[]string{"-size", "1500c"}, "a", file, true},
		{[]string{"-size", "+1500c"}, "a", file, false},
		{[]string{"-size", "3"}, "a", file, true}, // 1500/512 -> 3 blocks
		{[]string{"-mtime", "3"}, "a", file, true},
		{[]string{"-mtime", "+3"}, "a", file, false},
		{[]string{"-mtime", "-4"}, "a", file, true},
		{[]string{"-mmin", "+60"}, "a", file, true},
	}
	for _, c := range cases {
		got, _ := evalWith(t, c.toks, c.path, c.fi)
		if got != c.want {
			t.Errorf("%v on %s = %v, want %v", c.toks, c.path, got, c.want)
		}
	}
}

func TestGlobalOptionsAndActions(t *testing.T) {
	cfg := &config{maxDepth: 1 << 30}
	if _, err := parseExpr([]string{"-maxdepth", "2", "-mindepth", "1", "-name", "x"}, cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.maxDepth != 2 || cfg.minDepth != 1 {
		t.Errorf("depth opts: %d %d", cfg.maxDepth, cfg.minDepth)
	}
	if cfg.hasAction {
		t.Error("no action expected")
	}
	cfg = &config{maxDepth: 1 << 30}
	if _, err := parseExpr([]string{"-name", "x", "-delete"}, cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.hasAction || !cfg.depthFirst {
		t.Error("-delete should be an action and imply -depth")
	}
}

func TestImplicitPrint(t *testing.T) {
	var buf bytes.Buffer
	out.Reset(&buf)
	file := fakeInfo{name: "a.go", mode: 0o644}
	evalWith(t, []string{"-name", "*.go"}, "x/a.go", file)
	evalWith(t, []string{"-name", "*.c"}, "x/b.c", file)
	evalWith(t, []string{"-name", "*.go", "-print0"}, "x/c.go", file)
	out.Flush()
	if got, want := buf.String(), "x/a.go\nx/b.c\nx/c.go\x00"; got != want {
		t.Errorf("output %q want %q", got, want)
	}
}

func TestExecParse(t *testing.T) {
	cfg := &config{maxDepth: 1 << 30}
	n, err := parseExpr([]string{"-exec", "echo", "{}", "+"}, cfg)
	if err != nil || n == nil {
		t.Fatal(err)
	}
	if len(cfg.execs) != 1 || !cfg.execs[0].batch || len(cfg.execs[0].args) != 1 {
		t.Errorf("bad batch exec parse: %+v", cfg.execs)
	}
	cfg = &config{maxDepth: 1 << 30}
	if _, err := parseExpr([]string{"-exec", "echo", "{}"}, cfg); err == nil {
		t.Error("expected error for unterminated -exec")
	}
}

func TestParseErrors(t *testing.T) {
	bad := [][]string{
		{"-bogus"},
		{"(", "-name", "x"},
		{"-name", "x", ")"},
		{"-type", "z"},
		{"-size"},
		{"-name", "x", "-o"},
		{"-mtime", "abc"},
	}
	for _, toks := range bad {
		if _, err := parseExpr(toks, &config{maxDepth: 1 << 30}); err == nil {
			t.Errorf("expected error for %v", toks)
		}
	}
}
