// comm - compare two sorted files line by line (GNU coreutils style).
//
// Line endings: a trailing "\r" is removed from every input line before
// comparing, so a CRLF file and an LF file with the same lines compare equal.
// Output lines end in "\n" (or NUL with -z).
//
// Lines are compared byte-wise, as in the C locale. -i (ignore ASCII case)
// is a wintools extension; GNU comm has no such option.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: comm [OPTION]... FILE1 FILE2
Compare sorted files FILE1 and FILE2 line by line.

When FILE1 or FILE2 (not both) is -, read standard input.

With no options, produce three-column output.  Column one contains
lines unique to FILE1, column two contains lines unique to FILE2,
and column three contains lines common to both files.

  -1                      suppress column 1 (lines unique to FILE1)
  -2                      suppress column 2 (lines unique to FILE2)
  -3                      suppress column 3 (lines that appear in both files)
  -i, --ignore-case       compare lines ignoring ASCII case (extension)

      --check-order       check that the input is correctly sorted, even
                            if all input lines are pairable
      --nocheck-order     do not check that the input is correctly sorted
      --output-delimiter=STR  separate columns with STR
      --total             output a summary
  -z, --zero-terminated   line delimiter is NUL, not newline
      --help              display this help and exit
      --version           output version information and exit

Note, comparisons honor byte values (as in the C locale).
Wildcards in FILE are expanded.

Examples:
  comm -12 file1 file2  Print only lines present in both file1 and file2.
  comm -3 file1 file2  Print lines in file1 not in file2, and vice versa.
`

const (
	checkDefault = iota
	checkOn
	checkOff
)

type options struct {
	suppress   [3]bool
	ignoreCase bool
	check      int
	delim      string
	total      bool
	eol        byte
}

func main() {
	o := options{delim: "\t", eol: '\n'}
	var files []string
	delimSet := false

	args := os.Args[1:]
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
			name, val, hasVal := strings.Cut(arg, "=")
			switch name {
			case "--output-delimiter":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
					}
					val, args = args[0], args[1:]
				}
				if delimSet && val != o.delim {
					fatal("multiple output delimiters specified")
				}
				o.delim, delimSet = val, true
			case "--ignore-case":
				o.ignoreCase = true
			case "--check-order":
				o.check = checkOn
			case "--nocheck-order":
				o.check = checkOff
			case "--total":
				o.total = true
			case "--zero-terminated":
				o.eol = 0
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("comm (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, ch := range arg[1:] {
				switch ch {
				case '1', '2', '3':
					o.suppress[ch-'1'] = true
				case 'i':
					o.ignoreCase = true
				case 'z':
					o.eol = 0
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}

	files = fsutil.ExpandArgs(files)
	switch len(files) {
	case 0:
		fatalUsage("missing operand")
	case 1:
		fatalUsage(fmt.Sprintf("missing operand after '%s'", files[0]))
	case 2:
	default:
		fatalUsage(fmt.Sprintf("extra operand '%s'", files[2]))
	}
	if files[0] == "-" && files[1] == "-" {
		fatal("both files cannot be standard input")
	}

	var readers [2]*bufio.Reader
	for i, name := range files {
		if name == "-" {
			readers[i] = bufio.NewReaderSize(os.Stdin, 64*1024)
			continue
		}
		f, err := openFile(name)
		if err != nil {
			fatal(fmt.Sprintf("%s: %s", name, reason(err)))
		}
		defer f.Close()
		readers[i] = bufio.NewReaderSize(f, 64*1024)
	}

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	unsorted, err := comm(out, readers, o, func(msg string) {
		out.Flush()
		fmt.Fprintf(os.Stderr, "comm: %s\n", msg)
	})
	if ferr := out.Flush(); err == nil {
		err = ferr
	}
	if err != nil {
		fatal(reason(err))
	}
	if unsorted {
		fatal("input is not in sorted order")
	}
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "comm: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "comm: %s\nTry 'comm --help' for more information.\n", msg)
	os.Exit(1)
}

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

func openFile(name string) (*os.File, error) {
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, errors.New("Is a directory")
	}
	return os.Open(name)
}

func readLine(r *bufio.Reader, eol byte) ([]byte, bool, error) {
	line, err := r.ReadBytes(eol)
	if err == io.EOF {
		if len(line) == 0 {
			return nil, false, nil
		}
		err = nil
	}
	if err != nil {
		return nil, false, err
	}
	line = bytes.TrimSuffix(line, []byte{eol})
	if eol == '\n' {
		line = bytes.TrimSuffix(line, []byte("\r"))
	}
	return line, true, nil
}

// compare orders two lines byte-wise, optionally ignoring ASCII case.
func compare(a, b []byte, ignoreCase bool) int {
	if !ignoreCase {
		return bytes.Compare(a, b)
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		x, y := upper(a[i]), upper(b[i])
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}

func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 32
	}
	return c
}

// comm writes the three-column comparison. warn reports order problems; the
// result says whether any unsorted input was seen (default checking mode).
func comm(out *bufio.Writer, readers [2]*bufio.Reader, o options, warn func(string)) (bool, error) {
	var line [2][]byte
	var have [2]bool
	var prev [2][]byte
	var hadPrev [2]bool
	var counts [3]int
	unsorted := false
	warned := [2]bool{}
	// Columns 2 and 3 are indented by the delimiters of the shown columns
	// to their left.
	var prefix [3]string
	for col := 1; col < 3; col++ {
		prefix[col] = prefix[col-1]
		if !o.suppress[col-1] {
			prefix[col] += o.delim
		}
	}

	read := func(i int) error {
		l, ok, err := readLine(readers[i], o.eol)
		if err != nil {
			return err
		}
		if ok && o.check != checkOff && hadPrev[i] && compare(prev[i], l, o.ignoreCase) > 0 {
			if o.check == checkOn {
				return fmt.Errorf("file %d is not in sorted order", i+1)
			}
			if !warned[i] {
				warn(fmt.Sprintf("file %d is not in sorted order", i+1))
				warned[i], unsorted = true, true
			}
		}
		if ok {
			prev[i], hadPrev[i] = l, true
		}
		line[i], have[i] = l, ok
		return nil
	}
	emit := func(col int, l []byte) {
		counts[col]++
		if o.suppress[col] {
			return
		}
		out.WriteString(prefix[col])
		out.Write(l)
		out.WriteByte(o.eol)
	}

	for i := 0; i < 2; i++ {
		if err := read(i); err != nil {
			return unsorted, err
		}
	}
	for have[0] || have[1] {
		c := 0
		switch {
		case !have[1]:
			c = -1
		case !have[0]:
			c = 1
		default:
			c = compare(line[0], line[1], o.ignoreCase)
		}
		var err error
		switch {
		case c < 0:
			emit(0, line[0])
			err = read(0)
		case c > 0:
			emit(1, line[1])
			err = read(1)
		default:
			emit(2, line[0])
			if err = read(0); err == nil {
				err = read(1)
			}
		}
		if err != nil {
			return unsorted, err
		}
	}
	if o.total {
		fmt.Fprintf(out, "%d%s%d%s%d%stotal%c", counts[0], o.delim, counts[1], o.delim, counts[2], o.delim, o.eol)
	}
	return unsorted, nil
}
