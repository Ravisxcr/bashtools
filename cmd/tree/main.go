// tree - list contents of directories in a tree-like format.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"wintools/internal/fsutil"
)

const usage = `Usage: tree [OPTION]... [DIRECTORY]...
List the contents of directories in a tree-like format.

  -a             list all files, including those starting with .
  -d             list directories only
  -f             print the full path prefix for each file
  -F             append indicator (/ for directories, * for executables)
  -h             print sizes in human readable form
  -s             print the size in bytes of each file
  -i             do not print indentation lines
  -L LEVEL       descend only LEVEL directories deep
  -P PATTERN     list only files matching the wildcard PATTERN
  -I PATTERN     do not list files matching the wildcard PATTERN
  -r             sort in reverse order
  -t             sort by modification time, newest first
  --dirsfirst    list directories before files
  --noreport     omit the file and directory count at the end
  --ascii        use ASCII characters for the tree lines
  --help         display this help and exit
  --version      output version information and exit

Patterns may be separated with | and match file base names.
`

type options struct {
	all, dirsOnly, fullPath, classify, human, size, noIndent bool
	level                                                    int
	include, exclude                                         []string
	reverse, byTime, dirsFirst, noReport                     bool
	branch, last, vert, blank                                string
}

type counts struct{ dirs, files int }

func main() {
	o := options{level: -1, branch: "├── ", last: "└── ", vert: "│   ", blank: "    "}
	var roots []string

	args := os.Args[1:]
	next := func(name string) string {
		if len(args) == 0 {
			fatalUsage(fmt.Sprintf("missing argument to -%s", name))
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
			roots = append(roots, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			roots = append(roots, arg)
		case strings.HasPrefix(arg, "--"):
			switch arg[2:] {
			case "dirsfirst":
				o.dirsFirst = true
			case "noreport":
				o.noReport = true
			case "ascii":
				o.branch, o.last, o.vert, o.blank = "|-- ", "`-- ", "|   ", "    "
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("tree (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for i := 1; i < len(arg); i++ {
				value := func() string {
					opt := string(arg[i])
					v := arg[i+1:]
					i = len(arg)
					if v == "" {
						return next(opt)
					}
					return v
				}
				switch arg[i] {
				case 'a':
					o.all = true
				case 'd':
					o.dirsOnly = true
				case 'f':
					o.fullPath = true
				case 'F':
					o.classify = true
				case 'h':
					o.human, o.size = true, true
				case 's':
					o.size = true
				case 'i':
					o.noIndent = true
				case 'r':
					o.reverse = true
				case 't':
					o.byTime = true
				case 'C', 'n':
				case 'L':
					n, err := strconv.Atoi(value())
					if err != nil || n < 1 {
						fatal("Invalid level, must be greater than 0.")
					}
					o.level = n
				case 'P':
					o.include = append(o.include, strings.Split(value(), "|")...)
				case 'I':
					o.exclude = append(o.exclude, strings.Split(value(), "|")...)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", arg[i]))
				}
			}
		}
	}

	if len(roots) == 0 {
		roots = []string{"."}
	} else {
		roots = fsutil.ExpandArgs(roots)
	}

	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	var total counts
	status := 0
	for _, root := range roots {
		fi, err := os.Stat(root)
		if err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "tree: %s [%s]\n", root, reason(err))
			status = 2
			continue
		}
		out.WriteString(label(root, root, fi, o) + "\n")
		if fi.IsDir() {
			walk(out, root, "", 1, o, &total)
		}
	}
	if !o.noReport {
		out.WriteString("\n")
		d := fmt.Sprintf("%d %s", total.dirs, plural(total.dirs, "directory", "directories"))
		if o.dirsOnly {
			out.WriteString(d + "\n")
		} else {
			out.WriteString(d + fmt.Sprintf(", %d %s\n", total.files, plural(total.files, "file", "files")))
		}
	}
	out.Flush()
	os.Exit(status)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func walk(out *bufio.Writer, dir, prefix string, depth int, o options, total *counts) {
	des, err := os.ReadDir(dir)
	if err != nil {
		out.Flush()
		fmt.Fprintf(os.Stderr, "tree: %s [%s]\n", dir, reason(err))
		return
	}

	type item struct {
		name string
		path string
		info fs.FileInfo
	}
	var items []item
	for _, de := range des {
		name := de.Name()
		if !o.all && strings.HasPrefix(name, ".") {
			continue
		}
		p := joinPath(dir, name)
		fi, err := os.Stat(p)
		if err != nil {
			if fi, err = de.Info(); err != nil {
				continue
			}
		}
		if o.dirsOnly && !fi.IsDir() {
			continue
		}
		if matchAny(o.exclude, name) {
			continue
		}
		if !fi.IsDir() && len(o.include) > 0 && !matchAny(o.include, name) {
			continue
		}
		items = append(items, item{name, p, fi})
	}

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if o.dirsFirst && a.info.IsDir() != b.info.IsDir() {
			return a.info.IsDir()
		}
		var less bool
		if o.byTime && !a.info.ModTime().Equal(b.info.ModTime()) {
			less = a.info.ModTime().After(b.info.ModTime())
		} else {
			an, bn := strings.ToLower(a.name), strings.ToLower(b.name)
			if an == bn {
				an, bn = a.name, b.name
			}
			less = an < bn
		}
		if o.reverse {
			return !less
		}
		return less
	})

	for i, it := range items {
		isLast := i == len(items)-1
		conn, ext := o.branch, o.vert
		if isLast {
			conn, ext = o.last, o.blank
		}
		if o.noIndent {
			conn, ext = "", ""
		}
		out.WriteString(prefix + conn + label(it.name, it.path, it.info, o) + "\n")
		if it.info.IsDir() {
			total.dirs++
			if o.level < 0 || depth < o.level {
				walk(out, it.path, prefix+ext, depth+1, o, total)
			}
		} else {
			total.files++
		}
	}
}

func label(name, path string, fi fs.FileInfo, o options) string {
	var sb strings.Builder
	if o.size {
		sz := strconv.FormatInt(fi.Size(), 10)
		if o.human {
			sz = humanSize(fi.Size())
		}
		sb.WriteString("[" + fmt.Sprintf("%*s", 5, sz) + "]  ")
	}
	if o.fullPath {
		sb.WriteString(filepath.ToSlash(path))
	} else {
		sb.WriteString(name)
	}
	if o.classify {
		switch {
		case fi.IsDir():
			sb.WriteString("/")
		case isExec(fi.Name()):
			sb.WriteString("*")
		}
	}
	return sb.String()
}

func humanSize(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10)
	}
	const units = "KMGTPE"
	f := float64(n)
	i := -1
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	// Decide the format on the rounded value, so 9.99K prints as "10K"
	// and 1023.9K as "1.0M" rather than "10.0K" and "1024K".
	if r := math.Round(f*10) / 10; r < 10 {
		return fmt.Sprintf("%.1f%c", r, units[i])
	}
	if math.Round(f) >= 1024 && i < len(units)-1 {
		return fmt.Sprintf("1.0%c", units[i+1])
	}
	return fmt.Sprintf("%.0f%c", math.Round(f), units[i])
}

func isExec(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".exe", ".bat", ".cmd", ".com", ".ps1":
		return true
	}
	return false
}

func matchAny(globs []string, name string) bool {
	for _, g := range globs {
		if ok, _ := filepath.Match(g, name); ok {
			return true
		}
	}
	return false
}

func reason(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "error opening dir"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func fatal(msg string) {
	fmt.Fprintf(os.Stderr, "tree: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "tree: %s\nTry 'tree --help' for more information.\n", msg)
	os.Exit(1)
}

// joinPath is filepath.Join, except that it keeps a leading "./" the way GNU
// does: listing "." shows "./sub", not "sub".
func joinPath(dir, name string) string {
	p := filepath.Join(dir, name)
	if dir == "." || strings.HasPrefix(dir, "./") || strings.HasPrefix(dir, `.\`) {
		return "." + string(filepath.Separator) + p
	}
	return p
}
