// rm - remove files or directories (GNU coreutils style).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: rm [OPTION]... [FILE]...
Remove (unlink) the FILE(s).

  -f, --force           ignore nonexistent files and arguments, never prompt
  -i                    prompt before every removal
  -r, -R, --recursive   remove directories and their contents recursively
  -d, --dir             remove empty directories
  -v, --verbose         explain what is being done
      --no-preserve-root  do not treat a drive root specially
      --preserve-root     do not remove a drive root (default)
      --help            display this help and exit
      --version         output version information and exit

By default, rm does not remove directories. Use --recursive (-r or -R)
to remove each listed directory, too, along with all of its contents.
Wildcards in FILE are expanded. Read-only files are removed without asking.
`

type options struct {
	force, interactive, recursive, dir, verbose bool
	preserveRoot                                bool
}

var stdin = bufio.NewReader(os.Stdin)

func main() {
	o := options{preserveRoot: true}
	var files []string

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
			switch arg {
			case "--force":
				o.force, o.interactive = true, false
			case "--recursive":
				o.recursive = true
			case "--dir":
				o.dir = true
			case "--verbose":
				o.verbose = true
			case "--no-preserve-root":
				o.preserveRoot = false
			case "--preserve-root":
				o.preserveRoot = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("rm (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, opt := range arg[1:] {
				switch opt {
				case 'f':
					o.force, o.interactive = true, false
				case 'i':
					o.interactive, o.force = true, false
				case 'r', 'R':
					o.recursive = true
				case 'd':
					o.dir = true
				case 'v':
					o.verbose = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", opt))
				}
			}
		}
	}

	if len(files) == 0 {
		if o.force {
			return
		}
		fmt.Fprintln(os.Stderr, "rm: missing operand\nTry 'rm --help' for more information.")
		os.Exit(1)
	}

	status := 0
	for _, f := range fsutil.ExpandArgs(files) {
		if !removeArg(f, o) {
			status = 1
		}
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "rm: %s\nTry 'rm --help' for more information.\n", msg)
	os.Exit(1)
}

// isDotOperand reports whether path names "." or ".." by its last component
// as written. Cleaning first would turn "x/a/.." into "x" and remove the
// parent instead of refusing.
func isDotOperand(path string) bool {
	last := strings.TrimRight(path, `/\`)
	if i := strings.LastIndexAny(last, `/\`); i >= 0 {
		last = last[i+1:]
	} else if len(last) >= 2 && last[1] == ':' {
		last = last[2:] // "C:.." is relative to the drive's cwd
		if last == "" && len(path) == 2 {
			last = "." // bare "C:" is the drive's cwd, i.e. "C:."
		}
	}
	return last == "." || last == ".."
}

// removeArg handles one command-line operand, including the safety checks.
func removeArg(path string, o options) bool {
	if isDotOperand(path) {
		fmt.Fprintf(os.Stderr, "rm: refusing to remove '.' or '..' directory: skipping '%s'\n", path)
		return false
	}
	if o.recursive && o.preserveRoot && isRoot(path) {
		fmt.Fprintf(os.Stderr, "rm: it is dangerous to operate recursively on '%s'\nrm: use --no-preserve-root to override this failsafe\n", path)
		return false
	}
	ok, _ := removePath(path, o)
	return ok
}

func isRoot(path string) bool {
	abs, err := filepath.Abs(path)
	return err == nil && filepath.Dir(abs) == abs
}

// removePath removes path. It returns ok=false on error, and removed=false if
// the entry was left in place (error or declined prompt).
func removePath(path string, o options) (ok, removed bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && o.force {
			return true, false
		}
		return fail(path, err), false
	}

	if !fi.IsDir() {
		if o.interactive && !ask("remove %s '%s'?", kind(fi), path) {
			return true, false
		}
		if err := removeFile(path); err != nil {
			return fail(path, err), false
		}
		verbose(o, "removed '%s'\n", path)
		return true, true
	}

	if !o.recursive && !o.dir {
		fmt.Fprintf(os.Stderr, "rm: cannot remove '%s': Is a directory\n", path)
		return false, false
	}

	if o.recursive {
		if o.interactive && !ask("descend into directory '%s'?", path) {
			return true, false
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return fail(path, err), false
		}
		ok, allGone := true, true
		for _, e := range entries {
			cok, cgone := removePath(filepath.Join(path, e.Name()), o)
			ok = ok && cok
			allGone = allGone && cgone
		}
		if !allGone {
			return ok, false // something stayed behind; leave the directory
		}
	}

	if o.interactive && !ask("remove directory '%s'?", path) {
		return true, false
	}
	if err := removeDirEntry(path); err != nil {
		return fail(path, err), false
	}
	verbose(o, "removed directory '%s'\n", path)
	return true, true
}

func kind(fi fs.FileInfo) string {
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return "symbolic link"
	case fi.Size() == 0:
		return "regular empty file"
	}
	return "regular file"
}

// removeFile deletes a file or symlink, clearing the read-only attribute
// if that is what stands in the way (Windows semantics).
func removeFile(path string) error {
	err := os.Remove(path)
	if err != nil && errors.Is(err, fs.ErrPermission) {
		if os.Chmod(path, 0o666) == nil {
			err = os.Remove(path)
		}
	}
	return err
}

func removeDirEntry(path string) error {
	entries, err := os.ReadDir(path)
	if err == nil && len(entries) > 0 {
		return errors.New("Directory not empty")
	}
	return removeFile(path)
}

func fail(path string, err error) bool {
	reason := err.Error()
	var pe *fs.PathError
	if errors.As(err, &pe) {
		reason = pe.Err.Error()
	}
	if errors.Is(err, fs.ErrNotExist) {
		reason = "No such file or directory"
	}
	fmt.Fprintf(os.Stderr, "rm: cannot remove '%s': %s\n", path, reason)
	return false
}

func verbose(o options, format string, a ...any) {
	if o.verbose {
		fmt.Printf(format, a...)
	}
}

func ask(format string, a ...any) bool {
	fmt.Fprintf(os.Stderr, "rm: "+format+" ", a...)
	line, _ := stdin.ReadString('\n')
	line = strings.TrimSpace(line)
	return line != "" && (line[0] == 'y' || line[0] == 'Y')
}
