package main

import (
	"os"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("id")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func me(t *testing.T) (*user.User, string, string) {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Skipf("user.Current: %v", err)
	}
	name := u.Username[strings.LastIndexByte(u.Username, '\\')+1:]
	return u, name, strconv.FormatUint(uint64(rid(u.Uid)), 10)
}

func runOK(t *testing.T, args ...string) string {
	t.Helper()
	r := bin.Run(t, testutil.Opts{}, args...)
	if r.Code != 0 || r.Stderr != "" {
		t.Fatalf("id %q: code %d, stdout %q, stderr %q", args, r.Code, r.Stdout, r.Stderr)
	}
	return r.Stdout
}

func TestUser(t *testing.T) {
	u, name, uid := me(t)
	for _, args := range [][]string{{"-u"}, {"--user"}, {"-ur"}, {"-u", "--real"}} {
		if got := runOK(t, args...); got != uid+"\n" {
			t.Errorf("id %q = %q, want %s", args, got, uid)
		}
	}
	for _, args := range [][]string{{"-un"}, {"-nu"}, {"--user", "--name"}} {
		if got := runOK(t, args...); !strings.EqualFold(got, name+"\n") {
			t.Errorf("id %q = %q, want %s", args, got, name)
		}
	}
	gid := strconv.FormatUint(uint64(rid(u.Gid)), 10)
	if got := runOK(t, "-g"); got != gid+"\n" {
		t.Errorf("-g = %q, want %s", got, gid)
	}
}

func TestDefault(t *testing.T) {
	u, name, uid := me(t)
	gid := strconv.FormatUint(uint64(rid(u.Gid)), 10)
	out := runOK(t)
	prefix := "uid=" + uid + "(" + name + ") gid=" + gid + "("
	if !strings.HasPrefix(strings.ToLower(out), strings.ToLower(prefix)) || !strings.Contains(out, " groups="+gid+"(") {
		t.Errorf("id = %q, want prefix %q", out, prefix)
	}
	if !regexp.MustCompile(`^uid=\d+(\([^)]*\))? gid=\d+(\([^)]*\))? groups=\d+(\([^)]*\))?(,\d+(\([^)]*\))?)*\n$`).MatchString(out) {
		t.Errorf("id format: %q", out)
	}
	// Everyone (S-1-1-0) is in every token.
	if !strings.Contains(out, ",0(") {
		t.Errorf("Everyone missing: %q", out)
	}
	// The current user by name (and with a domain) gives the same output.
	for _, n := range []string{name, u.Username} {
		if got := runOK(t, n); got != out {
			t.Errorf("id %s = %q, want %q", n, got, out)
		}
	}
}

func TestGroups(t *testing.T) {
	g := strings.Fields(runOK(t, "-G"))
	gid := strings.TrimSpace(runOK(t, "-g"))
	if len(g) < 2 || g[0] != gid {
		t.Errorf("-G = %q, gid %s", g, gid)
	}
	names := runOK(t, "-Gn")
	if !strings.HasPrefix(names, strings.TrimSpace(runOK(t, "-gn"))) || !strings.Contains(names, "Everyone") {
		t.Errorf("-Gn = %q", names)
	}
	z := runOK(t, "-Gz")
	if strings.Count(z, "\x00") != len(g) || !strings.HasSuffix(z, "\x00") || strings.Contains(z, "\n") {
		t.Errorf("-Gz = %q", z)
	}
	if got := runOK(t, "-uz"); !strings.HasSuffix(got, "\x00") || strings.Contains(got, "\n") {
		t.Errorf("-uz = %q", got)
	}
}

func TestOtherUser(t *testing.T) {
	// The built-in Administrator account (RID 500) exists on every machine,
	// even when disabled; it may be renamed, so skip if not found.
	r := bin.Run(t, testutil.Opts{}, "-u", "Administrator")
	if r.Code != 0 {
		t.Skipf("no Administrator account: %q", r.Stderr)
	}
	if r.Stdout != "500\n" {
		t.Errorf("id -u Administrator = %q", r.Stdout)
	}
	out := runOK(t, "Administrator")
	if !strings.HasPrefix(out, "uid=500(Administrator) gid=513") || !strings.Contains(out, "544(") {
		t.Errorf("id Administrator = %q", out)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		args []string
		msg  string
	}{
		{[]string{"-ug"}, "id: cannot print \"only\" of more than one choice\n"},
		{[]string{"-G", "--user"}, "id: cannot print \"only\" of more than one choice\n"},
		{[]string{"-n"}, "id: cannot print only names or real IDs in default format\n"},
		{[]string{"-z"}, "id: option --zero not permitted in default format\n"},
		{[]string{"-Z"}, "id: --context (-Z) works only on an SELinux-enabled kernel\n"},
		{[]string{"-x"}, "id: invalid option -- 'x'\nTry 'id --help' for more information.\n"},
		{[]string{"--bogus"}, "id: unrecognized option '--bogus'\nTry 'id --help' for more information.\n"},
		{[]string{"no_such_user_xyz123"}, "id: 'no_such_user_xyz123': no such user\n"},
		{[]string{"Everyone"}, "id: 'Everyone': no such user\n"},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 1 || r.Stderr != c.msg || r.Stdout != "" {
			t.Errorf("id %q: code %d, stdout %q, stderr %q", c.args, r.Code, r.Stdout, r.Stderr)
		}
	}
	// A bad user among good ones: others still printed, exit 1.
	_, name, uid := me(t)
	r := bin.Run(t, testutil.Opts{}, "-u", "no_such_user_xyz123", name)
	if r.Code != 1 || r.Stdout != uid+"\n" {
		t.Errorf("mixed users: code %d, %q", r.Code, r.Stdout)
	}
}

func TestOptions(t *testing.T) {
	r := bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: id") {
		t.Errorf("--help: code %d, %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "id (wintools) 0.1\n" {
		t.Errorf("--version: code %d, %q", r.Code, r.Stdout)
	}
	if a, b := runOK(t, "-a"), runOK(t); a != b {
		t.Errorf("-a changed output: %q vs %q", a, b)
	}
}

func TestRID(t *testing.T) {
	cases := map[string]uint32{
		"S-1-5-21-1-2-3-1001": 1001, "S-1-1-0": 0, "S-1-5-32-544": 544, "S-1-5-18": 18, "bogus": 0, "S-1-5-x": 0,
	}
	for in, want := range cases {
		if got := rid(in); got != want {
			t.Errorf("rid(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestFormat(t *testing.T) {
	id := identity{
		user:  account{"S-1-5-21-9-1001", 1001, "alice"},
		group: account{"S-1-5-21-9-513", 513, "None"},
		groups: []account{
			{"S-1-1-0", 0, "Everyone"},
			{"S-1-5-32-544", 544, "Administrators"},
			{"S-1-5-99", 99, ""},
		},
	}
	cases := []struct {
		o    options
		want string
	}{
		{options{}, "uid=1001(alice) gid=513(None) groups=513(None),0(Everyone),544(Administrators),99\n"},
		{options{only: 'u'}, "1001\n"},
		{options{only: 'u', name: true}, "alice\n"},
		{options{only: 'g', name: true}, "None\n"},
		{options{only: 'G'}, "513 0 544 99\n"},
		{options{only: 'G', name: true}, "None Everyone Administrators 99\n"},
		{options{only: 'G', zero: true}, "513\x000\x00544\x0099\x00"},
	}
	for _, c := range cases {
		if got := format(id, c.o); got != c.want {
			t.Errorf("format(%+v) = %q, want %q", c.o, got, c.want)
		}
	}
}

func TestDedupe(t *testing.T) {
	p := account{"S-1", 1, "p"}
	got := dedupe(p, []account{{"S-1", 1, "p"}, {"S-2", 0, "a"}, {"S-3", 0, "b"}, {"S-2", 0, "a"}})
	if len(got) != 2 || got[0].sid != "S-2" || got[1].sid != "S-3" {
		t.Errorf("dedupe = %+v", got)
	}
}
