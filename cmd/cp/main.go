// cp - copy files and directories (GNU coreutils style).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: cp [OPTION]... SOURCE... DEST
   or: cp [OPTION]... -t DIRECTORY SOURCE...
Copy SOURCE to DEST, or multiple SOURCE(s) to DIRECTORY.

  -f, --force              overwrite an existing destination (default)
  -i, --interactive        prompt before overwrite
  -n, --no-clobber         do not overwrite an existing file
  -p, --preserve           preserve modification time
  -R, -r, --recursive      copy directories recursively
  -t, --target-directory=DIRECTORY  copy all SOURCE arguments into DIRECTORY
  -T, --no-target-directory         treat DEST as a normal file
  -u, --update             copy only when SOURCE is newer than DEST
  -v, --verbose            explain what is being done
      --help               display this help and exit
      --version            output version information and exit

Wildcards in SOURCE are expanded.
`

type options struct {
	force, interactive, noClobber bool
	preserve, recursive           bool
	update, verbose, noTargetDir  bool
}

var stdin = bufio.NewReader(os.Stdin)

func main() {
	var o options
	var operands []string
	var target string

	args := os.Args[1:]
	next := func(name string) string {
		if len(args) == 0 {
			fatalUsage(fmt.Sprintf("option requires an argument -- '%s'", name))
		}
		v := args[0]
		args = args[1:]
		return v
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
			switch name {
			case "force":
				o.force, o.interactive, o.noClobber = true, false, false
			case "interactive":
				o.interactive, o.noClobber = true, false
			case "no-clobber":
				o.noClobber, o.interactive = true, false
			case "preserve":
				o.preserve = true
			case "recursive":
				o.recursive = true
			case "target-directory":
				if hasVal {
					target = val
				} else {
					target = next(name)
				}
			case "no-target-directory":
				o.noTargetDir = true
			case "update":
				o.update = true
			case "verbose":
				o.verbose = true
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("cp (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i := 1; i < len(arg); i++ {
				switch arg[i] {
				case 'f':
					o.force, o.interactive, o.noClobber = true, false, false
				case 'i':
					o.interactive, o.noClobber = true, false
				case 'n':
					o.noClobber, o.interactive = true, false
				case 'p':
					o.preserve = true
				case 'r', 'R':
					o.recursive = true
				case 'T':
					o.noTargetDir = true
				case 'u':
					o.update = true
				case 'v':
					o.verbose = true
				case 't':
					v := arg[i+1:]
					if v == "" {
						v = next("t")
					}
					target, i = v, len(arg)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[i]))
				}
			}
		}
	}

	operands = fsutil.ExpandArgs(operands)
	var srcs []string
	var dest string
	switch {
	case target != "":
		srcs, dest = operands, target
		if len(srcs) == 0 {
			fatalUsage("missing file operand")
		}
	case len(operands) == 0:
		fatalUsage("missing file operand")
	case len(operands) == 1:
		fatalUsage(fmt.Sprintf("missing destination file operand after '%s'", operands[0]))
	default:
		srcs, dest = operands[:len(operands)-1], operands[len(operands)-1]
	}

	destIsDir := false
	if fi, err := os.Stat(dest); err == nil && fi.IsDir() {
		destIsDir = true
	}
	if target != "" && !destIsDir {
		fatal(fmt.Sprintf("target '%s': Not a directory", dest))
	}
	if o.noTargetDir {
		if target != "" {
			fatalUsage("cannot combine --target-directory and --no-target-directory")
		}
		destIsDir = false
	}
	if len(srcs) > 1 && !destIsDir {
		fatal(fmt.Sprintf("target '%s': Not a directory", dest))
	}

	status := 0
	for _, src := range srcs {
		d := dest
		if destIsDir {
			d = filepath.Join(dest, filepath.Base(filepath.Clean(src)))
		}
		if err := copyPath(src, d, o); err != nil {
			if err != errReported {
				fmt.Fprintf(os.Stderr, "cp: %s\n", err)
			}
			status = 1
		}
	}
	os.Exit(status)
}

// errReported marks a failure whose message was already printed.
var errReported = errors.New("reported")

func copyPath(src, dst string, o options) error {
	si, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("cannot stat '%s': %s", src, reason(err))
	}
	if si.IsDir() {
		if !o.recursive {
			return fmt.Errorf("-r not specified; omitting directory '%s'", src)
		}
		return copyDir(src, dst, si, o)
	}

	di, err := os.Stat(dst)
	if err == nil {
		if di.IsDir() {
			return fmt.Errorf("cannot overwrite directory '%s' with non-directory", dst)
		}
		if os.SameFile(si, di) {
			return fmt.Errorf("'%s' and '%s' are the same file", src, dst)
		}
		switch {
		case o.noClobber:
			return nil
		case o.update && !si.ModTime().After(di.ModTime()):
			return nil
		case o.interactive && !confirm(dst):
			return nil
		}
	}

	if err := copyFile(src, dst, si, o); err != nil {
		return fmt.Errorf("cannot create regular file '%s': %s", dst, reason(err))
	}
	if o.verbose {
		fmt.Printf("'%s' -> '%s'\n", src, dst)
	}
	return nil
}

func copyFile(src, dst string, si fs.FileInfo, o options) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, si.Mode().Perm())
	if err != nil && o.force {
		// -f: remove an unwritable (e.g. read-only) destination and retry.
		if rerr := os.Remove(dst); rerr == nil {
			out, err = os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, si.Mode().Perm())
		}
	}
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if o.preserve {
		return os.Chtimes(dst, si.ModTime(), si.ModTime())
	}
	return nil
}

func copyDir(src, dst string, si fs.FileInfo, o options) error {
	// Refuse to copy a directory into itself (would recurse forever).
	if absSrc, err := filepath.Abs(src); err == nil {
		if absDst, err := filepath.Abs(dst); err == nil {
			rel, err := filepath.Rel(absSrc, absDst)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("cannot copy a directory, '%s', into itself, '%s'", src, dst)
			}
		}
	}
	if di, err := os.Stat(dst); err == nil && !di.IsDir() {
		return fmt.Errorf("cannot overwrite non-directory '%s' with directory '%s'", dst, src)
	}
	if err := os.MkdirAll(dst, 0o777); err != nil {
		return fmt.Errorf("cannot create directory '%s': %s", dst, reason(err))
	}
	if o.verbose {
		fmt.Printf("'%s' -> '%s'\n", src, dst)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("cannot open directory '%s': %s", src, reason(err))
	}
	failed := false
	for _, e := range entries {
		if err := copyPath(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), o); err != nil {
			if err != errReported {
				fmt.Fprintf(os.Stderr, "cp: %s\n", err)
			}
			failed = true
		}
	}
	if o.preserve {
		os.Chtimes(dst, si.ModTime(), si.ModTime())
	}
	if failed {
		return errReported
	}
	return nil
}

func confirm(dst string) bool {
	fmt.Fprintf(os.Stderr, "cp: overwrite '%s'? ", dst)
	line, _ := stdin.ReadString('\n')
	line = strings.TrimSpace(line)
	return line != "" && (line[0] == 'y' || line[0] == 'Y')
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

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "cp: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "cp: %s\nTry 'cp --help' for more information.\n", msg)
	os.Exit(1)
}
