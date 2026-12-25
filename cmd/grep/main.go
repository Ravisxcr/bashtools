// grep - print lines that match patterns (GNU grep style, Go RE2 regexps).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: grep [OPTION]... PATTERNS [FILE]...
Search for PATTERNS in each FILE (standard input if none or -).

Pattern selection:
  -E, --extended-regexp    PATTERNS are extended regular expressions (default)
  -F, --fixed-strings      PATTERNS are strings
  -e, --regexp=PATTERNS    use PATTERNS for matching (may be repeated)
  -f, --file=FILE          take PATTERNS from FILE
  -i, --ignore-case        ignore case distinctions
  -w, --word-regexp        match only whole words
  -x, --line-regexp        match only whole lines
Output control:
  -c, --count              print only a count of matching lines per FILE
  -l, --files-with-matches print only names of FILEs with matches
  -L, --files-without-match print only names of FILEs without matches
  -m, --max-count=NUM      stop after NUM matching lines
  -n, --line-number        print line number with output lines
  -H, --with-filename      print file name with output lines
  -h, --no-filename        suppress the file name prefix
  -o, --only-matching      show only the matching parts of lines
  -q, --quiet              suppress all normal output
  -s, --no-messages        suppress error messages
  -v, --invert-match       select non-matching lines
File selection:
  -r, -R, --recursive      read all files under each directory
      --include=GLOB       search only files whose base name matches GLOB
      --exclude=GLOB       skip files whose base name matches GLOB
Context:
  -A NUM, --after-context=NUM    print NUM lines of trailing context
  -B NUM, --before-context=NUM   print NUM lines of leading context
  -C NUM, --context=NUM          print NUM lines of context
      --help               display this help and exit
      --version            output version information and exit

Patterns use Go (RE2) syntax; -E and -G are accepted and behave the same.
Wildcards in FILE are expanded. Exit status: 0 match, 1 no match, 2 error.
`

type options struct {
	fixed, icase, word, line           bool
	count, listMatch, listNoMatch      bool
	number, with, without, only, quiet bool
	noMsg, invert, recursive           bool
	maxCount                           int
	after, before                      int
	include, exclude                   []string
}

type result struct {
	re       *regexp.Regexp
	o        options
	out      *bufio.Writer
	showName bool
	anyMatch bool
	hadError bool
}

func main() {
	o := options{maxCount: -1}
	var patterns []string
	havePat := false
	var operands []string

	args := os.Args[1:]
	next := func(name string) string {
		if len(args) == 0 {
			fatalUsage(fmt.Sprintf("option requires an argument -- '%s'", name))
		}
		v := args[0]
		args = args[1:]
		return v
	}
	num := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			fatal(fmt.Sprintf("%s: invalid number", s))
		}
		return n
	}
	addPatterns := func(s string) {
		havePat = true
		patterns = append(patterns, strings.Split(s, "\n")...)
	}
	addFile := func(name string) {
		data, err := os.ReadFile(name)
		if err != nil {
			fatal(fmt.Sprintf("%s: %s", name, reason(err)))
		}
		havePat = true
		// An empty file has no patterns; a file holding one blank line has
		// one empty pattern, which matches every line.
		if len(data) > 0 {
			text := strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
			patterns = append(patterns, strings.Split(text, "\n")...)
		}
	}

	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			operands = append(operands, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			operands = append(operands, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			need := func() string {
				if hasVal {
					return val
				}
				return next(name)
			}
			switch name {
			case "extended-regexp", "basic-regexp", "perl-regexp":
			case "fixed-strings":
				o.fixed = true
			case "regexp":
				addPatterns(need())
			case "file":
				addFile(need())
			case "ignore-case":
				o.icase = true
			case "word-regexp":
				o.word = true
			case "line-regexp":
				o.line = true
			case "count":
				o.count = true
			case "files-with-matches":
				o.listMatch = true
			case "files-without-match":
				o.listNoMatch = true
			case "max-count":
				o.maxCount = num(need())
			case "line-number":
				o.number = true
			case "with-filename":
				o.with, o.without = true, false
			case "no-filename":
				o.without, o.with = true, false
			case "only-matching":
				o.only = true
			case "quiet", "silent":
				o.quiet = true
			case "no-messages":
				o.noMsg = true
			case "invert-match":
				o.invert = true
			case "recursive", "dereference-recursive":
				o.recursive = true
			case "include":
				o.include = append(o.include, need())
			case "exclude":
				o.exclude = append(o.exclude, need())
			case "after-context":
				o.after = num(need())
			case "before-context":
				o.before = num(need())
			case "context":
				o.after = num(need())
				o.before = o.after
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("grep (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i := 1; i < len(arg); i++ {
				c := arg[i]
				value := func() string {
					v := arg[i+1:]
					i = len(arg)
					if v == "" {
						return next(string(c))
					}
					return v
				}
				switch c {
				case 'E', 'G', 'P':
				case 'F':
					o.fixed = true
				case 'e':
					addPatterns(value())
				case 'f':
					addFile(value())
				case 'i', 'y':
					o.icase = true
				case 'w':
					o.word = true
				case 'x':
					o.line = true
				case 'c':
					o.count = true
				case 'l':
					o.listMatch = true
				case 'L':
					o.listNoMatch = true
				case 'm':
					o.maxCount = num(value())
				case 'n':
					o.number = true
				case 'H':
					o.with, o.without = true, false
				case 'h':
					o.without, o.with = true, false
				case 'o':
					o.only = true
				case 'q':
					o.quiet = true
				case 's':
					o.noMsg = true
				case 'v':
					o.invert = true
				case 'r', 'R':
					o.recursive = true
				case 'A':
					o.after = num(value())
				case 'B':
					o.before = num(value())
				case 'C':
					o.after = num(value())
					o.before = o.after
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}

	if !havePat {
		if len(operands) == 0 {
			fatalUsage("missing pattern")
		}
		addPatterns(operands[0])
		operands = operands[1:]
	}
	re, err := compile(patterns, o)
	if err != nil {
		fatal(err.Error())
	}

	var files []string
	if len(operands) == 0 {
		if o.recursive {
			files = []string{"."}
		} else {
			files = []string{"-"}
		}
	} else {
		files = fsutil.ExpandArgs(operands)
	}

	r := &result{re: re, o: o, out: bufio.NewWriterSize(os.Stdout, 64*1024)}
	r.showName = o.with || (!o.without && (len(files) > 1 || o.recursive))
	for _, f := range files {
		r.searchArg(f)
		if r.anyMatch && o.quiet {
			break
		}
	}
	r.out.Flush()
	switch {
	case r.hadError && !(o.quiet && r.anyMatch):
		os.Exit(2)
	case r.anyMatch:
		os.Exit(0)
	default:
		os.Exit(1)
	}
}

func compile(patterns []string, o options) (*regexp.Regexp, error) {
	if len(patterns) == 0 {
		// e.g. -f on an empty file: no pattern, so no line matches.
		return regexp.MustCompile(`[^\x00-\x{10FFFF}]`), nil
	}
	parts := make([]string, len(patterns))
	for i, p := range patterns {
		if o.fixed {
			p = regexp.QuoteMeta(p)
		}
		parts[i] = p
	}
	expr := "(?:" + strings.Join(parts, ")|(?:") + ")"
	switch {
	case o.line:
		expr = "^(?:" + expr + ")$"
	case o.word:
		expr = `\b(?:` + expr + `)\b`
	}
	if o.icase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	return re, nil
}

func (r *result) errorf(format string, a ...any) {
	r.hadError = true
	if !r.o.noMsg {
		r.out.Flush()
		fmt.Fprintf(os.Stderr, "grep: "+format+"\n", a...)
	}
}

func (r *result) searchArg(name string) {
	if name == "-" {
		r.searchReader(os.Stdin, "(standard input)")
		return
	}
	fi, err := os.Stat(name)
	if err != nil {
		r.errorf("%s: %s", name, reason(err))
		return
	}
	if !fi.IsDir() {
		r.searchFile(name)
		return
	}
	if !r.o.recursive {
		r.errorf("%s: Is a directory", name)
		return
	}
	filepath.WalkDir(name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			r.errorf("%s: %s", p, reason(err))
			return nil
		}
		if d.IsDir() {
			return nil
		}
		base := d.Name()
		if len(r.o.include) > 0 && !matchAny(r.o.include, base) {
			return nil
		}
		if matchAny(r.o.exclude, base) {
			return nil
		}
		r.searchFile(p)
		return nil
	})
}

func matchAny(globs []string, name string) bool {
	for _, g := range globs {
		if ok, _ := filepath.Match(g, name); ok {
			return true
		}
	}
	return false
}

func (r *result) searchFile(path string) {
	fh, err := os.Open(path)
	if err != nil {
		r.errorf("%s: %s", path, reason(err))
		return
	}
	defer fh.Close()
	r.searchReader(fh, path)
}

func (r *result) searchReader(in io.Reader, name string) {
	o := r.o
	br := bufio.NewReaderSize(in, 64*1024)
	prefix := func(n int, sep byte) string {
		var sb strings.Builder
		if r.showName {
			sb.WriteString(name)
			sb.WriteByte(sep)
		}
		if o.number {
			sb.WriteString(strconv.Itoa(n))
			sb.WriteByte(sep)
		}
		return sb.String()
	}

	var before []string // ring of pending leading-context lines
	var beforeNo []int
	afterLeft := 0
	lastPrinted := 0
	matches := 0
	lineNo := 0
	useContext := o.after > 0 || o.before > 0
	limitReached := o.maxCount == 0 // -m 0: read nothing

	for !limitReached || afterLeft > 0 {
		text, err := br.ReadString('\n')
		if err != nil && text == "" {
			if err != io.EOF {
				r.errorf("%s: %s", name, reason(err))
			}
			break
		}
		lineNo++
		text = strings.TrimSuffix(strings.TrimSuffix(text, "\n"), "\r")

		hit := r.re.MatchString(text) != o.invert
		if limitReached {
			// After the last allowed match, GNU prints trailing context up
			// to the next line that would have matched.
			if hit {
				break
			}
			r.out.WriteString(prefix(lineNo, '-') + text + "\n")
			lastPrinted = lineNo
			afterLeft--
		} else if hit {
			matches++
			r.anyMatch = true
			if o.quiet || o.listMatch || o.listNoMatch {
				break
			}
			if !o.count {
				if useContext && lastPrinted != 0 && lineNo-len(before) > lastPrinted+1 {
					r.out.WriteString("--\n")
				} else if useContext && lastPrinted == 0 && r.wroteAny() {
					r.out.WriteString("--\n")
				}
				for i, b := range before {
					r.out.WriteString(prefix(beforeNo[i], '-') + b + "\n")
				}
				before, beforeNo = before[:0], beforeNo[:0]
				if o.only && !o.invert {
					for _, m := range r.re.FindAllString(text, -1) {
						if m != "" {
							r.out.WriteString(prefix(lineNo, ':') + m + "\n")
						}
					}
				} else if !o.only {
					r.out.WriteString(prefix(lineNo, ':') + text + "\n")
				}
				r.markWrote()
				lastPrinted = lineNo
				afterLeft = o.after
			}
			if o.maxCount >= 0 && matches >= o.maxCount {
				limitReached = true
				if o.count {
					break
				}
			}
		} else if !o.count && useContext {
			if afterLeft > 0 {
				r.out.WriteString(prefix(lineNo, '-') + text + "\n")
				lastPrinted = lineNo
				afterLeft--
			} else if o.before > 0 {
				if len(before) == o.before {
					before, beforeNo = before[1:], beforeNo[1:]
				}
				before = append(before, text)
				beforeNo = append(beforeNo, lineNo)
			}
		}
		if err != nil {
			break
		}
	}

	switch {
	case o.quiet:
	case o.count:
		if r.showName {
			r.out.WriteString(name + ":")
		}
		r.out.WriteString(strconv.Itoa(matches) + "\n")
	case o.listMatch && matches > 0, o.listNoMatch && matches == 0:
		r.out.WriteString(name + "\n")
	}
}

var wrote bool

func (r *result) wroteAny() bool { return wrote }
func (r *result) markWrote()     { wrote = true }

func reason(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "grep: %s\n", msg)
	os.Exit(2)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "grep: %s\nUsage: grep [OPTION]... PATTERNS [FILE]...\nTry 'grep --help' for more information.\n", msg)
	os.Exit(2)
}
