// mktemp - create a temporary file or directory (GNU coreutils style).
package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const usage = `Usage: mktemp [OPTION]... [TEMPLATE]
Create a temporary file or directory, safely, and print its name.
TEMPLATE must contain at least 3 consecutive 'X's in last component.
If TEMPLATE is not specified, use tmp.XXXXXXXXXX, and --tmpdir is implied.
Files are created u+rw, and directories u+rwx.

  -d, --directory     create a directory, not a file
  -u, --dry-run       do not create anything; merely print a name (unsafe)
  -q, --quiet         suppress diagnostics about file/dir-creation failure
      --suffix=SUFF   append SUFF to TEMPLATE; SUFF must not contain a slash.
                        This option is implied if TEMPLATE does not end in X
  -p DIR, --tmpdir[=DIR]  interpret TEMPLATE relative to DIR; if DIR is not
                        specified, use $TMPDIR if set, else the Windows
                        temporary directory (%TMP%, %TEMP%).  With this
                        option, TEMPLATE must not be an absolute name; unlike
                        with -t, TEMPLATE may contain slashes, but mktemp
                        creates only the final component
  -t                  interpret TEMPLATE as a single file name component,
                        relative to a directory: $TMPDIR, if set; else the
                        directory specified via -p; else the Windows
                        temporary directory [deprecated]
      --help          display this help and exit
      --version       output version information and exit

Both '/' and '\' count as directory separators.  The X's are replaced with
random letters and digits; files are created with exclusive access, so an
existing file is never reused.
`

const defaultTemplate = "tmp.XXXXXXXXXX"

type options struct {
	dir, dryRun, quiet, t bool
	suffix                string
	hasSuffix             bool
	tmpdir                string
	useTmpdir             bool
}

func main() {
	var o options
	var templates []string

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			templates = append(templates, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			templates = append(templates, arg)
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg, "=")
			switch name {
			case "--directory":
				o.dir = true
			case "--dry-run":
				o.dryRun = true
			case "--quiet":
				o.quiet = true
			case "--suffix":
				if !hasVal {
					if len(args) == 0 {
						fatalUsage(fmt.Sprintf("option '%s' requires an argument", name))
					}
					val = args[0]
					args = args[1:]
				}
				o.suffix, o.hasSuffix = val, true
			case "--tmpdir":
				// Optional argument: only the --tmpdir=DIR form takes one.
				o.useTmpdir = true
				o.tmpdir = val
			case "--help":
				io.WriteString(os.Stdout, usage)
				return
			case "--version":
				fmt.Println("mktemp (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			short := arg[1:]
			for i := 0; i < len(short); i++ {
				switch ch := short[i]; ch {
				case 'd':
					o.dir = true
				case 'u':
					o.dryRun = true
				case 'q':
					o.quiet = true
				case 't':
					o.t = true
				case 'p':
					val := short[i+1:]
					if val == "" {
						if len(args) == 0 {
							fatalUsage("option requires an argument -- 'p'")
						}
						val = args[0]
						args = args[1:]
					}
					o.useTmpdir, o.tmpdir = true, val
					i = len(short)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", ch))
				}
			}
		}
	}

	if len(templates) > 1 {
		fatalUsage("too many templates")
	}
	template := defaultTemplate
	if len(templates) == 1 {
		template = templates[0]
	} else {
		o.useTmpdir = true
	}

	path, err := resolveTemplate(template, &o)
	if err != nil {
		fatal(err.Error())
	}

	name, err := create(path, o.suffix, o.dir, o.dryRun)
	if err != nil {
		if !o.quiet {
			what := "file"
			if o.dir {
				what = "directory"
			}
			fmt.Fprintf(os.Stderr, "mktemp: failed to create %s via template '%s': %s\n", what, path+o.suffix, describe(err))
		}
		os.Exit(1)
	}
	fmt.Println(name)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "mktemp: %s\nTry 'mktemp --help' for more information.\n", msg)
	os.Exit(1)
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "mktemp: %s\n", msg)
	os.Exit(1)
}

func isSep(c byte) bool { return c == '/' || c == '\\' }

// tempDir is $TMPDIR if set, else the Windows temp directory.
func tempDir() string {
	if d := os.Getenv("TMPDIR"); d != "" {
		return d
	}
	return os.TempDir()
}

// resolveTemplate splits off an implied suffix, validates the template and
// returns the full path (without suffix) whose trailing X's get replaced.
// It sets o.suffix to the effective suffix.
func resolveTemplate(template string, o *options) (string, error) {
	if o.hasSuffix {
		if strings.ContainsAny(o.suffix, `/\`) {
			return "", fmt.Errorf("invalid suffix '%s', contains directory separator", o.suffix)
		}
		if !strings.HasSuffix(template, "X") {
			return "", fmt.Errorf("with --suffix, template '%s' must end in X", template)
		}
	} else if i := strings.LastIndexByte(template, 'X'); i >= 0 {
		// Whatever follows the last X is an implied suffix.
		o.suffix = template[i+1:]
		template = template[:i+1]
		if strings.ContainsAny(o.suffix, `/\`) {
			return "", fmt.Errorf("too few X's in template '%s'", template+o.suffix)
		}
	}
	if countX(template) < 3 {
		return "", fmt.Errorf("too few X's in template '%s'", template+o.suffix)
	}

	switch {
	case o.t:
		if strings.ContainsAny(template, `/\`) || filepath.VolumeName(template) != "" {
			return "", fmt.Errorf("invalid template, '%s', contains directory separator", template)
		}
		dir := os.Getenv("TMPDIR")
		if dir == "" {
			dir = o.tmpdir
		}
		if dir == "" {
			dir = os.TempDir()
		}
		return filepath.Join(dir, template), nil
	case o.useTmpdir:
		if filepath.IsAbs(template) || filepath.VolumeName(template) != "" || isSep(template[0]) {
			return "", fmt.Errorf("invalid template, '%s'; with --tmpdir, it may not be absolute", template)
		}
		dir := o.tmpdir
		if dir == "" {
			dir = tempDir()
		}
		return filepath.Join(dir, template), nil
	}
	return template, nil
}

// countX returns the number of trailing X's in s.
func countX(s string) int {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == 'X'; i-- {
		n++
	}
	return n
}

const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// fill replaces the trailing X's of path with random characters.
func fill(path string) string {
	n := countX(path)
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return path[:len(path)-n] + string(b)
}

// create makes a new file (or directory) from the template, retrying on
// name collisions, and returns its name. With dryRun it only picks a name
// that does not currently exist.
func create(path, suffix string, dir, dryRun bool) (string, error) {
	var err error
	for attempt := 0; attempt < 10000; attempt++ {
		name := fill(path) + suffix
		switch {
		case dryRun:
			if _, err = os.Lstat(name); errors.Is(err, fs.ErrNotExist) {
				return name, nil
			} else if err == nil {
				err = fs.ErrExist
			}
		case dir:
			if err = os.Mkdir(name, 0o700); err == nil {
				return name, nil
			}
		default:
			var f *os.File
			if f, err = os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
				return name, f.Close()
			}
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", err
}

// describe turns an error into a short GNU-like reason.
func describe(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "No such file or directory"
	case errors.Is(err, fs.ErrExist):
		return "File exists"
	case errors.Is(err, fs.ErrPermission):
		return "Permission denied"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}
