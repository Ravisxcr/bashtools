// ls - list directory contents (GNU coreutils style).
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wintools/internal/fsutil"
)

const usage = `Usage: ls [OPTION]... [FILE]...
List information about the FILEs (the current directory by default).

  -a, --all                do not ignore entries starting with .
  -A, --almost-all         do not list implied . and ..
  -d, --directory          list directories themselves, not their contents
  -F, --classify           append indicator (one of */) to entries
  -h, --human-readable     with -l, print sizes like 1K 234M 2G
  -l                       use a long listing format
  -p                       append / to directories
  -r, --reverse            reverse order while sorting
  -R, --recursive          list subdirectories recursively
  -S                       sort by file size, largest first
  -t                       sort by modification time, newest first
  -U                       do not sort; list entries in directory order
  -1                       list one file per line
      --help               display this help and exit
      --version            output version information and exit

Wildcards in FILE are expanded. Only names starting with '.' count as hidden.
`

type options struct {
	all, almostAll, dirOnly    bool
	classify, slashDirs        bool
	human, long, reverse, recu bool
	bySize, byTime, noSort     bool
}

type entry struct {
	name string
	path string
	info fs.FileInfo
}

func main() {
	var o options
	var operands []string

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
			switch arg[2:] {
			case "all":
				o.all = true
			case "almost-all":
				o.almostAll = true
			case "directory":
				o.dirOnly = true
			case "classify":
				o.classify = true
			case "human-readable":
				o.human = true
			case "reverse":
				o.reverse = true
			case "recursive":
				o.recu = true
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("ls (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, c := range arg[1:] {
				switch c {
				case 'a':
					o.all = true
				case 'A':
					o.almostAll = true
				case 'd':
					o.dirOnly = true
				case 'F':
					o.classify = true
				case 'h':
					o.human = true
				case 'l':
					o.long = true
				case 'p':
					o.slashDirs = true
				case 'r':
					o.reverse = true
				case 'R':
					o.recu = true
				case 'S':
					o.bySize = true
				case 't':
					o.byTime = true
				case 'U':
					o.noSort = true
				case '1':
					o.long = false
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}

	if len(operands) == 0 {
		operands = []string{"."}
	} else {
		operands = fsutil.ExpandArgs(operands)
	}

	status := 0
	var files, dirs []entry
	for _, p := range operands {
		fi, err := os.Stat(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ls: cannot access '%s': %s\n", p, reason(err))
			status = 2
			continue
		}
		e := entry{name: p, path: p, info: fi}
		if fi.IsDir() && !o.dirOnly {
			dirs = append(dirs, e)
		} else {
			files = append(files, e)
		}
	}
	sortEntries(files, o)
	sortEntries(dirs, o)

	w := newWriter(os.Stdout)
	printed := false
	if len(files) > 0 {
		printEntries(w, files, o)
		printed = true
	}
	header := len(dirs) > 1 || len(files) > 0 || o.recu
	for _, d := range dirs {
		if listDir(w, d.path, o, header, &printed) {
			status = max(status, 1)
		}
	}
	w.flush()
	os.Exit(status)
}

// listDir lists one directory, recursing if -R. Returns true on error.
func listDir(w *writer, dir string, o options, header bool, printed *bool) bool {
	if *printed {
		w.line("")
	}
	*printed = true
	if header {
		w.line(dir + ":")
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		w.flush()
		fmt.Fprintf(os.Stderr, "ls: cannot open directory '%s': %s\n", dir, reason(err))
		return true
	}
	var es []entry
	for _, de := range des {
		if !o.all && !o.almostAll && strings.HasPrefix(de.Name(), ".") {
			continue
		}
		fi, err := os.Stat(filepath.Join(dir, de.Name()))
		if err != nil {
			if fi, err = de.Info(); err != nil {
				continue
			}
		}
		es = append(es, entry{name: de.Name(), path: joinPath(dir, de.Name()), info: fi})
	}
	if o.all {
		for _, n := range []string{".", ".."} {
			if fi, err := os.Stat(filepath.Join(dir, n)); err == nil {
				es = append(es, entry{name: n, path: filepath.Join(dir, n), info: fi})
			}
		}
	}
	sortEntries(es, o)
	if o.long {
		var total int64
		for _, e := range es {
			total += (e.info.Size() + 1023) / 1024
		}
		w.line(fmt.Sprintf("total %d", total))
	}
	printEntries(w, es, o)

	failed := false
	if o.recu {
		for _, e := range es {
			if e.info.IsDir() && e.name != "." && e.name != ".." {
				if listDir(w, e.path, o, true, printed) {
					failed = true
				}
			}
		}
	}
	return failed
}

func sortEntries(es []entry, o options) {
	if o.noSort {
		return
	}
	sort.SliceStable(es, func(i, j int) bool {
		if o.reverse {
			return less2(es[j], es[i], o)
		}
		return less2(es[i], es[j], o)
	})
}

// less2 reports whether a sorts before b (honouring -r when called for the
// forward order only; reversal is done by the caller swapping arguments).
func less2(a, b entry, o options) bool {
	{
		var less, equal bool
		switch {
		case o.bySize:
			less, equal = a.info.Size() > b.info.Size(), a.info.Size() == b.info.Size()
		case o.byTime:
			less, equal = a.info.ModTime().After(b.info.ModTime()), a.info.ModTime().Equal(b.info.ModTime())
		default:
			equal = true
		}
		if equal {
			less = strings.ToLower(a.name) < strings.ToLower(b.name)
			if strings.EqualFold(a.name, b.name) {
				less = a.name < b.name
			}
		}
		return less
	}
}

func printEntries(w *writer, es []entry, o options) {
	if !o.long {
		for _, e := range es {
			w.line(e.name + indicator(e.info, o))
		}
		return
	}
	sizes := make([]string, len(es))
	width := 0
	for i, e := range es {
		sizes[i] = formatSize(e.info.Size(), o.human)
		width = max(width, len(sizes[i]))
	}
	for i, e := range es {
		w.line(fmt.Sprintf("%s %*s %s %s%s", modeString(e.info), width, sizes[i],
			formatTime(e.info.ModTime()), e.name, indicator(e.info, o)))
	}
}

func indicator(fi fs.FileInfo, o options) string {
	switch {
	case fi.IsDir() && (o.classify || o.slashDirs):
		return "/"
	case o.classify && fi.Mode().IsRegular() && isExec(fi.Name()):
		return "*"
	}
	return ""
}

func isExec(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".exe", ".bat", ".cmd", ".com", ".ps1":
		return true
	}
	return false
}

func modeString(fi fs.FileInfo) string {
	m := fi.Mode()
	b := []byte("-rwxrwxrwx")
	switch {
	case m.IsDir():
		b[0] = 'd'
	case m&fs.ModeSymlink != 0:
		b[0] = 'l'
	}
	// Windows has no group/other permissions: mirror the owner bits.
	perm := m.Perm()
	for i := 0; i < 3; i++ {
		if perm&0o200 == 0 {
			b[2+3*i] = '-'
		}
		if perm&0o100 == 0 && !m.IsDir() && !isExec(fi.Name()) {
			b[3+3*i] = '-'
		}
	}
	return string(b)
}

func formatSize(n int64, human bool) string {
	if !human {
		return fmt.Sprint(n)
	}
	const units = "KMGTPE"
	if n < 1024 {
		return fmt.Sprint(n)
	}
	f := float64(n)
	i := -1
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	// GNU rounds up. Decide the format on the rounded value, so 9.99K
	// prints as "10K" and 1023.9K as "1.0M" rather than "10.0K" and "1024K".
	if c := math.Ceil(f*10) / 10; c < 10 {
		return fmt.Sprintf("%.1f%c", c, units[i])
	}
	if math.Ceil(f) >= 1024 && i < len(units)-1 {
		return fmt.Sprintf("1.0%c", units[i+1])
	}
	return fmt.Sprintf("%.0f%c", math.Ceil(f), units[i])
}

func formatTime(t time.Time) string {
	if time.Since(t) > 180*24*time.Hour || t.After(time.Now().Add(time.Hour)) {
		return t.Format("Jan _2  2006")
	}
	return t.Format("Jan _2 15:04")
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

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "ls: %s\nTry 'ls --help' for more information.\n", msg)
	os.Exit(2)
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
