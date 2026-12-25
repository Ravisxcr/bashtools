// ln - make links between files (GNU coreutils style).
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const usage = `Usage: ln [OPTION]... [-T] TARGET LINK_NAME
  or:  ln [OPTION]... TARGET
  or:  ln [OPTION]... TARGET... DIRECTORY
  or:  ln [OPTION]... -t DIRECTORY TARGET...
Create hard links by default, symbolic links with --symbolic.

  -s, --symbolic            make symbolic links instead of hard links
  -f, --force               remove existing destination files
  -v, --verbose             print name of each linked file
  -n, --no-dereference      treat LINK_NAME as a normal file if it is a
                            symbolic link to a directory
  -T, --no-target-directory treat LINK_NAME as a normal file always
  -t, --target-directory=DIRECTORY  create the links in DIRECTORY
      --junction            with -s: for a directory target, create an NTFS
                            junction (no privilege needed) instead of a
                            symbolic link, via 'cmd /c mklink /J'
      --help                display this help and exit
      --version             output version information and exit

Windows notes: symbolic links need Developer Mode or an elevated prompt
(error 1314 prints a hint). Whether the target is a file or a directory is
detected automatically. A relative symlink TARGET is stored as given and is
interpreted relative to the link's directory. Hard links need NTFS, the same
volume, and a file (not directory) target.
`

type options struct {
	symbolic, force, verbose, noDeref, noTargetDir, junction bool
}

func main() {
	var o options
	var operands []string
	var tdir string
	haveT := false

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
			switch name {
			case "--symbolic":
				o.symbolic = true
			case "--force":
				o.force = true
			case "--verbose":
				o.verbose = true
			case "--no-dereference":
				o.noDeref = true
			case "--no-target-directory":
				o.noTargetDir = true
			case "--junction":
				o.junction = true
			case "--target-directory":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage("option '--target-directory' requires an argument")
					}
					val, args = args[0], args[1:]
				}
				tdir, haveT = val, true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("ln (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i, c := range arg[1:] {
				switch c {
				case 's':
					o.symbolic = true
				case 'f':
					o.force = true
				case 'v':
					o.verbose = true
				case 'n':
					o.noDeref = true
				case 'T':
					o.noTargetDir = true
				case 't':
					rest := arg[1+i+1:]
					if rest != "" {
						tdir = rest
					} else if len(args) > 0 {
						tdir, args = args[0], args[1:]
					} else {
						fatalUsage("option requires an argument -- 't'")
					}
					haveT = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
				if c == 't' {
					break
				}
			}
		}
	}

	if len(operands) == 0 {
		fatalUsage("missing file operand")
	}
	if haveT && o.noTargetDir {
		fatalUsage("cannot combine --target-directory and --no-target-directory")
	}
	if o.junction {
		o.symbolic = true
	}

	type pair struct{ target, link string }
	var jobs []pair
	isDir := func(p string) bool {
		var fi fs.FileInfo
		var err error
		if o.noDeref {
			fi, err = os.Lstat(p)
		} else {
			fi, err = os.Stat(p)
		}
		return err == nil && fi.IsDir()
	}

	switch {
	case haveT:
		if !isDir(tdir) {
			fatal(fmt.Sprintf("target '%s' is not a directory", tdir))
		}
		for _, t := range operands {
			jobs = append(jobs, pair{t, filepath.Join(tdir, filepath.Base(t))})
		}
	case o.noTargetDir:
		if len(operands) != 2 {
			if len(operands) < 2 {
				fatalUsage(fmt.Sprintf("missing destination file operand after '%s'", operands[0]))
			}
			fatalUsage(fmt.Sprintf("extra operand '%s'", operands[2]))
		}
		jobs = append(jobs, pair{operands[0], operands[1]})
	case len(operands) == 1:
		jobs = append(jobs, pair{operands[0], filepath.Base(operands[0])})
	default:
		last := operands[len(operands)-1]
		if isDir(last) {
			for _, t := range operands[:len(operands)-1] {
				jobs = append(jobs, pair{t, filepath.Join(last, filepath.Base(t))})
			}
		} else if len(operands) == 2 {
			jobs = append(jobs, pair{operands[0], last})
		} else {
			fatal(fmt.Sprintf("target '%s' is not a directory", last))
		}
	}

	status := 0
	for _, j := range jobs {
		if err := makeLink(j.target, j.link, o); err != nil {
			fmt.Fprintf(os.Stderr, "ln: %s\n", err)
			status = 1
			continue
		}
		if o.verbose {
			arrow := "=>"
			if o.symbolic {
				arrow = "->"
			}
			fmt.Printf("'%s' %s '%s'\n", j.link, arrow, j.target)
		}
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "ln: %s\nTry 'ln --help' for more information.\n", msg)
	os.Exit(1)
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "ln: %s\n", msg)
	os.Exit(1)
}

func reason(err error) string {
	var le *os.LinkError
	var pe *fs.PathError
	switch {
	case errors.As(err, &le):
		err = le.Err
	case errors.As(err, &pe):
		err = pe.Err
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	if errors.Is(err, fs.ErrExist) {
		return "File exists"
	}
	return err.Error()
}

func makeLink(target, link string, o options) error {
	// Resolve what the target refers to, as seen from the link's location.
	resolved := target
	if o.symbolic && !filepath.IsAbs(target) {
		resolved = filepath.Join(filepath.Dir(link), target)
	}

	if li, err := os.Lstat(link); err == nil {
		if !o.force {
			return fmt.Errorf("failed to create %s link '%s': File exists", kindName(o), link)
		}
		// -f replaces files and links (a junction or symlink is not IsDir
		// under Lstat), never a real directory.
		if li.IsDir() {
			return fmt.Errorf("'%s': cannot overwrite directory", link)
		}
		if same(target, link) && !o.symbolic {
			return fmt.Errorf("'%s' and '%s' are the same file", target, link)
		}
		if err := os.Remove(link); err != nil {
			return fmt.Errorf("cannot remove '%s': %s", link, reason(err))
		}
	}

	if !o.symbolic {
		if fi, err := os.Stat(target); err == nil && fi.IsDir() {
			return fmt.Errorf("%s: hard link not allowed for directory", target)
		}
		if err := os.Link(target, link); err != nil {
			return fmt.Errorf("failed to create hard link '%s' => '%s': %s", link, target, reason(err))
		}
		return nil
	}

	if o.junction {
		fi, err := os.Stat(resolved)
		if err != nil || !fi.IsDir() {
			return fmt.Errorf("failed to create junction '%s': target '%s' is not an existing directory", link, target)
		}
		abs, _ := filepath.Abs(resolved)
		out, err := exec.Command("cmd", "/c", "mklink", "/J", link, abs).CombinedOutput()
		if err != nil {
			return fmt.Errorf("failed to create junction '%s': %s", link, strings.TrimSpace(string(out)))
		}
		return nil
	}

	// os.Symlink picks the file/directory flag by inspecting the target.
	if err := os.Symlink(target, link); err != nil {
		var en syscall.Errno
		if errors.As(err, &en) && en == 1314 {
			return fmt.Errorf("failed to create symbolic link '%s': A required privilege is not held by the client.\n"+
				"ln: hint: enable Windows Developer Mode (Settings > For developers) or run as administrator;\n"+
				"ln: hint: for directories, --junction needs no privilege", link)
		}
		return fmt.Errorf("failed to create symbolic link '%s' -> '%s': %s", link, target, reason(err))
	}
	return nil
}

func kindName(o options) string {
	if o.symbolic {
		return "symbolic"
	}
	return "hard"
}

func same(a, b string) bool {
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}
