// mv - move (rename) files (GNU coreutils style).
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

const usage = `Usage: mv [OPTION]... SOURCE... DEST
   or: mv [OPTION]... -t DIRECTORY SOURCE...
Rename SOURCE to DEST, or move SOURCE(s) to DIRECTORY.

  -f, --force              do not prompt before overwriting (default)
  -i, --interactive        prompt before overwrite
  -n, --no-clobber         do not overwrite an existing file
  -t, --target-directory=DIRECTORY  move all SOURCE arguments into DIRECTORY
  -T, --no-target-directory         treat DEST as a normal file
  -u, --update             move only when SOURCE is newer than DEST
  -v, --verbose            explain what is being done
      --help               display this help and exit
      --version            output version information and exit

Wildcards in SOURCE are expanded.
`

type options struct {
	interactive, noClobber, update, verbose, noTargetDir bool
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
				o.interactive, o.noClobber = false, false
			case "interactive":
				o.interactive, o.noClobber = true, false
			case "no-clobber":
				o.noClobber, o.interactive = true, false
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
				fmt.Println("mv (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i := 1; i < len(arg); i++ {
				switch arg[i] {
				case 'f':
					o.interactive, o.noClobber = false, false
				case 'i':
					o.interactive, o.noClobber = true, false
				case 'n':
					o.noClobber, o.interactive = true, false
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
	// "mv dir DIR": DIR exists only because names ignore case. Rename the
	// directory instead of moving it inside itself.
	if destIsDir && target == "" && len(srcs) == 1 && caseOnlyRename(srcs[0], dest) {
		destIsDir = false
	}

	status := 0
	for _, src := range srcs {
		d := dest
		if destIsDir {
			d = filepath.Join(dest, filepath.Base(filepath.Clean(src)))
		}
		if err := move(src, d, o); err != nil {
			fmt.Fprintf(os.Stderr, "mv: %s\n", err)
			status = 1
		}
	}
	os.Exit(status)
}

// caseOnlyRename reports whether src and dst name the same file and differ
// only in letter case, as in "foo" -> "FOO" on a case-insensitive filesystem.
func caseOnlyRename(src, dst string) bool {
	a, errA := filepath.Abs(src)
	b, errB := filepath.Abs(dst)
	if errA != nil || errB != nil || a == b || !strings.EqualFold(a, b) {
		return false
	}
	si, errA := os.Lstat(src)
	di, errB := os.Lstat(dst)
	return errA == nil && errB == nil && os.SameFile(si, di)
}

func move(src, dst string, o options) error {
	si, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("cannot stat '%s': %s", src, reason(err))
	}
	// Refuse before touching dst: the code below may remove an empty dst.
	if si.IsDir() && !caseOnlyRename(src, dst) {
		if abs, err := filepath.Abs(src); err == nil {
			if absD, err := filepath.Abs(dst); err == nil {
				rel, err := filepath.Rel(abs, absD)
				if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					return fmt.Errorf("cannot move '%s' to a subdirectory of itself, '%s'", src, dst)
				}
			}
		}
	}

	di, err := os.Lstat(dst)
	if err == nil {
		if os.SameFile(si, di) && strings.EqualFold(filepath.Clean(src), filepath.Clean(dst)) {
			// case-only rename on a case-insensitive filesystem: allow
		} else if os.SameFile(si, di) {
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
		if di.IsDir() && !si.IsDir() {
			return fmt.Errorf("cannot overwrite directory '%s' with non-directory", dst)
		}
		if !di.IsDir() && si.IsDir() {
			return fmt.Errorf("cannot overwrite non-directory '%s' with directory '%s'", dst, src)
		}
		if !os.SameFile(si, di) {
			if di.IsDir() {
				if err := os.Remove(dst); err != nil {
					return fmt.Errorf("cannot move '%s' to '%s': Directory not empty", src, dst)
				}
			} else if err := os.Remove(dst); err != nil {
				return fmt.Errorf("cannot remove '%s': %s", dst, reason(err))
			}
		}
	}

	if err := os.Rename(src, dst); err != nil {
		// Likely a cross-volume move: copy then delete (files only).
		if si.IsDir() || si.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("cannot move '%s' to '%s': %s", src, dst, reason(err))
		}
		if cerr := copyThenRemove(src, dst, si); cerr != nil {
			return fmt.Errorf("cannot move '%s' to '%s': %s", src, dst, reason(cerr))
		}
	}
	if o.verbose {
		fmt.Printf("renamed '%s' -> '%s'\n", src, dst)
	}
	return nil
}

func copyThenRemove(src, dst string, si fs.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, si.Mode().Perm())
	if err != nil {
		in.Close()
		return err
	}
	_, err = io.Copy(out, in)
	in.Close()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return err
	}
	os.Chtimes(dst, si.ModTime(), si.ModTime())
	return os.Remove(src)
}

func confirm(dst string) bool {
	fmt.Fprintf(os.Stderr, "mv: overwrite '%s'? ", dst)
	line, _ := stdin.ReadString('\n')
	line = strings.TrimSpace(line)
	return line != "" && (line[0] == 'y' || line[0] == 'Y')
}

func reason(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err.Error()
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "mv: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "mv: %s\nTry 'mv --help' for more information.\n", msg)
	os.Exit(1)
}
