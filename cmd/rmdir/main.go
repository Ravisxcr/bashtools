// rmdir - remove empty directories (GNU coreutils style).
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const usage = `Usage: rmdir [OPTION]... DIRECTORY...
Remove the DIRECTORY(ies), if they are empty.

      --ignore-fail-on-non-empty
                    ignore each failure to remove a non-empty directory
  -p, --parents     remove DIRECTORY and its ancestors; e.g., 'rmdir -p a/b'
                    is similar to 'rmdir a/b a'
  -v, --verbose     output a diagnostic for every directory processed
      --help        display this help and exit
      --version     output version information and exit
`

type options struct {
	parents, verbose, ignoreNonEmpty bool
}

func main() {
	var opts options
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
			switch arg {
			case "--parents":
				opts.parents = true
			case "--verbose":
				opts.verbose = true
			case "--ignore-fail-on-non-empty":
				opts.ignoreNonEmpty = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("rmdir (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, opt := range arg[1:] {
				switch opt {
				case 'p':
					opts.parents = true
				case 'v':
					opts.verbose = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", opt))
				}
			}
		}
	}

	if len(dirs) == 0 {
		fmt.Fprintln(os.Stderr, "rmdir: missing operand\nTry 'rmdir --help' for more information.")
		os.Exit(1)
	}

	status := 0
	for _, d := range dirs {
		if !removeDir(d, opts) {
			status = 1
		}
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "rmdir: %s\nTry 'rmdir --help' for more information.\n", msg)
	os.Exit(1)
}

// removeDir removes dir and, with -p, its ancestors. It reports whether
// everything went without a (non-ignored) error.
func removeDir(dir string, o options) bool {
	for {
		if o.verbose {
			fmt.Printf("rmdir: removing directory, '%s'\n", dir)
		}
		if err := remove(dir); err != nil {
			if errors.Is(err, errNotEmpty) && o.ignoreNonEmpty {
				return true
			}
			fmt.Fprintf(os.Stderr, "rmdir: failed to remove '%s': %v\n", dir, err)
			return false
		}
		if !o.parents {
			return true
		}
		parent := filepath.Dir(filepath.Clean(dir))
		if parent == "." || parent == dir || parent == filepath.VolumeName(parent)+string(filepath.Separator) {
			return true
		}
		dir = parent
	}
}

var errNotEmpty = errors.New("Directory not empty")

// remove deletes dir only if it is an empty directory. (os.Remove alone would
// also delete a plain file.)
func remove(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errors.New("No such file or directory")
		}
		return unwrap(err)
	}
	if !fi.IsDir() {
		return errors.New("Not a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return unwrap(err)
	}
	if len(entries) > 0 {
		return errNotEmpty
	}
	if err := os.Remove(dir); err != nil {
		return unwrap(err)
	}
	return nil
}

func unwrap(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
