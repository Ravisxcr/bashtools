// unzip - list, test and extract files from a zip archive (a subset of
// Info-ZIP unzip).
package main

import (
	"archive/zip"
	"bufio"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const usage = `Usage: unzip [-l|-v|-t|-p|-Z1] [-o|-n] [-j] [-q] [-C] [-d DIR] ARCHIVE[.zip]
             [MEMBER...] [-x XMEMBER...]
Extract, list or test the files in ARCHIVE (a subset of Info-ZIP unzip).
Default action: extract all files (or the MEMBERs given) into the current
directory. If ARCHIVE is not found, ARCHIVE.zip and ARCHIVE.ZIP are tried.

  -l        list files (Length, Date, Time, Name)
  -v        verbose listing (method, sizes, ratio, CRC-32); alone: version
  -t        test archive data (CRC check)
  -p        extract files to standard output, no messages
  -Z1       list file names only, one per line
  -o        overwrite existing files without prompting
  -n        never overwrite existing files
  -j        junk paths: extract all files into one directory
  -q        quiet mode (-qq: quieter)
  -C        match MEMBER and XMEMBER patterns case-insensitively
  -d DIR    extract into DIR (created if missing)
  -x XMEMBER...  exclude the following MEMBER patterns
  -h, --help     display this help and exit
      --version  output version information and exit

Options may also follow ARCHIVE (e.g. "unzip a.zip -d out"). MEMBER patterns
use wildcards: * (any characters, including '/'), ? (one character) and
[...] (a set; [!...] negates). Matching is case-sensitive unless -C.

When a file exists and neither -o nor -n is given, unzip asks
  replace FILE? [y]es, [n]o, [A]ll, [N]one, [r]ename:
reading the answer from standard input (end of input means [N]one).

Safety: entries with absolute paths, drive letters or UNC prefixes, entries
whose path escapes the target directory through "..", and names Windows
cannot represent safely (device names such as CON or NUL, ':' streams,
trailing dots or spaces, characters <>"|?*) are skipped with a warning.
Existing symbolic links and junctions inside the target directory are never
followed: a link where a directory is needed is an error, and a link where
a file is written is replaced by the file. Modification times of files and
directories are restored. Encryption, Zip64 spanning and archive comments
are not supported.

Exit status: 0 success, 1 warnings (some files skipped), 2 data errors (bad
CRC, corrupt entry), 3 unreadable archive, 9 archive not found, 10 invalid
options, 11 no matching files, 50 disk full.
`

const (
	exitOK      = 0
	exitWarn    = 1
	exitErr     = 2
	exitBadZip  = 3
	exitNoZip   = 9
	exitNoMatch = 11
	exitDisk    = 50
	exitParm    = 10
)

type options struct {
	mode      byte // 'x' extract, 'l', 'v', 't', 'p', 'Z'
	overwrite int  // 0 ask, 1 always, -1 never
	junk      bool
	quiet     int
	fold      bool
	dir       string
	dirSet    bool
	archive   string
	members   []string
	excludes  []string
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// severity orders exit codes so the worst one wins.
func severity(c int) int {
	switch c {
	case exitOK:
		return 0
	case exitWarn:
		return 1
	case exitNoMatch:
		return 2
	case exitErr:
		return 3
	case exitBadZip:
		return 4
	case exitDisk:
		return 5
	}
	return 6
}

type unzipper struct {
	o      options
	out    *bufio.Writer
	stderr io.Writer
	in     *bufio.Reader
	status int
	disp   string // archive name for messages
}

func (u *unzipper) set(code int) {
	if severity(code) > severity(u.status) {
		u.status = code
	}
}

func (u *unzipper) warnf(format string, a ...any) {
	u.out.Flush()
	fmt.Fprintf(u.stderr, format, a...)
}

func (u *unzipper) say(level int, format string, a ...any) {
	if u.o.quiet < level {
		fmt.Fprintf(u.out, format, a...)
	}
}

func parseArgs(args []string) (options, string, int) {
	o := options{mode: 'x'}
	excl := false
	bad := func(msg string) (options, string, int) {
		return o, fmt.Sprintf("unzip: %s\nTry 'unzip -h' for more information.\n", msg), exitParm
	}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			for _, a := range args {
				switch {
				case o.archive == "":
					o.archive = a
				case excl:
					o.excludes = append(o.excludes, a)
				default:
					o.members = append(o.members, a)
				}
			}
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			switch {
			case o.archive == "":
				o.archive = arg
			case excl:
				o.excludes = append(o.excludes, arg)
			default:
				o.members = append(o.members, arg)
			}
		case strings.HasPrefix(arg, "--"):
			switch arg {
			case "--help":
				return o, usage, -1
			case "--version":
				return o, "unzip (wintools) 0.1\n", -1
			}
			return bad(fmt.Sprintf("unrecognized option '%s'", arg))
		default:
			excl = false
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'l', 'v', 't', 'p':
					o.mode = ch
				case 'Z':
					if i+1 < len(short) && short[i+1] == '1' {
						i++
					} else if i+1 == len(short) && len(args) > 0 && args[0] == "-1" {
						args = args[1:]
					} else {
						return bad("only the -Z1 form of zipinfo mode is supported")
					}
					o.mode = 'Z'
				case 'o':
					o.overwrite = 1
				case 'n':
					o.overwrite = -1
				case 'j':
					o.junk = true
				case 'q':
					o.quiet++
				case 'C':
					o.fold = true
				case 'h':
					return o, usage, -1
				case 'x':
					excl = true
				case 'd':
					v := short[i+1:]
					i = len(short)
					if v == "" {
						if len(args) == 0 {
							return bad("option requires an argument -- 'd'")
						}
						v, args = args[0], args[1:]
					}
					o.dir, o.dirSet = v, true
				default:
					return bad(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}
	if o.archive == "" {
		if o.mode == 'v' {
			return o, "unzip (wintools) 0.1\n", -1
		}
		return o, usage, -1
	}
	return o, "", 0
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	o, msg, code := parseArgs(args)
	if code < 0 {
		fmt.Fprint(stdout, msg)
		return 0
	}
	if code > 0 {
		fmt.Fprint(stderr, msg)
		return code
	}
	u := &unzipper{o: o, out: bufio.NewWriterSize(stdout, 64*1024), stderr: stderr, in: bufio.NewReader(stdin)}
	defer u.out.Flush()

	zr, name, code := u.open()
	if zr == nil {
		return code
	}
	defer zr.Close()
	u.disp = name

	sel, matched, xmatched := u.selectFiles(zr.File)
	switch o.mode {
	case 'l':
		u.list(sel)
	case 'v':
		u.verbose(sel)
	case 'Z':
		for _, f := range sel {
			fmt.Fprintln(u.out, f.Name)
		}
	case 't':
		u.test(sel)
	case 'p':
		u.pipe(sel)
	default:
		u.extract(zr.File, sel)
	}
	for i, m := range o.members {
		if !matched[i] {
			u.warnf("caution: filename not matched:  %s\n", m)
			u.set(exitNoMatch)
		}
	}
	for i, x := range o.excludes {
		if !xmatched[i] {
			u.warnf("caution: excluded filename not matched:  %s\n", x)
		}
	}
	return u.status
}

// open finds and opens the archive, trying .zip and .ZIP suffixes.
func (u *unzipper) open() (*zip.ReadCloser, string, int) {
	base := u.o.archive
	tries := []string{base, base + ".zip", base + ".ZIP"}
	for _, n := range tries {
		fi, err := os.Stat(n)
		if err != nil || fi.IsDir() {
			continue
		}
		zr, err := zip.OpenReader(n)
		if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
			if zr != nil {
				zr.Close()
			}
			if u.o.mode != 'p' && u.o.mode != 'Z' {
				u.say(1, "Archive:  %s\n", n)
			}
			if errors.Is(err, zip.ErrFormat) {
				u.warnf("  End-of-central-directory signature not found.  Either this file is not\n" +
					"  a zipfile, or it constitutes one disk of a multi-part archive.\n")
				u.warnf("unzip:  cannot find zipfile directory in %s\n", n)
			} else {
				u.warnf("unzip:  error reading %s: %v\n", n, err)
			}
			return nil, n, exitBadZip
		}
		return zr, n, 0
	}
	u.warnf("unzip:  cannot find or open %s, %s.zip or %s.ZIP.\n", base, base, base)
	return nil, base, exitNoZip
}

// selectFiles applies MEMBER and -x patterns. It also reports which
// patterns matched at least one entry.
func (u *unzipper) selectFiles(files []*zip.File) (sel []*zip.File, matched, xmatched []bool) {
	matched = make([]bool, len(u.o.members))
	xmatched = make([]bool, len(u.o.excludes))
	for _, f := range files {
		in := len(u.o.members) == 0
		for i, m := range u.o.members {
			if wildMatch(m, f.Name, u.o.fold) {
				matched[i], in = true, true
			}
		}
		if !in {
			continue
		}
		for i, x := range u.o.excludes {
			if wildMatch(x, f.Name, u.o.fold) {
				xmatched[i], in = true, false
			}
		}
		if in {
			sel = append(sel, f)
		}
	}
	return sel, matched, xmatched
}

// wildMatch reports whether name matches the Info-ZIP style pattern: *
// matches any run of characters (including '/'), ? one character, [...] a
// set with ranges, [!...] or [^...] its complement. A backslash in the
// pattern is a path separator, as on Windows.
func wildMatch(pattern, name string, fold bool) bool {
	pattern = strings.ReplaceAll(pattern, `\`, "/")
	if fold {
		pattern, name = strings.ToLower(pattern), strings.ToLower(name)
	}
	p, s := []rune(pattern), []rune(name)
	var starP, starS = -1, 0
	pi, si := 0, 0
	for si < len(s) {
		if pi < len(p) {
			switch p[pi] {
			case '*':
				starP, starS = pi, si
				pi++
				continue
			case '?':
				pi++
				si++
				continue
			case '[':
				if ok, next, valid := matchSet(p, pi, s[si]); valid {
					if ok {
						pi, si = next, si+1
						continue
					}
				} else if s[si] == '[' {
					pi++
					si++
					continue
				}
			default:
				if p[pi] == s[si] {
					pi++
					si++
					continue
				}
			}
		}
		if starP >= 0 {
			starS++
			pi, si = starP+1, starS
			continue
		}
		return false
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// matchSet matches c against the set starting at p[i] == '['. valid is
// false when the set is unterminated (then '[' is literal).
func matchSet(p []rune, i int, c rune) (ok bool, next int, valid bool) {
	j := i + 1
	neg := false
	if j < len(p) && (p[j] == '!' || p[j] == '^') {
		neg = true
		j++
	}
	first := true
	for j < len(p) && (first || p[j] != ']') {
		first = false
		lo := p[j]
		hi := lo
		if j+2 < len(p) && p[j+1] == '-' && p[j+2] != ']' {
			hi = p[j+2]
			j += 2
		}
		if lo <= c && c <= hi {
			ok = true
		}
		j++
	}
	if j >= len(p) {
		return false, 0, false
	}
	return ok != neg, j + 1, true
}

// modTime returns the entry's modification time in local time. Entries
// without an extended timestamp carry MS-DOS local time, which archive/zip
// reports as if it were UTC.
func modTime(f *zip.File) time.Time {
	t := f.Modified
	if t.IsZero() {
		return t
	}
	if t.Location() == time.UTC {
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.Local)
	}
	return t.Local()
}

func dateTime(f *zip.File) (string, string) {
	t := modTime(f)
	if t.IsZero() {
		return "1980-00-00", "00:00"
	}
	return t.Format("2006-01-02"), t.Format("15:04")
}

func plural(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

func (u *unzipper) list(sel []*zip.File) {
	u.say(1, "Archive:  %s\n", u.disp)
	u.say(2, "  Length      Date    Time    Name\n---------  ---------- -----   ----\n")
	var total uint64
	for _, f := range sel {
		d, t := dateTime(f)
		fmt.Fprintf(u.out, "%9d  %s %s   %s\n", f.UncompressedSize64, d, t, f.Name)
		total += f.UncompressedSize64
	}
	u.say(2, "---------                     -------\n%9d                     %s\n", total, plural(len(sel)))
}

func methodName(f *zip.File) string {
	switch f.Method {
	case zip.Store:
		return "Stored"
	case zip.Deflate:
		return "Defl:" + string("NXFS"[(f.Flags>>1)&3])
	}
	return fmt.Sprintf("Unk:%03d", f.Method)
}

func ratio(usize, csize uint64) int {
	if usize == 0 || csize >= usize {
		return 0
	}
	return int((usize - csize) * 100 / usize)
}

func (u *unzipper) verbose(sel []*zip.File) {
	u.say(1, "Archive:  %s\n", u.disp)
	u.say(2, " Length   Method    Size  Cmpr    Date    Time   CRC-32   Name\n"+
		"--------  ------  ------- ---- ---------- ----- --------  ----\n")
	var tu, tc uint64
	for _, f := range sel {
		d, t := dateTime(f)
		fmt.Fprintf(u.out, "%8d  %-6s %8d %3d%% %s %s %08x  %s\n",
			f.UncompressedSize64, methodName(f), f.CompressedSize64, ratio(f.UncompressedSize64, f.CompressedSize64),
			d, t, f.CRC32, f.Name)
		tu += f.UncompressedSize64
		tc += f.CompressedSize64
	}
	u.say(2, "--------          -------  ---                            -------\n"+
		"%8d         %8d %3d%%                            %s\n", tu, tc, ratio(tu, tc), plural(len(sel)))
}

// readEntry copies the data of f to w and checks the CRC. It returns a
// description of a data error (or "" when the data is good) and any error
// writing to w.
func readEntry(f *zip.File, w io.Writer) (dataErr string, werr error) {
	if f.Flags&1 != 0 {
		return "encrypted (not supported)", nil
	}
	rc, err := f.Open()
	if err != nil {
		if errors.Is(err, zip.ErrAlgorithm) {
			return fmt.Sprintf("unsupported compression method %d", f.Method), nil
		}
		return err.Error(), nil
	}
	defer rc.Close()
	h := crc32.NewIEEE()
	buf := make([]byte, 64*1024)
	for {
		n, rerr := rc.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			if w != nil {
				if _, err := w.Write(buf[:n]); err != nil {
					return "", err
				}
			}
		}
		if rerr == io.EOF {
			return "", nil
		}
		if rerr != nil {
			if errors.Is(rerr, zip.ErrChecksum) {
				return fmt.Sprintf("bad CRC %08x  (should be %08x)", h.Sum32(), f.CRC32), nil
			}
			return "invalid compressed data (" + rerr.Error() + ")", nil
		}
	}
}

func (u *unzipper) test(sel []*zip.File) {
	u.say(1, "Archive:  %s\n", u.disp)
	errs := 0
	for _, f := range sel {
		de, _ := readEntry(f, nil)
		if de == "" {
			u.say(1, "    testing: %-22s   OK\n", f.Name)
			continue
		}
		u.say(1, "    testing: %-22s   ", f.Name)
		u.out.Flush()
		if u.o.quiet > 0 {
			fmt.Fprintf(u.stderr, "%s  ", f.Name)
		}
		fmt.Fprintln(u.stderr, de)
		if f.Flags&1 != 0 || strings.HasPrefix(de, "unsupported") {
			u.set(exitWarn)
		} else {
			errs++
			u.set(exitErr)
		}
	}
	if errs > 0 {
		u.warnf("At least one error was detected in %s.\n", u.disp)
		return
	}
	if len(sel) == 0 && len(u.o.members) == 0 {
		u.warnf("warning [%s]:  zipfile is empty\n", u.disp)
		u.set(exitWarn)
		return
	}
	if len(sel) > 0 {
		u.say(2, "No errors detected in compressed data of %s.\n", u.disp)
	}
}

func (u *unzipper) pipe(sel []*zip.File) {
	for _, f := range sel {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		de, werr := readEntry(f, u.out)
		if werr != nil {
			u.warnf("unzip:  write error: %v\n", werr)
			u.set(exitDisk)
			return
		}
		if de != "" {
			u.warnf("%s  %s\n", f.Name, de)
			u.set(exitErr)
		}
	}
}

// ---- extraction ----

var reserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}

func init() {
	for _, d := range []string{"COM", "LPT"} {
		for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3"} {
			reserved[d+n] = true
		}
	}
}

// safeName validates an entry name and returns its cleaned relative path
// (slash separated, no trailing slash). reason is non-empty when the entry
// must be skipped: "path traversal" or "invalid name". An empty rel with no
// reason means there is nothing to create (e.g. "./").
func safeName(name string) (rel, reason string) {
	n := strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(n, "/") || (len(n) >= 2 && n[1] == ':') {
		return "", "path traversal"
	}
	c := path.Clean(n)
	if c == ".." || strings.HasPrefix(c, "../") {
		return "", "path traversal"
	}
	if c == "." || c == "" {
		return "", ""
	}
	if !utf8.ValidString(c) {
		return "", "invalid name"
	}
	for _, r := range c {
		if r < 0x20 || strings.ContainsRune(`<>:"|?*`, r) {
			return "", "invalid name"
		}
	}
	for _, comp := range strings.Split(c, "/") {
		if strings.HasSuffix(comp, ".") || strings.HasSuffix(comp, " ") {
			return "", "invalid name"
		}
		base := comp
		if i := strings.IndexByte(base, '.'); i >= 0 {
			base = base[:i]
		}
		if reserved[strings.ToUpper(strings.TrimRight(base, " "))] {
			return "", "invalid name"
		}
	}
	return c, ""
}

func isLink(fi fs.FileInfo) bool {
	return fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

var errLink = errors.New("refusing to follow symbolic link or junction")

// ensureDir creates root/rel one component at a time, refusing to pass
// through links. It reports whether the final directory was created.
func ensureDir(root, rel string) (bool, error) {
	if rel == "" {
		return false, nil
	}
	cur := root
	created := false
	for _, comp := range strings.Split(rel, "/") {
		cur = filepath.Join(cur, comp)
		created = false
		for attempt := 0; ; attempt++ {
			fi, err := os.Lstat(cur)
			if err == nil {
				if isLink(fi) {
					return false, &fs.PathError{Op: "mkdir", Path: cur, Err: errLink}
				}
				if !fi.IsDir() {
					return false, &fs.PathError{Op: "mkdir", Path: cur, Err: errors.New("not a directory")}
				}
				break
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
			if err := os.Mkdir(cur, 0o755); err != nil {
				if errors.Is(err, fs.ErrExist) && attempt == 0 {
					continue
				}
				return false, err
			}
			created = true
			break
		}
	}
	return created, nil
}

func isDiskFull(err error) bool {
	var en syscall.Errno
	if errors.As(err, &en) {
		return en == 112 || en == 39 // ERROR_DISK_FULL, ERROR_HANDLE_DISK_FULL
	}
	return false
}

func errText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "No such file or directory"
	case errors.Is(err, fs.ErrPermission):
		return "Permission denied"
	}
	return err.Error()
}

type dirTime struct {
	path string
	t    time.Time
}

func (u *unzipper) display(rel string) string {
	if !u.o.dirSet {
		return rel
	}
	d := strings.TrimRight(filepath.ToSlash(u.o.dir), "/")
	if d == "" {
		return "/" + rel
	}
	return d + "/" + rel
}

// ask prompts for an existing file. It returns 'y', 'n', or 'r' (with the
// new name).
func (u *unzipper) ask(disp string) (byte, string) {
	for {
		fmt.Fprintf(u.out, "replace %s? [y]es, [n]o, [A]ll, [N]one, [r]ename: ", disp)
		u.out.Flush()
		line, err := u.in.ReadString('\n')
		ans := strings.TrimSpace(line)
		if err != nil && ans == "" {
			fmt.Fprintf(u.out, "(EOF or read error, treating as \"[N]one\" ...)\n")
			u.o.overwrite = -1
			return 'n', ""
		}
		switch ans {
		case "y", "Y":
			return 'y', ""
		case "n":
			return 'n', ""
		case "A":
			u.o.overwrite = 1
			return 'y', ""
		case "N":
			u.o.overwrite = -1
			return 'n', ""
		case "r", "R":
			fmt.Fprint(u.out, "new name: ")
			u.out.Flush()
			nn, _ := u.in.ReadString('\n')
			nn = strings.TrimRight(nn, "\r\n")
			if nn == "" {
				return 'n', ""
			}
			return 'r', nn
		}
		fmt.Fprintf(u.out, "error:  invalid response [%s]\n", ans)
	}
}

func (u *unzipper) extract(all, sel []*zip.File) {
	root := "."
	if u.o.dirSet {
		root = u.o.dir
		if root == "" {
			root = "."
		}
	}
	u.say(1, "Archive:  %s\n", u.disp)
	if len(all) == 0 {
		u.warnf("warning [%s]:  zipfile is empty\n", u.disp)
		u.set(exitWarn)
		return
	}
	if len(sel) == 0 {
		return
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		u.warnf("checkdir:  cannot create extraction directory: %s\n           %s\n", u.o.dir, errText(err))
		u.set(exitBadZip)
		return
	}
	var dirs []dirTime
	for _, f := range sel {
		rel, reason := safeName(f.Name)
		if reason != "" {
			u.warnf("warning: skipped %q (%s)\n", f.Name, reason)
			u.set(exitWarn)
			continue
		}
		if rel == "" {
			continue
		}
		isDir := strings.HasSuffix(strings.ReplaceAll(f.Name, `\`, "/"), "/") || f.FileInfo().IsDir()
		if isDir {
			if u.o.junk {
				continue
			}
			created, err := ensureDir(root, rel)
			if err != nil {
				u.warnf("checkdir error:  cannot create %s\n                 %s\n", u.display(rel), errText(err))
				u.set(exitWarn)
				continue
			}
			if created {
				u.say(1, "   creating: %s/\n", u.display(rel))
			}
			if t := modTime(f); !t.IsZero() {
				dirs = append(dirs, dirTime{filepath.Join(root, filepath.FromSlash(rel)), t})
			}
			continue
		}
		if u.o.junk {
			rel = path.Base(rel)
		}
		if !u.extractFile(f, root, rel) {
			break
		}
	}
	// Directory times last (deepest first), since creating files inside a
	// directory updates its mtime.
	sort.SliceStable(dirs, func(i, j int) bool { return len(dirs[i].path) > len(dirs[j].path) })
	for _, d := range dirs {
		os.Chtimes(d.path, d.t, d.t)
	}
}

// extractFile writes one file entry. It returns false to abort extraction
// (disk full).
func (u *unzipper) extractFile(f *zip.File, root, rel string) bool {
	if f.Flags&1 != 0 {
		u.warnf("   skipping: %s  encrypted (not supported)\n", u.display(rel))
		u.set(exitWarn)
		return true
	}
	if f.Method != zip.Store && f.Method != zip.Deflate {
		u.warnf("   skipping: %s  unsupported compression method %d\n", u.display(rel), f.Method)
		u.set(exitWarn)
		return true
	}
	for {
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		if _, err := ensureDir(root, dir); err != nil {
			u.warnf("checkdir error:  cannot create %s\n                 %s\n                 unable to process %s.\n",
				u.display(dir), errText(err), u.display(rel))
			u.set(exitWarn)
			return true
		}
		target := filepath.Join(root, filepath.FromSlash(rel))
		fi, err := os.Lstat(target)
		exists := err == nil
		if exists && fi.IsDir() && !isLink(fi) {
			u.warnf("error:  cannot create %s\n        Is a directory\n", u.display(rel))
			u.set(exitWarn)
			return true
		}
		if exists {
			ans := byte('y')
			newName := ""
			switch u.o.overwrite {
			case -1:
				ans = 'n'
			case 0:
				ans, newName = u.ask(u.display(rel))
			}
			if ans == 'n' {
				return true
			}
			if ans == 'r' {
				nr, reason := safeName(newName)
				if reason != "" || nr == "" {
					if reason == "" {
						reason = "invalid name"
					}
					u.warnf("warning: skipped %q (%s)\n", newName, reason)
					u.set(exitWarn)
					return true
				}
				rel = nr
				continue
			}
			if isLink(fi) {
				// Replace the link itself; never write through it.
				if err := os.Remove(target); err != nil {
					u.warnf("error:  cannot delete old %s\n        %s\n", u.display(rel), errText(err))
					u.set(exitWarn)
					return true
				}
				exists = false
			} else if fi.Mode().Perm()&0o200 == 0 {
				os.Chmod(target, 0o666)
			}
		}
		flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
		if exists {
			flags = os.O_WRONLY | os.O_TRUNC
		}
		out, err := os.OpenFile(target, flags, 0o666)
		if err != nil {
			u.warnf("error:  cannot create %s\n        %s\n", u.display(rel), errText(err))
			u.set(exitWarn)
			return true
		}
		if f.Method == zip.Store {
			u.say(1, " extracting: %s\n", u.display(rel))
		} else {
			u.say(1, "  inflating: %s\n", u.display(rel))
		}
		bw := bufio.NewWriterSize(out, 64*1024)
		de, werr := readEntry(f, bw)
		if werr == nil {
			werr = bw.Flush()
		}
		if cerr := out.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			if isDiskFull(werr) {
				u.warnf("%s:  write error (disk full?).\n", u.display(rel))
				u.set(exitDisk)
				return false
			}
			u.warnf("%s:  write error: %s\n", u.display(rel), errText(werr))
			u.set(exitErr)
			return true
		}
		if de != "" {
			u.warnf("%s  %s\n", u.display(rel), de)
			u.set(exitErr)
			return true
		}
		if t := modTime(f); !t.IsZero() {
			os.Chtimes(target, t, t)
		}
		return true
	}
}
