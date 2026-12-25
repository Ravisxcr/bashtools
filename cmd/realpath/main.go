// realpath - print the resolved absolute file name (GNU coreutils style,
// Windows-aware).
package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"wintools/internal/fsutil"
)

const usage = `Usage: realpath [OPTION]... FILE...
Print the resolved absolute file name;
all but the last component must exist

  -e, --canonicalize-existing  all components of the path must exist
  -m, --canonicalize-missing   no path components need exist or be a directory
  -L, --logical                resolve '..' components before symlinks
  -P, --physical               resolve symlinks as encountered (default)
  -q, --quiet                  suppress most error messages
      --relative-to=DIR        print the resolved path relative to DIR
      --relative-base=DIR      print absolute paths unless paths below DIR
  -s, --strip, --no-symlinks   don't expand symlinks
  -z, --zero                   end each output line with NUL, not newline
      --help                   display this help and exit
      --version                output version information and exit

Paths are printed in native Windows form (C:\dir\file).  Symbolic links and
junctions are resolved, and existing components get their on-disk spelling.
A drive-relative name (C:foo) is taken relative to that drive's current
directory.  With --relative-to, a path on another volume is printed as an
absolute path.  Wildcards in FILE are expanded.
`

type mode int

const (
	modeDefault mode = iota // all but the last component must exist
	modeExisting
	modeMissing
)

type options struct {
	mode       mode
	logical    bool
	noSymlinks bool
	quiet      bool
	zero       bool
	relTo      string
	relBase    string
}

func main() {
	var o options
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
			name, val, hasVal := strings.Cut(arg, "=")
			needVal := func() string {
				if hasVal {
					return val
				}
				if len(args) == 0 {
					fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
				}
				v := args[0]
				args = args[1:]
				return v
			}
			switch name {
			case "--canonicalize-existing":
				o.mode = modeExisting
			case "--canonicalize-missing":
				o.mode = modeMissing
			case "--logical":
				o.logical = true
			case "--physical":
				o.logical = false
			case "--quiet":
				o.quiet = true
			case "--strip", "--no-symlinks":
				o.noSymlinks = true
			case "--zero":
				o.zero = true
			case "--relative-to":
				o.relTo = needVal()
			case "--relative-base":
				o.relBase = needVal()
			case "--help":
				io.WriteString(os.Stdout, usage)
				return
			case "--version":
				fmt.Println("realpath (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i := 1; i < len(arg); i++ {
				switch ch := arg[i]; ch {
				case 'e':
					o.mode = modeExisting
				case 'm':
					o.mode = modeMissing
				case 'L':
					o.logical = true
				case 'P':
					o.logical = false
				case 'q':
					o.quiet = true
				case 's':
					o.noSymlinks = true
				case 'z':
					o.zero = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}

	if len(files) == 0 {
		fatalUsage("missing operand")
	}
	files = fsutil.ExpandArgs(files)

	// Resolve the --relative-to / --relative-base directories the same way.
	var relTo, relBase string
	var err error
	if o.relTo != "" {
		if relTo, err = canonicalize(o.relTo, o); err != nil {
			fatal(o.relTo, err)
		}
	}
	if o.relBase != "" {
		if relBase, err = canonicalize(o.relBase, o); err != nil {
			fatal(o.relBase, err)
		}
		if relTo == "" {
			relTo = relBase
		} else if !isUnder(relTo, relBase) {
			// GNU: relative-to outside the base disables relative output.
			relTo, relBase = "", ""
		}
	}

	end := "\n"
	if o.zero {
		end = "\x00"
	}
	status := 0
	for _, f := range files {
		p, err := canonicalize(f, o)
		if err != nil {
			if !o.quiet {
				fmt.Fprintf(os.Stderr, "realpath: %s: %s\n", f, describe(err))
			}
			status = 1
			continue
		}
		fmt.Print(relative(p, relTo, relBase), end)
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "realpath: %s\nTry 'realpath --help' for more information.\n", msg)
	os.Exit(1)
}

func fatal(name string, err error) {
	fmt.Fprintf(os.Stderr, "realpath: %s: %s\n", name, describe(err))
	os.Exit(1)
}

var errNotDir = errors.New("Not a directory")

func describe(err error) string {
	switch {
	case errors.Is(err, errNotDir):
		return "Not a directory"
	case errors.Is(err, fs.ErrNotExist):
		return "No such file or directory"
	case errors.Is(err, fs.ErrPermission):
		return "Permission denied"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func isSep(c byte) bool { return c == '/' || c == '\\' }

// rawAbs makes p absolute without cleaning '..' (so physical mode can
// apply them after resolving symlinks).
func rawAbs(p string) (string, error) {
	if filepath.IsAbs(p) {
		return p, nil
	}
	vol := filepath.VolumeName(p)
	rest := p[len(vol):]
	if vol != "" && (rest == "" || !isSep(rest[0])) {
		// Drive-relative "C:foo": relative to that drive's current dir.
		base, err := filepath.Abs(vol + ".")
		if err != nil {
			return "", err
		}
		return base + `\` + rest, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if rest != "" && isSep(rest[0]) { // "\foo": root of the current drive
		return filepath.VolumeName(wd) + rest, nil
	}
	return wd + `\` + p, nil
}

// splitComponents returns the volume root ("C:\", "\\srv\share\") and the
// non-empty components of an absolute path.
func splitComponents(abs string) (string, []string) {
	vol := filepath.VolumeName(abs)
	var comps []string
	for _, c := range strings.FieldsFunc(abs[len(vol):], func(r rune) bool { return r == '/' || r == '\\' }) {
		comps = append(comps, c)
	}
	return vol + `\`, comps
}

// canonicalize implements realpath's resolution for one name.
func canonicalize(name string, o options) (string, error) {
	if name == "" {
		return "", &fs.PathError{Op: "realpath", Path: name, Err: fs.ErrNotExist}
	}
	abs, err := rawAbs(name)
	if err != nil {
		return "", err
	}
	if o.logical || o.noSymlinks {
		abs = filepath.Clean(abs)
	}
	root, comps := splitComponents(abs)
	resolved := filepath.Clean(root)
	if !o.noSymlinks {
		if r, err := filepath.EvalSymlinks(resolved); err == nil {
			resolved = r
		}
	}
	missing := false // a component so far did not exist (only with -m)
	for i, c := range comps {
		last := i == len(comps)-1
		switch c {
		case ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, c)
		if missing {
			resolved = next
			continue
		}
		fi, err := os.Lstat(next)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) && !isNotFoundErrno(err) {
				return "", err
			}
			if o.mode == modeExisting || (o.mode == modeDefault && !last) {
				return "", &fs.PathError{Op: "lstat", Path: next, Err: fs.ErrNotExist}
			}
			missing = true
			resolved = next
			continue
		}
		if !o.noSymlinks && (fi.Mode()&fs.ModeSymlink != 0 || fi.Mode()&fs.ModeIrregular != 0) {
			r, err := filepath.EvalSymlinks(next)
			if err != nil {
				// A dangling link counts as a missing component.
				if o.mode == modeExisting || (o.mode == modeDefault && !last) {
					return "", &fs.PathError{Op: "readlink", Path: next, Err: fs.ErrNotExist}
				}
				missing = true
				resolved = next
				continue
			}
			next = r
			if st, err := os.Stat(next); err == nil {
				fi = st
			}
		} else if !o.noSymlinks {
			// Pick up the on-disk spelling of the name.
			if r, err := filepath.EvalSymlinks(next); err == nil {
				next = r
			}
		}
		resolved = next
		if !last && !fi.IsDir() && fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			// With -s a link is kept as is; judge it by its target.
			if st, err := os.Stat(next); err == nil {
				fi = st
			}
		}
		if !last && !fi.IsDir() && o.mode != modeMissing {
			return "", &fs.PathError{Op: "realpath", Path: next, Err: errNotDir}
		}
	}
	return resolved, nil
}

// isNotFoundErrno covers ERROR_PATH_NOT_FOUND (3) and ERROR_INVALID_NAME
// (123), which Lstat returns for paths through a regular file or with odd
// characters.
func isNotFoundErrno(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == 3 || errno == 123 || errno == 267)
}

// isUnder reports whether p is base or inside it (case-insensitively).
func isUnder(p, base string) bool {
	rel, err := filepath.Rel(base, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, `..\`))
}

// relative applies --relative-to / --relative-base to a resolved path.
func relative(p, relTo, relBase string) string {
	if relTo == "" {
		return p
	}
	if relBase != "" && !isUnder(p, relBase) {
		return p
	}
	rel, err := filepath.Rel(relTo, p)
	if err != nil {
		return p // different volumes
	}
	return rel
}
