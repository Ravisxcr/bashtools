// mkdir - make directories (GNU coreutils style).
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const usage = `Usage: mkdir [OPTION]... DIRECTORY...
Create the DIRECTORY(ies), if they do not already exist.

  -m, --mode=MODE   set file mode (octal), as in chmod; only the owner
                    write bit has an effect on Windows
  -p, --parents     no error if existing, make parent directories as needed
  -v, --verbose     print a message for each created directory
      --help        display this help and exit
      --version     output version information and exit
`

type options struct {
	parents, verbose bool
	mode             fs.FileMode
}

func main() {
	opts := options{mode: 0o777}
	var dirs []string

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			dirs = append(dirs, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			dirs = append(dirs, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			switch name {
			case "parents":
				opts.parents = true
			case "verbose":
				opts.verbose = true
			case "mode":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage("option '--mode' requires an argument")
					}
					val, args = args[0], args[1:]
				}
				opts.mode = parseMode(val)
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("mkdir (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i := 1; i < len(arg); i++ {
				switch arg[i] {
				case 'p':
					opts.parents = true
				case 'v':
					opts.verbose = true
				case 'm':
					val := arg[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage("option requires an argument -- 'm'")
						}
						val, args = args[0], args[1:]
					}
					opts.mode = parseMode(val)
					i = len(arg)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[i]))
				}
			}
		}
	}

	if len(dirs) == 0 {
		fmt.Fprintln(os.Stderr, "mkdir: missing operand\nTry 'mkdir --help' for more information.")
		os.Exit(1)
	}

	status := 0
	for _, dir := range dirs {
		if err := makeDir(dir, opts); err != nil {
			fmt.Fprintf(os.Stderr, "mkdir: %v\n", err)
			status = 1
		}
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "mkdir: %s\nTry 'mkdir --help' for more information.\n", msg)
	os.Exit(1)
}

func parseMode(s string) fs.FileMode {
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil || n > 0o7777 {
		fmt.Fprintf(os.Stderr, "mkdir: invalid mode '%s'\n", s)
		os.Exit(1)
	}
	return fs.FileMode(n) & fs.ModePerm
}

// makeDir creates dir, and with -p any missing parents.
func makeDir(dir string, o options) error {
	if !o.parents {
		return create(dir, o)
	}
	// Collect missing ancestors, deepest first.
	var missing []string
	for p := filepath.Clean(dir); ; p = filepath.Dir(p) {
		fi, err := os.Stat(p)
		if err == nil {
			if !fi.IsDir() {
				return fmt.Errorf("cannot create directory '%s': Not a directory", dir)
			}
			break
		}
		missing = append(missing, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	// -m applies only to dir itself; GNU creates the parents with the
	// default mode, so they stay writable.
	parent := o
	parent.mode = 0o777
	for i := len(missing) - 1; i >= 0; i-- {
		po := parent
		if i == 0 {
			po = o
		}
		if err := create(missing[i], po); err != nil {
			return err
		}
	}
	return nil
}

func create(dir string, o options) error {
	if err := os.Mkdir(dir, o.mode); err != nil {
		reason := err.Error()
		var pe *fs.PathError
		if errors.As(err, &pe) {
			reason = pe.Err.Error()
		}
		switch {
		case errors.Is(err, fs.ErrExist):
			reason = "File exists"
		case errors.Is(err, fs.ErrNotExist):
			reason = "No such file or directory"
		}
		return fmt.Errorf("cannot create directory '%s': %s", dir, reason)
	}
	if o.mode&0o200 == 0 {
		os.Chmod(dir, o.mode) // sets the read-only attribute on Windows
	}
	if o.verbose {
		fmt.Printf("mkdir: created directory '%s'\n", dir)
	}
	return nil
}
