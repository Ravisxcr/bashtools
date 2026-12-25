// uniq - report or omit repeated lines (GNU coreutils style).
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const usage = `Usage: uniq [OPTION]... [INPUT [OUTPUT]]
Filter adjacent matching lines from INPUT (or standard input),
writing to OUTPUT (or standard output).

  -c, --count           prefix lines by the number of occurrences
  -d, --repeated        only print duplicate lines, one for each group
  -u, --unique          only print unique lines
  -i, --ignore-case     ignore differences in case when comparing
  -f, --skip-fields=N   avoid comparing the first N fields
  -s, --skip-chars=N    avoid comparing the first N characters
  -w, --check-chars=N   compare no more than N characters in lines
      --help            display this help and exit
      --version         output version information and exit

A field is a run of blanks (usually spaces and/or TABs), then non-blank
characters. Fields are skipped before chars. Note that 'uniq' does not
detect repeated lines unless they are adjacent; sort the input first.
`

type options struct {
	count, repeated, unique, ignoreCase bool
	skipFields, skipChars, checkChars   int
}

func main() {
	o := options{checkChars: -1}
	var files []string

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		num := func(attached string, hasAttached bool, name string) int {
			v := attached
			if !hasAttached {
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option requires an argument -- '%s'", name))
				}
				v, args = args[0], args[1:]
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				what := map[string]string{"f": "number of fields to skip", "s": "number of bytes to skip", "w": "number of bytes to compare"}[name]
				fatal(fmt.Sprintf("%s: invalid %s", v, what))
			}
			return n
		}
		switch {
		case arg == "--":
			files = append(files, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			files = append(files, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			switch name {
			case "count":
				o.count = true
			case "repeated":
				o.repeated = true
			case "unique":
				o.unique = true
			case "ignore-case":
				o.ignoreCase = true
			case "skip-fields":
				o.skipFields = num(val, hasVal, "f")
			case "skip-chars":
				o.skipChars = num(val, hasVal, "s")
			case "check-chars":
				o.checkChars = num(val, hasVal, "w")
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("uniq (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i, opt := range arg[1:] {
				rest := arg[1+i+1:]
				stop := false
				switch opt {
				case 'c':
					o.count = true
				case 'd':
					o.repeated = true
				case 'u':
					o.unique = true
				case 'i':
					o.ignoreCase = true
				case 'f':
					o.skipFields, stop = num(rest, rest != "", "f"), true
				case 's':
					o.skipChars, stop = num(rest, rest != "", "s"), true
				case 'w':
					o.checkChars, stop = num(rest, rest != "", "w"), true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", opt))
				}
				if stop {
					break
				}
			}
		}
	}
	if len(files) > 2 {
		fatalUsage(fmt.Sprintf("extra operand '%s'", files[2]))
	}

	var in io.Reader = os.Stdin
	if len(files) > 0 && files[0] != "-" {
		f, err := os.Open(files[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "uniq: %s: %s\n", files[0], reason(err))
			os.Exit(1)
		}
		defer f.Close()
		in = f
	}
	var out io.Writer = os.Stdout
	var outFile *os.File
	if len(files) > 1 && files[1] != "-" {
		// Read everything first so OUTPUT may be the same file as INPUT.
		data, err := io.ReadAll(in)
		if err != nil {
			fmt.Fprintf(os.Stderr, "uniq: %s\n", reason(err))
			os.Exit(1)
		}
		in = strings.NewReader(string(data))
		outFile, err = os.Create(files[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "uniq: %s: %s\n", files[1], reason(err))
			os.Exit(1)
		}
		out = outFile
	}

	bw := bufio.NewWriter(out)
	err := process(bufio.NewReaderSize(in, 64*1024), bw, o)
	if ferr := bw.Flush(); err == nil {
		err = ferr
	}
	if outFile != nil {
		outFile.Close()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "uniq: %s\n", reason(err))
		os.Exit(1)
	}
}

// process reads lines from r and writes the filtered result to w.
func process(r *bufio.Reader, w io.Writer, o options) error {
	var prev, prevKey string
	n := 0
	emit := func() {
		if n == 0 {
			return
		}
		if (o.repeated && n < 2) || (o.unique && n > 1) {
			return
		}
		if o.count {
			fmt.Fprintf(w, "%7d ", n)
		}
		io.WriteString(w, prev)
		io.WriteString(w, "\n")
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if line == "" && err == io.EOF {
			break
		}
		line = strings.TrimSuffix(line, "\n")
		k := compareKey(strings.TrimSuffix(line, "\r"), o)
		if n > 0 && k == prevKey {
			n++
		} else {
			emit()
			prev, prevKey, n = line, k, 1
		}
		if err == io.EOF {
			break
		}
	}
	emit()
	return nil
}

// compareKey returns the part of line used for comparison.
func compareKey(line string, o options) string {
	s := line
	for i := 0; i < o.skipFields && len(s) > 0; i++ {
		s = strings.TrimLeft(s, " \t")
		j := strings.IndexAny(s, " \t")
		if j < 0 {
			s = ""
			break
		}
		s = s[j:]
	}
	for i := 0; i < o.skipChars && len(s) > 0; i++ {
		_, sz := utf8.DecodeRuneInString(s)
		s = s[sz:]
	}
	if o.checkChars >= 0 {
		end := 0
		for i := 0; i < o.checkChars && end < len(s); i++ {
			_, sz := utf8.DecodeRuneInString(s[end:])
			end += sz
		}
		s = s[:end]
	}
	if o.ignoreCase {
		s = strings.Map(unicode.ToUpper, s)
	}
	return s
}

func reason(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	if strings.Contains(s, "cannot find") || strings.Contains(s, "no such file") {
		return "No such file or directory"
	}
	return s
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "uniq: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "uniq: %s\nTry 'uniq --help' for more information.\n", msg)
	os.Exit(1)
}
