// sed - stream editor for filtering and transforming text (GNU sed style).
//
// Regular expressions are POSIX BRE (or ERE with -E), translated to Go's
// regexp syntax and matched leftmost-longest like POSIX. Backreferences
// inside a regex (\1 in the pattern) are not supported by Go's engine and
// are rejected with an error; \1..\9 in the replacement work as usual.
//
// Line endings: Windows text files usually end lines with CRLF. Unless -b or
// -z is given, a CR just before the newline is removed from each input line
// before the script sees it, and output produced while that line is current
// is written with CRLF again. So 's/x$/y/' works on CRLF files, and editing
// a CRLF file with -i keeps it CRLF; LF files stay LF.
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

const usage = `Usage: sed [OPTION]... {script-only-if-no-other-script} [input-file]...

  -n, --quiet, --silent
                 suppress automatic printing of pattern space
  -e script, --expression=script
                 add the script to the commands to be executed
  -f script-file, --file=script-file
                 add the contents of script-file to the commands to be executed
  -i[SUFFIX], --in-place[=SUFFIX]
                 edit files in place (makes backup if SUFFIX supplied)
  -l N, --line-length=N
                 specify the desired line-wrap length for the 'l' command
      --posix
                 disable GNU extensions (only affects N at end of input)
  -E, -r, --regexp-extended
                 use extended regular expressions in the script
  -s, --separate
                 consider files as separate rather than as a single
                 continuous long stream
  -u, --unbuffered
                 flush output after every line
  -z, --null-data
                 separate lines by NUL characters
  -b, --binary
                 do not strip and restore CR before LF (see below)
      --help     display this help and exit
      --version  output version information and exit

If no -e, --expression, -f, or --file option is given, then the first
non-option argument is taken as the sed script to interpret.  All
remaining arguments are names of input files; if no input files are
specified, then the standard input is read.  Wildcards in file names
are expanded.

If SUFFIX contains '*', each '*' is replaced with the file's base name;
the backup goes next to the file unless SUFFIX also contains a directory
(e.g. -i 'bak/*', relative to the current directory).

Line endings: a CR before the newline of an input line is removed before
the script runs, and output for that line is written with CRLF again, so
CRLF files can be edited as if they were LF files and stay CRLF.  Use -b
to see and match the CR characters yourself.

Regular expressions are POSIX BRE (ERE with -E), matched leftmost-longest.
Backreferences inside a regex (e.g. /\(a\)\1/) are not supported.

Exit status: 0 success, 1 invalid command or syntax, 2 an input file could
not be opened, 4 an I/O error; q and Q can set another status.
`

type scriptPiece struct {
	text string
	file string // set for -f pieces
	expr int    // -e number otherwise
}

func main() {
	var pieces []scriptPiece
	var operands []string
	nexpr := 0
	inPlace, separate := false, false
	suffix := ""
	s := &sed{lineWrap: 70}
	s.posix = os.Getenv("POSIXLY_CORRECT") != ""

	addExpr := func(text string) {
		nexpr++
		pieces = append(pieces, scriptPiece{text: text, expr: nexpr})
	}
	addFile := func(name string) {
		var data []byte
		var err error
		if name == "-" {
			data, err = io.ReadAll(os.Stdin)
		} else {
			data, err = os.ReadFile(name)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "sed: couldn't open file %s: %s\n", name, reason(err))
			os.Exit(1)
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		text = strings.TrimSuffix(text, "\n")
		pieces = append(pieces, scriptPiece{text: text, file: name})
	}
	setWrap := func(v string) {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			fatalUsage(fmt.Sprintf("invalid line length: %s", v))
		}
		s.lineWrap = n
	}

	args := os.Args[1:]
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
			name, val, hasVal := strings.Cut(arg, "=")
			needVal := func() string {
				if hasVal {
					return val
				}
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
				}
				v := args[0]
				args = args[1:]
				return v
			}
			noVal := func() {
				if hasVal {
					fatalUsage(fmt.Sprintf("option '%s' doesn't allow an argument", name))
				}
			}
			switch name {
			case "--quiet", "--silent":
				noVal()
				s.quiet = true
			case "--expression":
				addExpr(needVal())
			case "--file":
				addFile(needVal())
			case "--in-place":
				inPlace, suffix = true, val
			case "--line-length":
				setWrap(needVal())
			case "--regexp-extended":
				noVal()
				s.ere = true
			case "--separate":
				noVal()
				separate = true
			case "--null-data", "--zero-terminated":
				noVal()
				s.zero = true
			case "--binary":
				noVal()
				s.binary = true
			case "--posix":
				noVal()
				s.posix = true
			case "--unbuffered":
				noVal()
				s.unbuffered = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("sed (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				ch := short[i]
				switch ch {
				case 'n':
					s.quiet = true
				case 'E', 'r':
					s.ere = true
				case 's':
					separate = true
				case 'z':
					s.zero = true
				case 'u':
					s.unbuffered = true
				case 'b':
					s.binary = true
				case 'i':
					inPlace, suffix = true, short[i+1:]
					i = len(short)
				case 'e', 'f', 'l':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", ch))
						}
						val = args[0]
						args = args[1:]
					}
					switch ch {
					case 'e':
						addExpr(val)
					case 'f':
						addFile(val)
					default:
						setWrap(val)
					}
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}

	if len(pieces) == 0 {
		if len(operands) == 0 {
			fatalUsage("no script specified")
		}
		addExpr(operands[0])
		operands = operands[1:]
	}

	// #n on the first line of the script acts like -n.
	if first := pieces[0].text; first == "#n" || strings.HasPrefix(first, "#n\n") {
		s.quiet = true
	}

	s.stdout = &output{w: bufio.NewWriterSize(os.Stdout, 64*1024)}
	s.stderr = &output{w: bufio.NewWriter(os.Stderr)}
	s.out = s.stdout
	s.wfiles = map[string]*output{}
	s.rfiles = map[string]*bufio.Reader{}

	texts := make([]string, len(pieces))
	for i, p := range pieces {
		texts[i] = p.text
	}
	src := strings.Join(texts, "\n")
	prog, perr := parseScript(src, s.ere, s.openW)
	if perr != nil {
		fmt.Fprintf(os.Stderr, "sed: %s%s\n", location(pieces, perr.pos), perr.msg)
		s.finish()
		os.Exit(1)
	}
	s.prog = prog
	s.fallback = lastRegex(prog)

	files := fsutil.ExpandArgs(operands)
	if len(files) == 0 {
		if inPlace {
			fmt.Fprintln(os.Stderr, "sed: no input files")
			os.Exit(1)
		}
		files = []string{"-"}
	}

	switch {
	case inPlace:
		for _, name := range files {
			if s.quit {
				break
			}
			s.editInPlace(name, suffix)
		}
	case separate:
		for _, name := range files {
			if s.quit {
				break
			}
			s.line = 0
			s.runStream(&input{s: s, names: []string{name}})
		}
	default:
		s.runStream(&input{s: s, names: files})
	}
	s.finish()
	if s.quit && s.exitCode != 0 {
		os.Exit(s.exitCode)
	}
	os.Exit(s.status)
}

// location formats the "-e expression #N, char M: " or "file F line L: "
// prefix of a script error.
func location(pieces []scriptPiece, pos int) string {
	if pos < 0 {
		return ""
	}
	if pos == 0 {
		p := pieces[len(pieces)-1]
		if p.file != "" {
			return fmt.Sprintf("file %s line %d: ", p.file, strings.Count(p.text, "\n")+1)
		}
		return fmt.Sprintf("-e expression #%d, char 0: ", p.expr)
	}
	start := 0
	for i, p := range pieces {
		end := start + len(p.text) // index of the joining newline
		if pos-1 <= end || i == len(pieces)-1 {
			off := pos - start
			if off > len(p.text) {
				off = len(p.text)
			}
			if p.file != "" {
				line := strings.Count(p.text[:max(off-1, 0)], "\n") + 1
				return fmt.Sprintf("file %s line %d: ", p.file, line)
			}
			return fmt.Sprintf("-e expression #%d, char %d: ", p.expr, off)
		}
		start = end + 1
	}
	return ""
}

// lastRegex returns the last regex in the script, used by an empty regex
// that runs before any regex has been used.
func lastRegex(prog []*command) (last *regexp.Regexp) {
	for _, c := range prog {
		for _, a := range []*address{c.a1, c.a2} {
			if a != nil && a.re != nil && a.re.re != nil {
				last = a.re.re
			}
		}
		if c.re != nil && c.re.re != nil {
			last = c.re.re
		}
	}
	return last
}

// openW opens a w file; the same name always gives the same output.
func (s *sed) openW(name string) (*output, error) {
	if o, ok := s.wfiles[name]; ok {
		return o, nil
	}
	var o *output
	switch name {
	case "/dev/stdout":
		o = s.stdout
	case "/dev/stderr":
		o = s.stderr
	default:
		f, err := os.Create(name)
		if err != nil {
			return nil, err
		}
		o = &output{w: bufio.NewWriter(f), f: f}
	}
	s.wfiles[name] = o
	return o, nil
}

// editInPlace runs the script over one file, writing to a temporary file in
// the same directory that then replaces the original.
func (s *sed) editInPlace(name, suffix string) {
	if name == "-" {
		s.warn("couldn't edit -: not a regular file")
		s.setStatus(4)
		return
	}
	fi, err := os.Stat(name)
	if err != nil {
		s.warn("can't read %s: %s", name, reason(err))
		s.setStatus(2)
		return
	}
	if !fi.Mode().IsRegular() {
		s.warn("couldn't edit %s: not a regular file", name)
		s.setStatus(4)
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(name), "sed")
	if err != nil {
		s.warn("couldn't open temporary file %s: %s", filepath.Join(filepath.Dir(name), "sed*"), reason(err))
		s.setStatus(4)
		return
	}
	out := &output{w: bufio.NewWriterSize(tmp, 64*1024), f: tmp}
	s.out = out
	s.line = 0
	in := &input{s: s, names: []string{name}}
	s.runStream(in)
	in.close()
	s.out = s.stdout
	werr := out.w.Flush()
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(tmp.Name())
		s.warn("couldn't write %s: %s", tmp.Name(), reason(werr))
		s.setStatus(4)
		return
	}
	os.Chmod(tmp.Name(), fi.Mode().Perm())
	if suffix != "" {
		bak := backupName(name, suffix)
		if err := os.Rename(name, bak); err != nil {
			os.Remove(tmp.Name())
			s.warn("cannot rename %s: %s", name, reason(err))
			s.setStatus(4)
			return
		}
	}
	if suffix == "" && fi.Mode().Perm()&0o200 == 0 {
		// Windows refuses to replace a read-only file.
		os.Chmod(name, fi.Mode().Perm()|0o200)
	}
	if err := os.Rename(tmp.Name(), name); err != nil {
		os.Chmod(name, fi.Mode().Perm())
		os.Remove(tmp.Name())
		s.warn("cannot rename %s: %s", tmp.Name(), reason(err))
		s.setStatus(4)
	}
}

// backupName applies an -i SUFFIX to name.
func backupName(name, suffix string) string {
	if !strings.Contains(suffix, "*") {
		return name + suffix
	}
	b := strings.ReplaceAll(suffix, "*", filepath.Base(name))
	if strings.ContainsAny(b, `/\`) {
		return filepath.FromSlash(b)
	}
	return filepath.Join(filepath.Dir(name), b)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "sed: %s\nTry 'sed --help' for more information.\n", msg)
	os.Exit(1)
}

func reason(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	if errors.Is(err, fs.ErrPermission) {
		return "Permission denied"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}
