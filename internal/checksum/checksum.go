// Package checksum implements the shared logic of md5sum and sha256sum
// (GNU coreutils style): hashing files and verifying checksum lists.
package checksum

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"strings"

	"wintools/internal/fsutil"
)

// Algo describes one digest algorithm.
type Algo struct {
	Cmd  string           // command name, e.g. "md5sum"
	Tag  string           // BSD tag, e.g. "MD5"
	Bits int              // digest size in bits
	New  func() hash.Hash // constructor
}

// Usage returns the GNU-style help text for the command.
func (a Algo) Usage() string {
	return fmt.Sprintf(`Usage: %[1]s [OPTION]... [FILE]...
Print or check %[2]s (%[3]d-bit) checksums.

With no FILE, or when FILE is -, read standard input.
  -b, --binary          read in binary mode (output marks names with '*')
  -c, --check           read checksums from the FILEs and check them
      --tag             create a BSD-style checksum
  -t, --text            read in text mode (default)
  -z, --zero            end each output line with NUL, not newline,
                        and disable file name escaping

The following five options are useful only when verifying checksums:
      --ignore-missing  don't fail or report status for missing files
      --quiet           don't print OK for each successfully verified file
      --status          don't output anything, status code shows success
      --strict          exit non-zero for improperly formatted checksum lines
  -w, --warn            warn about improperly formatted checksum lines

      --help            display this help and exit
      --version         output version information and exit

The sums are computed as described in the corresponding standard. When
checking, the input should be a former output of this program. The default
mode is to print a line with: checksum, a space, a character indicating input
mode ('*' for binary, ' ' for text), and name for each FILE.

On Windows files are always read as raw bytes, so --binary and --text give
the same digest; they only select the '*' or ' ' marker that is printed.
File names containing '\' or newline are escaped as in GNU (the line then
starts with '\'). Wildcards in FILE are expanded.
`, a.Cmd, a.Tag, a.Bits)
}

type options struct {
	binary, check, tag, zero      bool
	textGiven, binaryGiven        bool
	ignoreMissing, quiet, status  bool
	strict, warn                  bool
	ignoreMissingSet, quietSet    bool
	statusSet, strictSet, warnSet bool
}

// Main runs the command with args (without the program name) and returns the
// exit status.
func Main(a Algo, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var o options
	var files []string
	usageErr := func(msg string) int {
		fmt.Fprintf(stderr, "%s: %s\nTry '%s --help' for more information.\n", a.Cmd, msg, a.Cmd)
		return 1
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
			name, _, hasVal := strings.Cut(arg, "=")
			if hasVal {
				return usageErr(fmt.Sprintf("option '%s' doesn't allow an argument", name))
			}
			switch name {
			case "--binary":
				o.binary, o.binaryGiven = true, true
			case "--check":
				o.check = true
			case "--tag":
				o.tag = true
			case "--text":
				o.binary, o.textGiven = false, true
			case "--zero":
				o.zero = true
			case "--ignore-missing":
				o.ignoreMissing, o.ignoreMissingSet = true, true
			case "--quiet":
				o.quiet, o.status, o.quietSet = true, false, true
			case "--status":
				o.status, o.quiet, o.statusSet = true, false, true
			case "--strict":
				o.strict, o.strictSet = true, true
			case "--warn":
				o.warn, o.warnSet = true, true
			case "--help":
				fmt.Fprint(stdout, a.Usage())
				return 0
			case "--version":
				fmt.Fprintf(stdout, "%s (wintools) 0.1\n", a.Cmd)
				return 0
			default:
				return usageErr(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, c := range arg[1:] {
				switch c {
				case 'b':
					o.binary, o.binaryGiven = true, true
				case 'c':
					o.check = true
				case 't':
					o.binary, o.textGiven = false, true
				case 'z':
					o.zero = true
				case 'w':
					o.warn, o.warnSet = true, true
				default:
					return usageErr(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}

	if o.tag && o.textGiven && !o.binary {
		return usageErr("--tag does not support --text mode")
	}
	if o.check {
		if o.tag {
			return usageErr("the --tag option is meaningless when verifying checksums")
		}
		if o.binaryGiven || o.textGiven {
			return usageErr("the --binary and --text options are meaningless when verifying checksums")
		}
	} else {
		for _, f := range []struct {
			set  bool
			name string
		}{
			{o.ignoreMissingSet, "--ignore-missing"},
			{o.statusSet, "--status"},
			{o.warnSet, "--warn"},
			{o.quietSet, "--quiet"},
			{o.strictSet, "--strict"},
		} {
			if f.set {
				return usageErr(fmt.Sprintf("the %s option is meaningful only when verifying checksums", f.name))
			}
		}
	}

	if len(files) == 0 {
		files = []string{"-"}
	}
	files = fsutil.ExpandArgs(files)
	out := bufio.NewWriter(stdout)
	defer out.Flush()

	status := 0
	for _, name := range files {
		var ok bool
		if o.check {
			ok = checkFile(a, name, &o, stdin, out, stderr)
		} else {
			ok = hashOne(a, name, &o, stdin, out, stderr)
		}
		if !ok {
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(stderr, "%s: write error: %s\n", a.Cmd, reason(err))
		status = 1
	}
	return status
}

func reason(err error) string {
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

// Sum hashes r with the algorithm and returns the lowercase hex digest.
func (a Algo) Sum(r io.Reader) (string, error) {
	h := a.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sumFile hashes the named file ("-" is stdin).
func (a Algo) sumFile(name string, stdin io.Reader) (string, error) {
	if name == "-" {
		return a.Sum(stdin)
	}
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		return "", errors.New("Is a directory")
	}
	return a.Sum(f)
}

func hashOne(a Algo, name string, o *options, stdin io.Reader, out *bufio.Writer, stderr io.Writer) bool {
	sum, err := a.sumFile(name, stdin)
	if err != nil {
		out.Flush()
		fmt.Fprintf(stderr, "%s: %s: %s\n", a.Cmd, name, reason(err))
		return false
	}
	out.WriteString(FormatLine(a.Tag, sum, name, o.binary, o.tag, o.zero))
	return true
}

// FormatLine renders one output line (including its terminator).
func FormatLine(tag, sum, name string, binary, bsd, zero bool) string {
	prefix := ""
	if !zero && strings.ContainsAny(name, "\\\n\r") {
		prefix = `\`
		name = Escape(name)
	}
	end := "\n"
	if zero {
		end = "\x00"
	}
	if bsd {
		return fmt.Sprintf("%s%s (%s) = %s%s", prefix, tag, name, sum, end)
	}
	mark := " "
	if binary {
		mark = "*"
	}
	return prefix + sum + " " + mark + name + end
}

// Escape escapes backslash, newline and carriage return like GNU.
func Escape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`)
	return r.Replace(s)
}

// Unescape reverses Escape. It reports false on an invalid escape.
func Unescape(s string) (string, bool) {
	if !strings.Contains(s, `\`) {
		return s, true
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i == len(s) {
			return "", false
		}
		switch s[i] {
		case '\\':
			b.WriteByte('\\')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		default:
			return "", false
		}
	}
	return b.String(), true
}

// ParseLine parses one line of a checksum list in GNU format
// ("HASH  name", "HASH *name") or BSD format ("TAG (name) = HASH"), with an
// optional leading '\' marking an escaped name. hexLen is the expected digest
// length in hex digits.
func ParseLine(line, tag string, hexLen int) (sum, name string, ok bool) {
	escaped := false
	if strings.HasPrefix(line, `\`) {
		escaped = true
		line = line[1:]
	}
	if rest, found := strings.CutPrefix(line, tag+" ("); found {
		i := strings.LastIndex(rest, ") = ")
		if i < 0 {
			return "", "", false
		}
		name, sum = rest[:i], rest[i+4:]
	} else {
		if len(line) < hexLen+2 || line[hexLen] != ' ' {
			return "", "", false
		}
		sum = line[:hexLen]
		mark := line[hexLen+1]
		if mark != ' ' && mark != '*' {
			return "", "", false
		}
		name = line[hexLen+2:]
	}
	if len(sum) != hexLen || !isHex(sum) || name == "" {
		return "", "", false
	}
	if escaped {
		var good bool
		if name, good = Unescape(name); !good {
			return "", "", false
		}
	}
	return strings.ToLower(sum), name, true
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func checkFile(a Algo, listName string, o *options, stdin io.Reader, out *bufio.Writer, stderr io.Writer) bool {
	display := listName
	var r io.Reader
	if listName == "-" {
		r = stdin
		display = "standard input"
	} else {
		f, err := os.Open(listName)
		if err != nil {
			out.Flush()
			fmt.Fprintf(stderr, "%s: %s: %s\n", a.Cmd, listName, reason(err))
			return false
		}
		defer f.Close()
		r = f
	}
	warnf := func(format string, args ...any) {
		out.Flush()
		fmt.Fprintf(stderr, "%s: "+format+"\n", append([]any{a.Cmd}, args...)...)
	}

	hexLen := a.Bits / 4
	var badFormat, mismatched, unreadable, matched, verified int
	properlyFormatted := false
	br := bufio.NewReader(r)
	lineNo := 0
	for {
		raw, err := br.ReadString('\n')
		if raw == "" && err != nil {
			if err != io.EOF {
				warnf("%s: read error: %s", display, reason(err))
				return false
			}
			break
		}
		lineNo++
		line := strings.TrimRight(raw, "\r\n")
		if lineNo == 1 {
			line = strings.TrimPrefix(line, "\ufeff") // BOM from Notepad
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		sum, name, ok := ParseLine(line, a.Tag, hexLen)
		if !ok {
			badFormat++
			if o.warn {
				warnf("%s: %d: improperly formatted %s checksum line", display, lineNo, a.Tag)
			}
			continue
		}
		properlyFormatted = true
		got, herr := a.sumFile(name, stdin)
		shown := name
		prefix := ""
		if strings.ContainsAny(name, "\\\n\r") {
			prefix, shown = `\`, Escape(name)
		}
		if herr != nil {
			if o.ignoreMissing && errors.Is(herr, fs.ErrNotExist) {
				continue
			}
			unreadable++
			if !o.status {
				warnf("%s: %s", name, reason(herr))
				fmt.Fprintf(out, "%s%s: FAILED open or read\n", prefix, shown)
			}
			continue
		}
		verified++
		if got == sum {
			matched++
			if !o.status && !o.quiet {
				fmt.Fprintf(out, "%s%s: OK\n", prefix, shown)
			}
		} else {
			mismatched++
			if !o.status {
				fmt.Fprintf(out, "%s%s: FAILED\n", prefix, shown)
			}
		}
	}

	if !properlyFormatted {
		if !o.status {
			warnf("%s: no properly formatted checksum lines found", display)
		}
		return false
	}
	if !o.status {
		if badFormat > 0 {
			warnf("WARNING: %d %s improperly formatted", badFormat, plural(badFormat, "line is", "lines are"))
		}
		if unreadable > 0 {
			warnf("WARNING: %d listed %s could not be read", unreadable, plural(unreadable, "file", "files"))
		}
		if mismatched > 0 {
			warnf("WARNING: %d computed %s did NOT match", mismatched, plural(mismatched, "checksum", "checksums"))
		}
		if o.ignoreMissing && verified == 0 {
			warnf("%s: no file was verified", display)
		}
	}
	if o.ignoreMissing && verified == 0 {
		return false
	}
	return mismatched == 0 && unreadable == 0 && (!o.strict || badFormat == 0)
}
