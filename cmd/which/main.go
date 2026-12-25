// which - locate a command on PATH (GNU which style, Windows-aware).
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const usage = `Usage: which [OPTION]... COMMAND...
Write the full path of COMMAND(s) to standard output.

  -a, --all      print all matches in PATH, not just the first
  -s, --silent   print nothing, only return an exit status
      --help     display this help and exit
      --version  output version information and exit

Searches each directory in PATH, trying every extension in PATHEXT
(.COM;.EXE;.BAT;...). The current directory is not searched unless it is
in PATH. Exit status is 0 if all COMMANDs were found, 1 otherwise.
`

func main() {
	var all, silent bool
	var names []string

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			names = append(names, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			names = append(names, arg)
		case strings.HasPrefix(arg, "--"):
			switch arg {
			case "--all":
				all = true
			case "--silent", "--quiet":
				silent = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("which (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, opt := range arg[1:] {
				switch opt {
				case 'a':
					all = true
				case 's':
					silent = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", opt))
				}
			}
		}
	}

	if len(names) == 0 {
		fmt.Fprintln(os.Stderr, "which: missing operand\nTry 'which --help' for more information.")
		os.Exit(1)
	}

	dirs := filepath.SplitList(os.Getenv("PATH"))
	exts := pathExts()

	status := 0
	for _, name := range names {
		matches := find(name, dirs, exts, all)
		if len(matches) == 0 {
			status = 1
			if !silent {
				fmt.Fprintf(os.Stderr, "which: no %s in (%s)\n", name, os.Getenv("PATH"))
			}
			continue
		}
		if !silent {
			for _, m := range matches {
				fmt.Println(m)
			}
		}
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "which: %s\nTry 'which --help' for more information.\n", msg)
	os.Exit(1)
}

func pathExts() []string {
	pe := os.Getenv("PATHEXT")
	if pe == "" {
		pe = ".COM;.EXE;.BAT;.CMD"
	}
	var exts []string
	for _, e := range strings.Split(pe, ";") {
		if e != "" {
			exts = append(exts, strings.ToLower(e))
		}
	}
	return exts
}

// find returns the matches for name; just the first unless all is set.
func find(name string, dirs, exts []string, all bool) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) bool {
		key := strings.ToLower(p)
		if seen[key] {
			return false
		}
		seen[key] = true
		out = append(out, p)
		return !all
	}

	// A name with a directory part is checked directly, not via PATH.
	if strings.ContainsAny(name, `/\`) {
		for _, p := range candidates(name, exts) {
			if isExecutable(p, exts) && add(p) {
				break
			}
		}
		return out
	}

	for _, d := range dirs {
		if d == "" {
			continue
		}
		d = strings.Trim(d, `"`)
		for _, p := range candidates(filepath.Join(d, name), exts) {
			if isExecutable(p, exts) && add(p) {
				return out
			}
		}
	}
	return out
}

// candidates lists the file names to try for base: as given if it already
// ends in a PATHEXT extension, otherwise with each extension appended.
func candidates(base string, exts []string) []string {
	if hasExt(base, exts) {
		return []string{base}
	}
	var c []string
	for _, e := range exts {
		c = append(c, base+e)
	}
	return c
}

func hasExt(p string, exts []string) bool {
	e := strings.ToLower(filepath.Ext(p))
	for _, x := range exts {
		if x == e {
			return true
		}
	}
	return false
}

func isExecutable(p string, exts []string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir() && hasExt(p, exts)
}
