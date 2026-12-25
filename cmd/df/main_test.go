package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"wintools/internal/testutil"
)

var bin *testutil.Bin

func TestMain(m *testing.M) {
	bin = testutil.MustBuild("df")
	code := m.Run()
	bin.Close()
	os.Exit(code)
}

func TestParseBlockSize(t *testing.T) {
	cases := []struct {
		in    string
		n     int64
		label string
	}{
		{"1K", 1024, "1K"},
		{"K", 1024, "1K"},
		{"M", 1 << 20, "1M"},
		{"1KB", 1000, "1KB"},
		{"MiB", 1 << 20, "1MiB"},
		{"512", 512, "512"},
		{"4k", 4096, "4k"},
		{"2G", 2 << 30, "2G"},
	}
	for _, c := range cases {
		n, l, err := parseBlockSize(c.in)
		if err != nil || n != c.n || l != c.label {
			t.Errorf("parseBlockSize(%q) = %d %q %v", c.in, n, l, err)
		}
	}
	for _, bad := range []string{"", "0", "x", "1X", "1Kq", "-1"} {
		if _, _, err := parseBlockSize(bad); err == nil {
			t.Errorf("parseBlockSize(%q) accepted", bad)
		}
	}
}

func TestHelpers(t *testing.T) {
	cases := []struct {
		used, avail uint64
		want        string
	}{{0, 0, "-"}, {0, 10, "0%"}, {1, 99, "1%"}, {1, 199, "1%"}, {50, 50, "50%"}, {10, 0, "100%"}}
	for _, c := range cases {
		if got := usePercent(c.used, c.avail); got != c.want {
			t.Errorf("usePercent(%d,%d) = %q, want %q", c.used, c.avail, got, c.want)
		}
	}
	hs := map[uint64]string{0: "0", 1023: "1023", 1024: "1.0K", 1536: "1.5K", 10 * 1024: "10K", 1<<30 + 1: "1.1G", 10239: "10K"}
	for n, want := range hs {
		if got := humanSize(n, 1024); got != want {
			t.Errorf("humanSize(%d) = %q, want %q", n, got, want)
		}
	}
	if got := humanSize(1500, 1000); got != "1.5k" {
		t.Errorf("si: %q", got)
	}
	o := options{unit: 1024, unitLabel: "1K", total: true, printType: true}
	out := render([]volume{
		{fs: "C:", fstype: "NTFS", mount: `C:\`, total: 4096, free: 1024, avail: 1024, ready: true},
		{fs: "E:", fstype: "-", mount: `E:\`},
	}, &o)
	want := "Filesystem Type 1K-blocks Used Available Use% Mounted on\n" +
		"C:         NTFS         4    3         1  75% C:\\\n" +
		"E:         -            -    -         -    - E:\\\n" +
		"total      -            4    3         1  75% -\n"
	if out != want {
		t.Errorf("render:\n%s\nwant:\n%s", out, want)
	}
	if !(&options{local: true}).selected(volume{}) || (&options{local: true}).selected(volume{remote: true}) {
		t.Error("local filter")
	}
	if (&options{types: []string{"ntfs"}}).selected(volume{fstype: "FAT32"}) || !(&options{types: []string{"ntfs"}}).selected(volume{fstype: "NTFS"}) {
		t.Error("type filter")
	}
	if (&options{exclude: []string{"NTFS"}}).selected(volume{fstype: "NTFS"}) {
		t.Error("exclude filter")
	}
}

// tempDrive is the drive letter ("C:") of the test temp dir.
func tempDrive(t *testing.T) (string, string) {
	dir := t.TempDir()
	return dir, strings.ToUpper(filepath.VolumeName(dir))
}

func parseRows(t *testing.T, out string) [][]string {
	t.Helper()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	var rows [][]string
	for _, l := range lines {
		rows = append(rows, strings.Fields(l))
	}
	return rows
}

func TestDefaultListing(t *testing.T) {
	_, drive := tempDrive(t)
	r := bin.Run(t, testutil.Opts{})
	if r.Code != 0 {
		t.Fatalf("code %d %q", r.Code, r.Stderr)
	}
	rows := parseRows(t, r.Stdout)
	if !regexp.MustCompile(`^Filesystem\s+1K-blocks\s+Used\s+Available\s+Use%\s+Mounted on$`).MatchString(strings.Split(r.Stdout, "\n")[0]) {
		t.Errorf("header: %q", r.Stdout)
	}
	found := false
	for _, row := range rows[1:] {
		if len(row) != 6 {
			t.Errorf("row %q", row)
			continue
		}
		for _, n := range row[1:4] {
			if _, err := strconv.ParseUint(n, 10, 64); err != nil {
				t.Errorf("non-numeric %q in %q", n, row)
			}
		}
		if !strings.HasSuffix(row[4], "%") {
			t.Errorf("use%% %q", row[4])
		}
		if strings.EqualFold(row[0], drive) && strings.EqualFold(row[5], drive+`\`) {
			found = true
		}
	}
	if !found {
		t.Errorf("drive %s not listed:\n%s", drive, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "-a")
	if r.Code != 0 || len(parseRows(t, r.Stdout)) < len(rows) {
		t.Errorf("-a lists fewer rows: %q", r.Stdout)
	}
}

func TestFileOperand(t *testing.T) {
	dir, drive := tempDrive(t)
	f := testutil.WriteFile(t, dir, "f", "x")
	r := bin.Run(t, testutil.Opts{}, f, dir)
	rows := parseRows(t, r.Stdout)
	if r.Code != 0 || len(rows) != 3 || !strings.EqualFold(rows[1][0], drive) || !strings.EqualFold(rows[2][0], drive) {
		t.Errorf("file operand: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, filepath.Join(dir, "missing"), f)
	if r.Code != 1 || !strings.Contains(r.Stderr, "missing: No such file or directory") || len(parseRows(t, r.Stdout)) != 2 {
		t.Errorf("missing: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, filepath.Join(dir, "missing"))
	if r.Code != 1 || r.Stdout != "" {
		t.Errorf("only missing: %d %q", r.Code, r.Stdout)
	}
}

func TestUnitsAndColumns(t *testing.T) {
	dir, _ := tempDrive(t)
	kb := parseRows(t, bin.Run(t, testutil.Opts{}, dir).Stdout)[1]
	blocks1k, _ := strconv.ParseUint(kb[1], 10, 64)

	cases := []struct {
		args   []string
		header string
		col    int
		check  func(string) bool
	}{
		{[]string{"-k"}, "1K-blocks", 1, func(s string) bool { return s == kb[1] }},
		{[]string{"-BM"}, "1M-blocks", 1, func(s string) bool {
			n, err := strconv.ParseUint(s, 10, 64)
			return err == nil && n == (blocks1k*1024+(1<<20)-1)/(1<<20)
		}},
		{[]string{"--block-size=1KB"}, "1KB-blocks", 1, func(s string) bool { _, err := strconv.ParseUint(s, 10, 64); return err == nil }},
		{[]string{"-B", "512"}, "512-blocks", 1, func(s string) bool { _, err := strconv.ParseUint(s, 10, 64); return err == nil }},
		{[]string{"-h"}, "Size", 1, regexp.MustCompile(`^[0-9.]+[KMGTPE]?$`).MatchString},
		{[]string{"--human-readable"}, "Size", 1, regexp.MustCompile(`^[0-9.]+[KMGTPE]?$`).MatchString},
		{[]string{"-H"}, "Size", 1, regexp.MustCompile(`^[0-9.]+[kMGTPE]?$`).MatchString},
		{[]string{"--si"}, "Size", 1, regexp.MustCompile(`^[0-9.]+[kMGTPE]?$`).MatchString},
		{[]string{"-T"}, "Type", 1, regexp.MustCompile(`^[A-Za-z0-9-]+$`).MatchString},
		{[]string{"--print-type"}, "Type", 1, regexp.MustCompile(`^[A-Za-z0-9-]+$`).MatchString},
	}
	for _, c := range cases {
		r := bin.Run(t, testutil.Opts{}, append(c.args, dir)...)
		rows := parseRows(t, r.Stdout)
		if r.Code != 0 || len(rows) != 2 || rows[0][c.col] != c.header || !c.check(rows[1][c.col]) {
			t.Errorf("%q: %d %q %q", c.args, r.Code, r.Stdout, r.Stderr)
		}
	}
	env := append(os.Environ(), "DF_BLOCK_SIZE=1M")
	r := bin.Run(t, testutil.Opts{Env: env}, dir)
	if rows := parseRows(t, r.Stdout); rows[0][1] != "1M-blocks" {
		t.Errorf("DF_BLOCK_SIZE: %q", r.Stdout)
	}
}

func TestTotalAndFilters(t *testing.T) {
	dir, _ := tempDrive(t)
	r := bin.Run(t, testutil.Opts{}, "--total", dir)
	rows := parseRows(t, r.Stdout)
	if r.Code != 0 || len(rows) != 3 || rows[2][0] != "total" || rows[2][1] != rows[1][1] || rows[2][5] != "-" {
		t.Errorf("--total: %q", r.Stdout)
	}
	typ := parseRows(t, bin.Run(t, testutil.Opts{}, "-T", dir).Stdout)[1][1]
	for _, args := range [][]string{{"-t", typ}, {"--type=" + strings.ToLower(typ)}, {"-l"}, {"--local"}, {"-x", "bogusfs"}} {
		r = bin.Run(t, testutil.Opts{}, append(args, dir)...)
		if r.Code != 0 || len(parseRows(t, r.Stdout)) != 2 {
			t.Errorf("%q: %d %q %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}
	for _, args := range [][]string{{"-x", typ}, {"--exclude-type=" + typ}, {"-t", "bogusfs"}} {
		r = bin.Run(t, testutil.Opts{}, append(args, dir)...)
		if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, "no file systems processed") {
			t.Errorf("%q: %d %q %q", args, r.Code, r.Stdout, r.Stderr)
		}
	}
	r = bin.Run(t, testutil.Opts{}, "-t", "NTFS", "-x", "ntfs")
	if r.Code != 1 || !strings.Contains(r.Stderr, "both selected and excluded") {
		t.Errorf("select+exclude: %d %q", r.Code, r.Stderr)
	}
}

func TestOptionErrors(t *testing.T) {
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{[]string{"-z"}, "invalid option -- 'z'"},
		{[]string{"--bogus"}, "unrecognized option '--bogus'"},
		{[]string{"-B"}, "option requires an argument -- 'B'"},
		{[]string{"--block-size"}, "option '--block-size' requires an argument"},
	} {
		r := bin.Run(t, testutil.Opts{}, c.args...)
		if r.Code != 1 || !strings.Contains(r.Stderr, c.msg) || !strings.Contains(r.Stderr, "Try 'df --help'") {
			t.Errorf("%q: %d %q", c.args, r.Code, r.Stderr)
		}
	}
	r := bin.Run(t, testutil.Opts{}, "-B", "1X")
	if r.Code != 1 || r.Stderr != "df: invalid --block-size argument '1X'\n" {
		t.Errorf("-B 1X: %d %q", r.Code, r.Stderr)
	}
	r = bin.Run(t, testutil.Opts{}, "--help")
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Usage: df") {
		t.Errorf("--help: %d %q", r.Code, r.Stdout)
	}
	r = bin.Run(t, testutil.Opts{}, "--version")
	if r.Code != 0 || r.Stdout != "df (wintools) 0.1\n" {
		t.Errorf("--version: %d %q", r.Code, r.Stdout)
	}
	dir := t.TempDir()
	r = bin.Run(t, testutil.Opts{}, "--", dir)
	if r.Code != 0 || len(parseRows(t, r.Stdout)) != 2 {
		t.Errorf("--: %d %q", r.Code, r.Stdout)
	}
}
