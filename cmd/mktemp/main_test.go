package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("mktemp")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

// tmpEnv returns the environment with TMP/TEMP pointing at tmp and TMPDIR
// set to tmpdir (removed when empty), so nothing escapes t.TempDir().
func tmpEnv(tmp, tmpdir string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "TMP", "TEMP", "TMPDIR":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "TMP="+tmp, "TEMP="+tmp)
	if tmpdir != "" {
		env = append(env, "TMPDIR="+tmpdir)
	}
	return env
}

func run(t *testing.T, dir string, env []string, args ...string) (string, testutil.Result) {
	t.Helper()
	r := bin.Run(t, testutil.Opts{Dir: dir, Env: env}, args...)
	return strings.TrimSuffix(r.Stdout, "\n"), r
}

func isFile(t *testing.T, p string) {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != 0 {
		t.Errorf("%s: not an empty regular file (%v)", p, err)
	}
}

func isDir(t *testing.T, p string) {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil || !fi.IsDir() {
		t.Errorf("%s: not a directory (%v)", p, err)
	}
}

func sameDir(t *testing.T, p, dir string) {
	t.Helper()
	if !strings.EqualFold(filepath.Clean(filepath.Dir(p)), filepath.Clean(dir)) {
		t.Errorf("%s is not in %s", p, dir)
	}
}

func TestDefaultTemplate(t *testing.T) {
	tmp := t.TempDir()
	name, r := run(t, "", tmpEnv(tmp, ""))
	if r.Code != 0 || r.Stderr != "" {
		t.Fatalf("code %d, stderr %q", r.Code, r.Stderr)
	}
	sameDir(t, name, tmp)
	if !regexp.MustCompile(`^tmp\.[A-Za-z0-9]{10}$`).MatchString(filepath.Base(name)) {
		t.Errorf("name %q does not match tmp.XXXXXXXXXX", name)
	}
	isFile(t, name)

	// Two runs give different names.
	other, _ := run(t, "", tmpEnv(tmp, ""))
	if other == name {
		t.Errorf("same name twice: %s", name)
	}
}

func TestTMPDIRPreferred(t *testing.T) {
	tmp, tmpdir := t.TempDir(), t.TempDir()
	name, r := run(t, "", tmpEnv(tmp, tmpdir))
	if r.Code != 0 {
		t.Fatalf("code %d, %q", r.Code, r.Stderr)
	}
	sameDir(t, name, tmpdir)
}

func TestTemplateRelativeToCwd(t *testing.T) {
	dir := t.TempDir()
	name, r := run(t, dir, tmpEnv(t.TempDir(), ""), "fooXXX")
	if r.Code != 0 || !regexp.MustCompile(`^foo[A-Za-z0-9]{3}$`).MatchString(name) {
		t.Fatalf("code %d, name %q, stderr %q", r.Code, name, r.Stderr)
	}
	isFile(t, filepath.Join(dir, name))

	testutil.WriteFile(t, dir, "sub/.keep", "")
	name, r = run(t, dir, nil, `sub\barXXXXXX`)
	if r.Code != 0 || !strings.HasPrefix(name, `sub\bar`) || len(name) != len(`sub\bar`)+6 {
		t.Fatalf("code %d, name %q", r.Code, name)
	}
	isFile(t, filepath.Join(dir, name))

	abs := filepath.Join(dir, "absXXXX")
	name, r = run(t, "", nil, abs)
	if r.Code != 0 {
		t.Fatalf("absolute: code %d, %q", r.Code, r.Stderr)
	}
	sameDir(t, name, dir)
	isFile(t, name)
}

func TestDirectory(t *testing.T) {
	tmp := t.TempDir()
	for _, args := range [][]string{{"-d"}, {"--directory"}, {"-d", "-p", tmp, "dXXX"}} {
		name, r := run(t, "", tmpEnv(tmp, ""), args...)
		if r.Code != 0 {
			t.Fatalf("%q: code %d, %q", args, r.Code, r.Stderr)
		}
		sameDir(t, name, tmp)
		isDir(t, name)
	}
}

func TestDryRun(t *testing.T) {
	tmp := t.TempDir()
	for _, args := range [][]string{{"-u"}, {"--dry-run"}, {"-du"}} {
		name, r := run(t, "", tmpEnv(tmp, ""), args...)
		if r.Code != 0 || name == "" {
			t.Fatalf("%q: code %d, %q", args, r.Code, r.Stderr)
		}
		sameDir(t, name, tmp)
		if testutil.Exists(name) {
			t.Errorf("%q created %s", args, name)
		}
	}
}

func TestTmpdirOption(t *testing.T) {
	tmp, other := t.TempDir(), t.TempDir()
	env := tmpEnv(tmp, "")
	for _, args := range [][]string{
		{"-p", other}, {"-p" + other}, {"--tmpdir=" + other}, {"-p", other, "xXXXX"},
		{"--tmpdir=" + other, "aXXX"},
	} {
		name, r := run(t, "", env, args...)
		if r.Code != 0 {
			t.Fatalf("%q: code %d, %q", args, r.Code, r.Stderr)
		}
		sameDir(t, name, other)
		isFile(t, name)
	}
	// --tmpdir without a value uses TMPDIR / the temp dir.
	name, r := run(t, "", env, "--tmpdir", "zXXX")
	if r.Code != 0 {
		t.Fatalf("--tmpdir: code %d, %q", r.Code, r.Stderr)
	}
	sameDir(t, name, tmp)
	name, r = run(t, "", tmpEnv(tmp, other), "--tmpdir", "zXXX")
	if r.Code != 0 {
		t.Fatalf("--tmpdir with TMPDIR: code %d, %q", r.Code, r.Stderr)
	}
	sameDir(t, name, other)
	// -p DIR beats TMPDIR.
	name, _ = run(t, "", tmpEnv(other, tmp), "-p", other)
	sameDir(t, name, other)
	// Subdirectories in the template are allowed with --tmpdir.
	os.Mkdir(filepath.Join(other, "sub"), 0o755)
	name, r = run(t, "", env, "-p", other, "sub/fXXX")
	if r.Code != 0 {
		t.Fatalf("sub template: code %d, %q", r.Code, r.Stderr)
	}
	sameDir(t, name, filepath.Join(other, "sub"))
}

func TestT(t *testing.T) {
	tmp, other := t.TempDir(), t.TempDir()
	name, r := run(t, "", tmpEnv(tmp, ""), "-t", "fooXXX")
	if r.Code != 0 {
		t.Fatalf("-t: code %d, %q", r.Code, r.Stderr)
	}
	sameDir(t, name, tmp)
	// -t uses -p when TMPDIR is unset...
	name, _ = run(t, "", tmpEnv(tmp, ""), "-t", "-p", other, "fooXXX")
	sameDir(t, name, other)
	// ...but TMPDIR wins over -p.
	name, _ = run(t, "", tmpEnv(t.TempDir(), tmp), "-tp", other, "fooXXX")
	sameDir(t, name, tmp)
	_, r = run(t, "", tmpEnv(tmp, ""), "-t", `a\fooXXX`)
	if r.Code != 1 || !strings.Contains(r.Stderr, "contains directory separator") {
		t.Errorf("-t with separator: code %d, %q", r.Code, r.Stderr)
	}
}

func TestSuffix(t *testing.T) {
	tmp := t.TempDir()
	env := tmpEnv(tmp, "")
	name, r := run(t, "", env, "--suffix=.txt", "-p", tmp, "fXXX")
	if r.Code != 0 || !regexp.MustCompile(`^f[A-Za-z0-9]{3}\.txt$`).MatchString(filepath.Base(name)) {
		t.Fatalf("--suffix: code %d, name %q, %q", r.Code, name, r.Stderr)
	}
	isFile(t, name)
	name, r = run(t, "", env, "--suffix", ".log", "-p", tmp)
	if r.Code != 0 || !regexp.MustCompile(`^tmp\.[A-Za-z0-9]{10}\.log$`).MatchString(filepath.Base(name)) {
		t.Fatalf("--suffix default template: code %d, name %q", r.Code, name)
	}
	// Implied suffix: text after the last X.
	name, r = run(t, "", env, "-p", tmp, "aXXXXb.c")
	if r.Code != 0 || !regexp.MustCompile(`^a[A-Za-z0-9]{4}b\.c$`).MatchString(filepath.Base(name)) {
		t.Fatalf("implied suffix: code %d, name %q", r.Code, name)
	}
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{[]string{"--suffix=.x", "-p", tmp, "aXXXb"}, "with --suffix, template 'aXXXb' must end in X"},
		{[]string{"--suffix=a/b", "-p", tmp, "aXXX"}, "invalid suffix 'a/b', contains directory separator"},
		{[]string{"--suffix=a\\b", "-p", tmp, "aXXX"}, "contains directory separator"},
	} {
		_, r = run(t, "", env, tc.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, tc.msg) {
			t.Errorf("%q: code %d, %q", tc.args, r.Code, r.Stderr)
		}
	}
}

func TestTemplateErrors(t *testing.T) {
	tmp := t.TempDir()
	env := tmpEnv(tmp, "")
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{[]string{"-p", tmp, "fooXX"}, "too few X's in template 'fooXX'"},
		{[]string{"-p", tmp, "foo"}, "too few X's in template 'foo'"},
		{[]string{"-p", tmp, "XXX/foo"}, "too few X's in template 'XXX/foo'"},
		{[]string{"-p", tmp, ""}, "too few X's"},
		{[]string{"-p", tmp, filepath.Join(tmp, "aXXX")}, "with --tmpdir, it may not be absolute"},
		{[]string{"-p", tmp, `\aXXX`}, "may not be absolute"},
		{[]string{"-p", filepath.Join(tmp, "missing"), "aXXX"}, "failed to create file via template"},
		{[]string{"-d", "-p", filepath.Join(tmp, "missing"), "aXXX"}, "failed to create directory via template"},
	} {
		_, r := run(t, "", env, tc.args...)
		if r.Code != 1 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "mktemp: ") || !strings.Contains(r.Stderr, tc.msg) {
			t.Errorf("%q: code %d, stdout %q, stderr %q", tc.args, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestQuiet(t *testing.T) {
	tmp := t.TempDir()
	missing := filepath.Join(tmp, "missing")
	for _, q := range []string{"-q", "--quiet"} {
		_, r := run(t, "", tmpEnv(tmp, ""), q, "-p", missing, "aXXX")
		if r.Code != 1 || r.Stderr != "" || r.Stdout != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q", q, r.Code, r.Stdout, r.Stderr)
		}
	}
	// -q does not hide template errors.
	_, r := run(t, "", tmpEnv(tmp, ""), "-q", "-p", tmp, "aXX")
	if r.Code != 1 || !strings.Contains(r.Stderr, "too few X's") {
		t.Errorf("-q template error: code %d, %q", r.Code, r.Stderr)
	}
}

func TestUsageErrors(t *testing.T) {
	tmp := t.TempDir()
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{[]string{"aXXX", "bXXX"}, "too many templates"},
		{[]string{"-x"}, "invalid option -- 'x'"},
		{[]string{"-dx"}, "invalid option -- 'x'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"-p"}, "option requires an argument -- 'p'"},
		{[]string{"--suffix"}, "option '--suffix' requires an argument"},
	} {
		_, r := run(t, tmp, tmpEnv(tmp, ""), tc.args...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "mktemp: "+tc.msg) ||
			!strings.Contains(r.Stderr, "Try 'mktemp --help'") {
			t.Errorf("%q: code %d, stdout %q, stderr %q", tc.args, r.Code, r.Stdout, r.Stderr)
		}
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Errorf("usage errors created files: %v", entries)
	}
}

func TestHelpVersion(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: mktemp") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "mktemp (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
}

func TestHelpers(t *testing.T) {
	for in, want := range map[string]int{"": 0, "X": 1, "aXXX": 3, "XXaX": 1, "XXXa": 0} {
		if got := countX(in); got != want {
			t.Errorf("countX(%q) = %d", in, got)
		}
	}
	f := fill("abcXXXXX")
	if !regexp.MustCompile(`^abc[A-Za-z0-9]{5}$`).MatchString(f) {
		t.Errorf("fill = %q", f)
	}
}

func TestCreateRetriesOnCollision(t *testing.T) {
	dir := t.TempDir()
	// With 3 X's from 62 letters the chance of a collision is small but a
	// pre-existing file must never be returned. Pre-create many names.
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		name, err := create(filepath.Join(dir, "cXXX"), ".s", false, false)
		if err != nil {
			t.Fatal(err)
		}
		key := strings.ToLower(name)
		if seen[key] {
			t.Fatalf("name %s returned twice", name)
		}
		seen[key] = true
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 200 {
		t.Errorf("got %d files, want 200", len(entries))
	}
}

func TestResolveTemplate(t *testing.T) {
	o := &options{}
	p, err := resolveTemplate("fooXXX.txt", o)
	if err != nil || p != "fooXXX" || o.suffix != ".txt" {
		t.Errorf("implied suffix: %q %q %v", p, o.suffix, err)
	}
	o = &options{useTmpdir: true, tmpdir: `C:\tmpd`}
	p, err = resolveTemplate("aXXX", o)
	if err != nil || p != `C:\tmpd\aXXX` {
		t.Errorf("tmpdir: %q %v", p, err)
	}
	o = &options{useTmpdir: true, tmpdir: `C:\tmpd`}
	if _, err = resolveTemplate("C:aXXX", o); err == nil {
		t.Error("drive-relative template accepted with --tmpdir")
	}
}
