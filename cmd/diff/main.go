// diff - compare files line by line (GNU diffutils style).
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const usage = `Usage: diff [OPTION]... FILE1 FILE2
Compare FILE1 and FILE2 line by line. FILE may be '-' for standard input.
If both are directories, compare the files they contain with the same name.
If only one is a directory, compare FILE with DIR/FILE.

Output format:
      (default)         normal diff
  -u, -U N, --unified[=N]   unified diff with N (default 3) lines of context
  -c, -C N, --context[=N]   context diff with N (default 3) lines of context
  -q, --brief           report only whether the files differ
  -s, --report-identical-files   report when two files are the same

Comparison:
  -i, --ignore-case             ignore case differences
  -w, --ignore-all-space        ignore all white space
  -b, --ignore-space-change     ignore changes in the amount of white space
  -B, --ignore-blank-lines      ignore changes that only insert or delete blank lines
      --strip-trailing-cr       strip trailing carriage return on input
  -a, --text                    treat all files as text

Directories:
  -r, --recursive       compare subdirectories recursively
  -N, --new-file        treat absent files (inside directories) as empty

      --help            display this help and exit
      --version         output version information and exit

Exit status is 0 if inputs are the same, 1 if different, 2 if trouble.
`

const (
	fmtNormal = iota
	fmtUnified
	fmtContext
)

type options struct {
	format                                        int
	context                                       int
	brief, recursive, report, text, newFile       bool
	ignoreCase, ignoreAllSpace, ignoreSpaceChange bool
	ignoreBlank, stripCR                          bool
}

var (
	out       = bufio.NewWriterSize(os.Stdout, 64*1024)
	status    = 0
	cmdline   string
	stdinData []byte
)

func setStatus(s int) {
	if s > status {
		status = s
	}
}

func errorf(format string, a ...any) {
	out.Flush()
	fmt.Fprintf(os.Stderr, "diff: "+format+"\n", a...)
	setStatus(2)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "diff: %s\nTry 'diff --help' for more information.\n", msg)
	os.Exit(2)
}

func main() {
	opt := &options{context: 3}
	var files, given []string
	args := os.Args[1:]

	ctxArg := func(name, val string, has bool) int {
		if !has {
			if len(args) == 0 {
				fatalUsage(fmt.Sprintf("option requires an argument -- '%s'", name))
			}
			val, args = args[0], args[1:]
		}
		n, err := strconv.Atoi(val)
		if err != nil || n < 0 {
			fatalUsage(fmt.Sprintf("invalid context length '%s'", val))
		}
		return n
	}

	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			files = append(files, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			files = append(files, arg)
		case strings.HasPrefix(arg, "--"):
			given = append(given, arg)
			name, val, has := strings.Cut(arg, "=")
			switch name {
			case "--unified":
				opt.format = fmtUnified
				if has {
					opt.context = ctxArg("unified", val, true)
				}
			case "--context":
				opt.format = fmtContext
				if has {
					opt.context = ctxArg("context", val, true)
				}
			case "--brief":
				opt.brief = true
			case "--recursive":
				opt.recursive = true
			case "--report-identical-files":
				opt.report = true
			case "--ignore-case":
				opt.ignoreCase = true
			case "--ignore-all-space":
				opt.ignoreAllSpace = true
			case "--ignore-space-change":
				opt.ignoreSpaceChange = true
			case "--ignore-blank-lines":
				opt.ignoreBlank = true
			case "--strip-trailing-cr":
				opt.stripCR = true
			case "--text":
				opt.text = true
			case "--new-file":
				opt.newFile = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("diff (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			given = append(given, arg)
			cl := arg[1:]
			for i := 0; i < len(cl); i++ {
				switch c := cl[i]; c {
				case 'u':
					opt.format = fmtUnified
				case 'c':
					opt.format = fmtContext
				case 'U', 'C':
					if c == 'U' {
						opt.format = fmtUnified
					} else {
						opt.format = fmtContext
					}
					rest := cl[i+1:]
					opt.context = ctxArg(string(c), rest, rest != "")
					i = len(cl)
				case 'q':
					opt.brief = true
				case 'r':
					opt.recursive = true
				case 's':
					opt.report = true
				case 'i':
					opt.ignoreCase = true
				case 'w':
					opt.ignoreAllSpace = true
				case 'b':
					opt.ignoreSpaceChange = true
				case 'B':
					opt.ignoreBlank = true
				case 'a':
					opt.text = true
				case 'N':
					opt.newFile = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}
	if len(files) != 2 {
		if len(files) == 0 {
			fatalUsage("missing operand after 'diff'")
		}
		if len(files) == 1 {
			fatalUsage(fmt.Sprintf("missing operand after '%s'", files[0]))
		}
		fatalUsage(fmt.Sprintf("extra operand '%s'", files[2]))
	}
	cmdline = strings.Join(given, " ")
	if cmdline != "" {
		cmdline += " "
	}

	comparePaths(files[0], files[1], opt, false)
	out.Flush()
	os.Exit(status)
}

func errText(err error) string {
	if os.IsNotExist(err) {
		return "No such file or directory"
	}
	if pe, ok := err.(*fs.PathError); ok {
		return pe.Err.Error()
	}
	return err.Error()
}

func joinPath(dir, name string) string {
	dir = filepath.ToSlash(dir)
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

func statPath(p string) (fs.FileInfo, error) {
	if p == "-" {
		return nil, nil
	}
	return os.Stat(p)
}

func kindName(fi fs.FileInfo) string {
	if fi != nil && fi.IsDir() {
		return "directory"
	}
	return "regular file"
}

// comparePaths compares two operands; nested is true inside a directory walk.
func comparePaths(a, b string, opt *options, nested bool) {
	sa, ea := statPath(a)
	sb, eb := statPath(b)
	if ea != nil {
		errorf("%s: %s", a, errText(ea))
	}
	if eb != nil {
		errorf("%s: %s", b, errText(eb))
	}
	if ea != nil || eb != nil {
		return
	}
	da, db := sa != nil && sa.IsDir(), sb != nil && sb.IsDir()
	switch {
	case da && db:
		compareDirs(a, b, opt)
	case da:
		comparePaths(joinPath(a, filepath.Base(b)), b, opt, nested)
	case db:
		comparePaths(a, joinPath(b, filepath.Base(a)), opt, nested)
	default:
		compareFiles(a, b, opt, nested)
	}
}

func compareDirs(a, b string, opt *options) {
	ea, err := os.ReadDir(a)
	if err != nil {
		errorf("%s: %s", a, errText(err))
		return
	}
	eb, err := os.ReadDir(b)
	if err != nil {
		errorf("%s: %s", b, errText(err))
		return
	}
	names := map[string][2]bool{}
	for _, e := range ea {
		v := names[e.Name()]
		v[0] = true
		names[e.Name()] = v
	}
	for _, e := range eb {
		v := names[e.Name()]
		v[1] = true
		names[e.Name()] = v
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)

	for _, n := range sorted {
		pa, pb := joinPath(a, n), joinPath(b, n)
		in := names[n]
		if !in[0] || !in[1] {
			present := pa
			if !in[0] {
				present = pb
			}
			if fi, err := os.Stat(present); opt.newFile && err == nil && !fi.IsDir() {
				if in[0] {
					compareFiles(pa, "", opt, true)
				} else {
					compareFiles("", pb, opt, true)
				}
				continue
			}
			dir := a
			if !in[0] {
				dir = b
			}
			out.WriteString(fmt.Sprintf("Only in %s: %s\n", filepath.ToSlash(dir), n))
			setStatus(1)
			continue
		}
		sa, ea := os.Stat(pa)
		sb, eb := os.Stat(pb)
		if ea != nil {
			errorf("%s: %s", pa, errText(ea))
			continue
		}
		if eb != nil {
			errorf("%s: %s", pb, errText(eb))
			continue
		}
		switch {
		case sa.IsDir() && sb.IsDir():
			if opt.recursive {
				compareDirs(pa, pb, opt)
			} else {
				fmt.Fprintf(out, "Common subdirectories: %s and %s\n", pa, pb)
			}
		case sa.IsDir() != sb.IsDir():
			fmt.Fprintf(out, "File %s is a %s while file %s is a %s\n", pa, kindName(sa), pb, kindName(sb))
			setStatus(1)
		default:
			compareFiles(pa, pb, opt, true)
		}
	}
}

// readInput loads a file; "" means an absent file treated as empty (-N).
func readInput(p string) ([]byte, error) {
	if p == "" {
		return nil, nil
	}
	if p == "-" {
		if stdinData == nil {
			d, err := io.ReadAll(os.Stdin)
			if err != nil {
				return nil, err
			}
			stdinData = append([]byte{}, d...)
		}
		return stdinData, nil
	}
	return os.ReadFile(p)
}

func isBinary(data []byte) bool {
	n := len(data)
	if n > 8000 {
		n = 8000
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}

func stamp(p string) string {
	t := time.Unix(0, 0)
	if p != "" && p != "-" {
		if fi, err := os.Stat(p); err == nil {
			t = fi.ModTime()
		}
	} else if p == "-" {
		t = time.Now()
	}
	return t.Format("2006-01-02 15:04:05.000000000 -0700")
}

func compareFiles(a, b string, opt *options, nested bool) {
	da, err := readInput(a)
	if err != nil {
		errorf("%s: %s", a, errText(err))
		return
	}
	db, err := readInput(b)
	if err != nil {
		errorf("%s: %s", b, errText(err))
		return
	}
	nameA, nameB := filepath.ToSlash(a), filepath.ToSlash(b)
	if a == "" {
		nameA = "/dev/null"
	}
	if b == "" {
		nameB = "/dev/null"
	}

	if !opt.text && (isBinary(da) || isBinary(db)) {
		if bytes.Equal(da, db) {
			if opt.report {
				fmt.Fprintf(out, "Files %s and %s are identical\n", nameA, nameB)
			}
			return
		}
		fmt.Fprintf(out, "Binary files %s and %s differ\n", nameA, nameB)
		setStatus(1)
		return
	}

	fa, fb := splitLines(da), splitLines(db)
	changes := computeChanges(fa, fb, opt)
	if len(changes) == 0 {
		if opt.report {
			fmt.Fprintf(out, "Files %s and %s are identical\n", nameA, nameB)
		}
		return
	}
	setStatus(1)
	if opt.brief {
		fmt.Fprintf(out, "Files %s and %s differ\n", nameA, nameB)
		return
	}
	if nested {
		fmt.Fprintf(out, "diff %s%s %s\n", cmdline, nameA, nameB)
	}
	switch opt.format {
	case fmtUnified:
		fmt.Fprintf(out, "--- %s\t%s\n+++ %s\t%s\n", nameA, stamp(a), nameB, stamp(b))
	case fmtContext:
		fmt.Fprintf(out, "*** %s\t%s\n--- %s\t%s\n", nameA, stamp(a), nameB, stamp(b))
	}
	writeDiff(out, fa, fb, changes, opt)
}

// ---- line handling ----

type lines struct {
	text []string
	noNL bool // last line lacks a trailing newline
}

func splitLines(data []byte) lines {
	if len(data) == 0 {
		return lines{}
	}
	s := string(data)
	noNL := !strings.HasSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\n")
	return lines{text: strings.Split(s, "\n"), noNL: noNL}
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\v' || c == '\f' || c == '\r'
}

func normalize(s string, opt *options) string {
	if opt.stripCR {
		s = strings.TrimSuffix(s, "\r")
	}
	if opt.ignoreCase {
		s = strings.ToLower(s)
	}
	switch {
	case opt.ignoreAllSpace:
		var sb strings.Builder
		for i := 0; i < len(s); i++ {
			if !isSpace(s[i]) {
				sb.WriteByte(s[i])
			}
		}
		return sb.String()
	case opt.ignoreSpaceChange:
		var sb strings.Builder
		sp := false
		for i := 0; i < len(s); i++ {
			if isSpace(s[i]) {
				sp = true
				continue
			}
			if sp {
				sb.WriteByte(' ')
				sp = false
			}
			sb.WriteByte(s[i])
		}
		return sb.String()
	}
	return s
}

type change struct{ a0, a1, b0, b1 int }

func computeChanges(fa, fb lines, opt *options) []change {
	ids := map[string]int{}
	intern := func(f lines) []int {
		out := make([]int, len(f.text))
		for i, l := range f.text {
			k := normalize(l, opt)
			if f.noNL && i == len(f.text)-1 {
				k += "\x00nonl"
			}
			id, ok := ids[k]
			if !ok {
				id = len(ids)
				ids[k] = id
			}
			out[i] = id
		}
		return out
	}
	ia, ib := intern(fa), intern(fb)
	delA, insB := diffSeq(ia, ib)

	var changes []change
	i, j := 0, 0
	n, m := len(ia), len(ib)
	for i < n || j < m {
		if i < n && j < m && !delA[i] && !insB[j] {
			i++
			j++
			continue
		}
		c := change{a0: i, b0: j}
		for i < n && delA[i] {
			i++
		}
		for j < m && insB[j] {
			j++
		}
		c.a1, c.b1 = i, j
		if opt.ignoreBlank && allBlank(fa.text[c.a0:c.a1]) && allBlank(fb.text[c.b0:c.b1]) {
			continue
		}
		changes = append(changes, c)
	}
	return changes
}

func allBlank(ls []string) bool {
	for _, l := range ls {
		if strings.TrimSpace(l) != "" {
			return false
		}
	}
	return true
}

// ---- output ----

func writeDiff(w io.Writer, fa, fb lines, changes []change, opt *options) {
	switch opt.format {
	case fmtUnified:
		writeUnified(w, fa, fb, changes, opt.context)
	case fmtContext:
		writeContext(w, fa, fb, changes, opt.context)
	default:
		writeNormal(w, fa, fb, changes)
	}
}

// emit writes one line with a prefix and the "no newline" marker if needed.
func emit(w io.Writer, prefix string, f lines, idx int) {
	fmt.Fprintf(w, "%s%s\n", prefix, f.text[idx])
	if f.noNL && idx == len(f.text)-1 {
		io.WriteString(w, "\\ No newline at end of file\n")
	}
}

func normalRange(lo, hi int) string {
	if hi-lo <= 0 {
		return strconv.Itoa(lo)
	}
	if hi-lo == 1 {
		return strconv.Itoa(lo + 1)
	}
	return fmt.Sprintf("%d,%d", lo+1, hi)
}

func writeNormal(w io.Writer, fa, fb lines, changes []change) {
	for _, c := range changes {
		op := "c"
		if c.a0 == c.a1 {
			op = "a"
		} else if c.b0 == c.b1 {
			op = "d"
		}
		fmt.Fprintf(w, "%s%s%s\n", normalRange(c.a0, c.a1), op, normalRange(c.b0, c.b1))
		for i := c.a0; i < c.a1; i++ {
			emit(w, "< ", fa, i)
		}
		if op == "c" {
			io.WriteString(w, "---\n")
		}
		for j := c.b0; j < c.b1; j++ {
			emit(w, "> ", fb, j)
		}
	}
}

type hunk struct {
	changes                    []change
	aStart, aEnd, bStart, bEnd int
}

// groupHunks merges changes whose gap is within 2*ctx lines.
func groupHunks(changes []change, na, ctx int) []hunk {
	var hunks []hunk
	for i := 0; i < len(changes); {
		j := i + 1
		for j < len(changes) && changes[j].a0-changes[j-1].a1 <= 2*ctx {
			j++
		}
		first, last := changes[i], changes[j-1]
		pre := min(ctx, first.a0)
		post := min(ctx, na-last.a1)
		hunks = append(hunks, hunk{
			changes: changes[i:j],
			aStart:  first.a0 - pre, aEnd: last.a1 + post,
			bStart: first.b0 - pre, bEnd: last.b1 + post,
		})
		i = j
	}
	return hunks
}

func unifiedRange(start, end int) string {
	n := end - start
	switch n {
	case 0:
		return fmt.Sprintf("%d,0", start)
	case 1:
		return strconv.Itoa(start + 1)
	}
	return fmt.Sprintf("%d,%d", start+1, n)
}

func writeUnified(w io.Writer, fa, fb lines, changes []change, ctx int) {
	for _, h := range groupHunks(changes, len(fa.text), ctx) {
		fmt.Fprintf(w, "@@ -%s +%s @@\n", unifiedRange(h.aStart, h.aEnd), unifiedRange(h.bStart, h.bEnd))
		ai := h.aStart
		for _, c := range h.changes {
			for ; ai < c.a0; ai++ {
				emit(w, " ", fa, ai)
			}
			for i := c.a0; i < c.a1; i++ {
				emit(w, "-", fa, i)
			}
			for j := c.b0; j < c.b1; j++ {
				emit(w, "+", fb, j)
			}
			ai = c.a1
		}
		for ; ai < h.aEnd; ai++ {
			emit(w, " ", fa, ai)
		}
	}
}

func contextRange(start, end int) string {
	switch end - start {
	case 0:
		return strconv.Itoa(start)
	case 1:
		return strconv.Itoa(start + 1)
	}
	return fmt.Sprintf("%d,%d", start+1, end)
}

func writeContext(w io.Writer, fa, fb lines, changes []change, ctx int) {
	for _, h := range groupHunks(changes, len(fa.text), ctx) {
		io.WriteString(w, "***************\n")
		hasA, hasB := false, false
		for _, c := range h.changes {
			hasA = hasA || c.a1 > c.a0
			hasB = hasB || c.b1 > c.b0
		}
		fmt.Fprintf(w, "*** %s ****\n", contextRange(h.aStart, h.aEnd))
		if hasA {
			ai := h.aStart
			for _, c := range h.changes {
				for ; ai < c.a0; ai++ {
					emit(w, "  ", fa, ai)
				}
				p := "- "
				if c.b1 > c.b0 {
					p = "! "
				}
				for i := c.a0; i < c.a1; i++ {
					emit(w, p, fa, i)
				}
				ai = c.a1
			}
			for ; ai < h.aEnd; ai++ {
				emit(w, "  ", fa, ai)
			}
		}
		fmt.Fprintf(w, "--- %s ----\n", contextRange(h.bStart, h.bEnd))
		if hasB {
			bi := h.bStart
			for _, c := range h.changes {
				for ; bi < c.b0; bi++ {
					emit(w, "  ", fb, bi)
				}
				p := "+ "
				if c.a1 > c.a0 {
					p = "! "
				}
				for j := c.b0; j < c.b1; j++ {
					emit(w, p, fb, j)
				}
				bi = c.b1
			}
			for ; bi < h.bEnd; bi++ {
				emit(w, "  ", fb, bi)
			}
		}
	}
}
