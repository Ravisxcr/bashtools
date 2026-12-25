// awk - pattern scanning and processing language (POSIX awk).
package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: awk [-F fs] [-v var=value]... 'program' [file | var=value]...
   or: awk [-F fs] [-v var=value]... -f progfile [-f progfile]... [file | var=value]...
Scan each FILE (or standard input) for lines matching awk patterns and run
the associated actions. This is the POSIX awk language: BEGIN/END, pattern
ranges, user functions, associative arrays, getline, printf, pipes and the
standard built-in functions and variables.

  -F fs              use fs as the input field separator (the FS variable);
                     -Ft means a tab
  -f progfile        read the program from progfile ('-' = standard input);
                     may be repeated, the files are concatenated
  -v var=value       assign value to var before the program starts
  --                 end of options
      --help         display this help and exit
      --version      output version information and exit

Operands of the form var=value are assignments performed when they are
reached in the argument list; other operands are input files ('-' means
standard input). Wildcards in FILE operands are expanded.

Extensions: regex RS (a multi-character RS is a regular expression), FS=""
splits into characters, nextfile, delete array, fflush(), ** and **=,
the special files /dev/stdout, /dev/stderr and /dev/stdin.

Windows notes:
  - When RS is the default newline, a trailing carriage return is removed
    from each record, so CRLF files behave like LF files ($NF has no \r).
    Output lines end with "\n" (ORS).
  - system(cmd), print | cmd and cmd | getline run the command through
    "%ComSpec% /s /c" (cmd.exe), as sh -c is used on Unix.
  - ENVIRON keys are upper case (Windows variable names are case
    insensitive), e.g. ENVIRON["PATH"].

Exit status: the value given to exit, 0 by default; 2 for a syntax error,
a fatal runtime error (such as division by zero) or an unreadable file.
`

func main() {
	os.Exit(runMain(os.Args[1:]))
}

func fatalUsage(msg string) int {
	fmt.Fprintf(os.Stderr, "awk: %s\nTry 'awk --help' for more information.\n", msg)
	return 2
}

func runMain(args []string) int {
	var (
		progFiles []string
		assigns   []string
		fs        *string
	)
	for len(args) > 0 {
		arg := args[0]
		if arg == "--" {
			args = args[1:]
			break
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			break
		}
		args = args[1:]
		if strings.HasPrefix(arg, "--") {
			switch arg {
			case "--help":
				fmt.Print(usage)
				return 0
			case "--version":
				fmt.Println("awk (wintools) 0.1")
				return 0
			}
			return fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
		}
		opt := arg[1]
		switch opt {
		case 'F', 'v', 'f':
			val := arg[2:]
			if val == "" {
				if len(args) == 0 {
					return fatalUsage(fmt.Sprintf("option requires an argument -- '%c'", opt))
				}
				val = args[0]
				args = args[1:]
			}
			switch opt {
			case 'F':
				v := val
				if v == "t" {
					v = "\t"
				} else {
					v = unescapeString(v)
				}
				fs = &v
			case 'v':
				if _, _, ok := isAssignment(val); !ok {
					return fatalUsage(fmt.Sprintf("invalid -v argument '%s'", val))
				}
				assigns = append(assigns, val)
			case 'f':
				progFiles = append(progFiles, val)
			}
		default:
			return fatalUsage(fmt.Sprintf("invalid option -- '%c'", opt))
		}
	}

	var src string
	if len(progFiles) > 0 {
		var parts []string
		for _, name := range progFiles {
			var data []byte
			var err error
			if name == "-" || name == "/dev/stdin" {
				data, err = io.ReadAll(os.Stdin)
			} else {
				data, err = os.ReadFile(name)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "awk: cannot open %q (%s)\n", name, reason(err))
				return 2
			}
			parts = append(parts, string(data))
		}
		src = strings.Join(parts, "\n")
	} else {
		if len(args) == 0 {
			return fatalUsage("no program text")
		}
		src = args[0]
		args = args[1:]
	}

	prog, err := parseProgram(src)
	if err != nil {
		fmt.Fprintf(os.Stderr, "awk: %s\n", err)
		return 2
	}

	// Expand wildcards in file operands (not in assignments).
	var operands []string
	for _, a := range args {
		if _, _, ok := isAssignment(a); ok {
			operands = append(operands, a)
		} else {
			operands = append(operands, fsutil.ExpandArgs([]string{a})...)
		}
	}
	argv := append([]string{"awk"}, operands...)

	in := newInterp(prog, argv)
	status := 0
	func() {
		defer func() {
			if r := recover(); r != nil {
				re, ok := r.(*runtimeError)
				if !ok {
					panic(r)
				}
				fmt.Fprintf(os.Stderr, "awk: %s\n", re.msg)
				status = 2
			}
		}()
		if fs != nil {
			in.globals[gFS].v = strnum(*fs)
			in.specialSet(gFS, in.globals[gFS].v)
		}
		for _, a := range assigns {
			name, val, _ := isAssignment(a)
			in.setVarByName(name, val)
		}
	}()
	if status != 0 {
		return status
	}
	return in.run()
}
