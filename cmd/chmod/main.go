// chmod - change file mode bits (GNU coreutils style, Windows mapping).
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: chmod [OPTION]... MODE[,MODE]... FILE...
  or:  chmod [OPTION]... OCTAL-MODE FILE...
  or:  chmod [OPTION]... --reference=RFILE FILE...
Change the mode of each FILE to MODE.

  -c, --changes          like verbose but report only when a change is made
  -f, --silent, --quiet  suppress most error messages
  -v, --verbose          output a diagnostic for every file processed
  -R, --recursive        change files and directories recursively
      --reference=RFILE  use RFILE's mode instead of MODE values
      --help             display this help and exit
      --version          output version information and exit

MODE is an octal number (e.g. 644, 0755) or a symbolic mode such as
u+x, a-w, go=r, ug=rw,o-rwx (no WHO means 'a', filtered by umask 022).

Windows mapping: only the read-only file attribute exists. It is derived
from the owner write bit (0200) of the resulting mode:
  owner write bit absent  -> read-only attribute SET
  owner write bit present -> read-only attribute CLEARED
All read/execute bits and all group/other bits are accepted but are no-ops.
The "current" mode used as the base for symbolic modes is 0666 (0777 for
directories) when writable, or 0444 (0555) when read-only.
Wildcards in FILE are expanded.
`

const umask = 0o022

type options struct {
	changes, silent, verbose, recursive bool
}

func main() {
	var o options
	var operands []string
	var ref string
	haveRef := false

	args := os.Args[1:]
	haveMode := func() bool { return haveRef || len(operands) > 0 }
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
			case "--changes":
				o.changes = true
			case "--silent", "--quiet":
				o.silent = true
			case "--verbose":
				o.verbose = true
			case "--recursive":
				o.recursive = true
			case "--reference":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage("option '--reference' requires an argument")
					}
					val, args = args[0], args[1:]
				}
				ref, haveRef = val, true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("chmod (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			// A mode such as -w or -x looks like an option cluster; if it is
			// not made purely of known flags and no mode was seen, it is a mode.
			if strings.Trim(arg[1:], "cfvR") != "" {
				if !haveMode() {
					operands = append(operands, arg)
					continue
				}
				fatalUsage(fmt.Sprintf("invalid option -- '%c'", rune(strings.Trim(arg[1:], "cfvR")[0])))
			}
			for _, c := range arg[1:] {
				switch c {
				case 'c':
					o.changes = true
				case 'f':
					o.silent = true
				case 'v':
					o.verbose = true
				case 'R':
					o.recursive = true
				}
			}
		}
	}

	var modeStr string
	if haveRef {
		if len(operands) == 0 {
			fatalUsage("missing operand")
		}
	} else {
		if len(operands) == 0 {
			fatalUsage("missing operand")
		}
		modeStr, operands = operands[0], operands[1:]
		if len(operands) == 0 {
			fatalUsage(fmt.Sprintf("missing operand after '%s'", modeStr))
		}
	}

	var refMode uint32
	if haveRef {
		fi, err := os.Stat(ref)
		if err != nil {
			fmt.Fprintf(os.Stderr, "chmod: failed to get attributes of '%s': %s\n", ref, reason(err))
			os.Exit(1)
		}
		refMode = uint32(fi.Mode().Perm())
	} else if _, err := parseMode(modeStr, 0o666, false); err != nil {
		fatalUsage(fmt.Sprintf("invalid mode: '%s'", modeStr))
	}

	status := 0
	for _, f := range fsutil.ExpandArgs(operands) {
		if !process(f, modeStr, haveRef, refMode, o) {
			status = 1
		}
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "chmod: %s\nTry 'chmod --help' for more information.\n", msg)
	os.Exit(1)
}

func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	return err.Error()
}

func process(root, modeStr string, haveRef bool, refMode uint32, o options) bool {
	ok := true
	if !o.recursive {
		return apply(root, modeStr, haveRef, refMode, o)
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if !o.silent {
				fmt.Fprintf(os.Stderr, "chmod: cannot access '%s': %s\n", p, reason(err))
			}
			ok = false
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil // never follow or change symlinks when recursing
		}
		if !apply(p, modeStr, haveRef, refMode, o) {
			ok = false
		}
		return nil
	})
	return ok && err == nil
}

// currentMode synthesises POSIX-style bits from the read-only attribute.
func currentMode(fi fs.FileInfo) uint32 {
	var m uint32 = 0o666
	if fi.IsDir() {
		m = 0o777
	}
	if fi.Mode().Perm()&0o200 == 0 {
		m &^= 0o222
	}
	return m
}

func apply(path, modeStr string, haveRef bool, refMode uint32, o options) bool {
	fi, err := os.Stat(path)
	if err != nil {
		if !o.silent {
			fmt.Fprintf(os.Stderr, "chmod: cannot access '%s': %s\n", path, reason(err))
		}
		return false
	}
	old := currentMode(fi)
	nm := refMode
	if !haveRef {
		nm, err = parseMode(modeStr, old, fi.IsDir())
		if err != nil {
			fmt.Fprintf(os.Stderr, "chmod: invalid mode: '%s'\n", modeStr)
			return false
		}
	}
	// Normalise to what Windows can represent.
	eff := old
	if nm&0o200 == 0 {
		eff &^= 0o222
	} else {
		eff |= 0o200
		if old&0o222 == 0 {
			eff |= 0o222
		}
	}
	changed := (nm&0o200 == 0) != (old&0o200 == 0)
	if changed {
		if err := os.Chmod(path, fs.FileMode(nm&0o777)); err != nil {
			if !o.silent {
				fmt.Fprintf(os.Stderr, "chmod: changing permissions of '%s': %s\n", path, reason(err))
			}
			return false
		}
	}
	switch {
	case changed && (o.verbose || o.changes):
		fmt.Printf("mode of '%s' changed from %04o to %04o\n", path, old, nm&0o777)
	case !changed && o.verbose:
		fmt.Printf("mode of '%s' retained as %04o\n", path, old)
	}
	return true
}

// parseMode computes the new mode bits from an octal or symbolic spec,
// given the current mode. Pure function; used by tests.
func parseMode(spec string, cur uint32, isDir bool) (uint32, error) {
	if spec == "" {
		return 0, errors.New("empty mode")
	}
	if spec[0] >= '0' && spec[0] <= '7' {
		v, err := strconv.ParseUint(spec, 8, 32)
		if err != nil || v > 0o7777 {
			return 0, errors.New("invalid octal mode")
		}
		return uint32(v), nil
	}
	mode := cur
	for _, clause := range strings.Split(spec, ",") {
		var err error
		mode, err = applyClause(clause, mode, isDir)
		if err != nil {
			return 0, err
		}
	}
	return mode, nil
}

func applyClause(c string, mode uint32, isDir bool) (uint32, error) {
	i := 0
	var who uint32
	for i < len(c) {
		switch c[i] {
		case 'u':
			who |= 0o4700
		case 'g':
			who |= 0o2070
		case 'o':
			who |= 0o1007
		case 'a':
			who |= 0o7777
		default:
			goto ops
		}
		i++
	}
ops:
	noWho := who == 0
	if noWho {
		who = 0o7777
	}
	if i >= len(c) {
		return 0, errors.New("missing operator")
	}
	for i < len(c) {
		op := c[i]
		if op != '+' && op != '-' && op != '=' {
			return 0, errors.New("bad operator")
		}
		i++
		var perm uint32
		if i < len(c) && (c[i] == 'u' || c[i] == 'g' || c[i] == 'o') {
			src := (mode >> map[byte]uint{'u': 6, 'g': 3, 'o': 0}[c[i]]) & 7
			perm = src<<6 | src<<3 | src
			i++
		} else {
			for i < len(c) && strings.IndexByte("rwxXst", c[i]) >= 0 {
				switch c[i] {
				case 'r':
					perm |= 0o444
				case 'w':
					perm |= 0o222
				case 'x':
					perm |= 0o111
				case 'X':
					if isDir || mode&0o111 != 0 {
						perm |= 0o111
					}
				case 's':
					perm |= 0o6000
				case 't':
					perm |= 0o1000
				}
				i++
			}
		}
		mask := who
		if noWho {
			mask &^= umask
		}
		bits := perm & mask
		switch op {
		case '+':
			mode |= bits
		case '-':
			mode &^= bits
		case '=':
			clear := mask & 0o777
			if noWho {
				clear = 0o777 &^ umask
			}
			mode = (mode &^ clear) | bits
		}
		if i < len(c) && c[i] != '+' && c[i] != '-' && c[i] != '=' {
			return 0, errors.New("bad character in mode")
		}
	}
	return mode, nil
}
