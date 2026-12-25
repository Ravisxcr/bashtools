// du - estimate file space usage (GNU coreutils style).
package main

import (
	"bufio"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const usage = `Usage: du [OPTION]... [FILE]...
Summarize device usage of the set of FILEs, recursively for directories.
FILE defaults to '.'.

  -a, --all             write counts for all files, not just directories
  -b, --bytes           equivalent to '--apparent-size --block-size=1'
  -c, --total           produce a grand total
  -d, --max-depth=N     print the total for a directory only if it is N or
                        fewer levels below the command line argument
  -h, --human-readable  print sizes in human readable format (1K 234M 2G)
      --si              like -h, but use powers of 1000 not 1024
  -k                    like --block-size=1K (default)
  -m                    like --block-size=1M
  -s, --summarize       display only a total for each argument
  -x, --one-file-system accepted for compatibility (no effect)
      --apparent-size   print apparent sizes rather than disk usage
      --exclude=PATTERN exclude files whose name matches PATTERN
      --help            display this help and exit
      --version         output version information and exit

Without --apparent-size, sizes are rounded up to 4096-byte clusters (an
estimate; the real allocation size is not queried).
`

const cluster = 4096

type options struct {
	all, total, apparent bool
	human                bool
	base                 float64
	unit                 int64 // block size for numeric output
	maxDepth             int
	oneFS                bool
	excludes             []string
}

var out = bufio.NewWriterSize(os.Stdout, 64*1024)

func main() {
	os.Exit(run(os.Args[1:]))
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "du: %s\nTry 'du --help' for more information.\n", msg)
	os.Exit(1)
}

func run(args []string) int {
	defer out.Flush()
	o := options{unit: 1024, base: 1024, maxDepth: -1}
	var files []string

	numArg := func(name string, val string, hasVal bool) int {
		if !hasVal {
			if len(args) == 0 {
				fatalUsage(fmt.Sprintf("option requires an argument -- '%s'", name))
			}
			val, args = args[0], args[1:]
		}
		n, err := strconv.Atoi(val)
		if err != nil || n < 0 {
			fatalUsage(fmt.Sprintf("invalid maximum depth '%s'", val))
		}
		return n
	}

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
			switch name {
			case "--all":
				o.all = true
			case "--bytes":
				o.apparent, o.unit, o.human = true, 1, false
			case "--total":
				o.total = true
			case "--max-depth":
				o.maxDepth = numArg("max-depth", val, hasVal)
			case "--human-readable":
				o.human, o.base = true, 1024
			case "--si":
				o.human, o.base = true, 1000
			case "--summarize":
				o.maxDepth = 0
			case "--one-file-system":
				o.oneFS = true
			case "--apparent-size":
				o.apparent = true
			case "--exclude":
				if !hasVal {
					fatalUsage("option '--exclude' requires an argument")
				}
				o.excludes = append(o.excludes, val)
			case "--help":
				fmt.Print(usage)
				return 0
			case "--version":
				fmt.Println("du (wintools) 0.1")
				return 0
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			cluster := arg[1:]
			for i := 0; i < len(cluster); i++ {
				switch c := cluster[i]; c {
				case 'a':
					o.all = true
				case 'b':
					o.apparent, o.unit, o.human = true, 1, false
				case 'c':
					o.total = true
				case 'h':
					o.human, o.base = true, 1024
				case 'H':
					o.human, o.base = true, 1000
				case 'k':
					o.unit, o.human = 1024, false
				case 'm':
					o.unit, o.human = 1<<20, false
				case 's':
					o.maxDepth = 0
				case 'x':
					o.oneFS = true
				case 'd':
					rest := cluster[i+1:]
					o.maxDepth = numArg("d", rest, rest != "")
					i = len(cluster)
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}
	if len(files) == 0 {
		files = []string{"."}
	}

	status := 0
	var grand int64
	for _, f := range files {
		sz, ok := duRoot(f, &o)
		grand += sz
		if !ok {
			status = 1
		}
	}
	if o.total {
		out.WriteString(o.format(grand) + "\ttotal\n")
	}
	return status
}

// format renders a byte count according to the options.
func (o *options) format(n int64) string {
	if o.human {
		return humanSize(n, o.base)
	}
	return strconv.FormatInt((n+o.unit-1)/o.unit, 10)
}

// humanSize formats like GNU du -h: sizes are rounded up, one decimal
// below 10 units (e.g. 1.5K), whole numbers otherwise.
func humanSize(n int64, base float64) string {
	if float64(n) < base {
		return strconv.FormatInt(n, 10)
	}
	v := float64(n)
	suffix := "KMGTPE"
	i := -1
	for v >= base && i < len(suffix)-1 {
		v /= base
		i++
	}
	if base == 1000 && i == 0 {
		// SI uses lowercase k
		return fmtHuman(v, "k")
	}
	return fmtHuman(v, string(suffix[i]))
}

func fmtHuman(v float64, s string) string {
	if v < 10 {
		return fmt.Sprintf("%.1f%s", math.Ceil(v*10)/10, s)
	}
	return fmt.Sprintf("%d%s", int64(math.Ceil(v)), s)
}

type frame struct {
	path  string
	depth int
	size  int64
}

func (o *options) excluded(name string) bool {
	for _, p := range o.excludes {
		if ok, _ := filepath.Match(p, name); ok {
			return true
		}
	}
	return false
}

func (o *options) fileSize(fi fs.FileInfo) int64 {
	n := fi.Size()
	if fi.IsDir() {
		return 0 // directory entries themselves are not counted
	}
	if o.apparent || n == 0 {
		return n
	}
	return (n + cluster - 1) / cluster * cluster
}

func display(root, path string) string {
	if root == "." && path != "." {
		return "./" + filepath.ToSlash(path)
	}
	return filepath.ToSlash(path)
}

// duRoot walks one command-line argument with a single filepath.WalkDir pass.
// Directory totals are computed with a stack, since WalkDir is pre-order:
// a directory is finalized when the walk moves to something at or above it.
func duRoot(arg string, o *options) (int64, bool) {
	root := filepath.Clean(arg)
	ok := true
	var stack []frame

	pop := func() {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(stack) > 0 {
			stack[len(stack)-1].size += f.size
		}
		if o.maxDepth < 0 || f.depth <= o.maxDepth {
			out.WriteString(o.format(f.size) + "\t" + f.path + "\n")
		}
	}
	var rootTotal int64

	depthOf := func(path string) int {
		if path == root {
			return 0
		}
		rel := path
		if root != "." {
			rel = strings.TrimLeft(path[len(root):], `\/`)
		}
		return strings.Count(rel, string(filepath.Separator)) + 1
	}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			fmt.Fprintf(os.Stderr, "du: cannot access '%s': %s\n", display(root, path), reason(err))
			ok = false
			return nil // a ReadDir failure re-reports the dir; keep going
		}
		depth := depthOf(path)
		for len(stack) > 0 && stack[len(stack)-1].depth >= depth {
			pop()
		}
		if depth > 0 && o.excluded(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		shown := display(root, path)
		if d.IsDir() {
			stack = append(stack, frame{path: shown, depth: depth})
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil {
			fmt.Fprintf(os.Stderr, "du: cannot access '%s': %s\n", shown, reason(ierr))
			ok = false
			return nil
		}
		sz := o.fileSize(fi)
		if len(stack) > 0 {
			stack[len(stack)-1].size += sz
		}
		if depth == 0 || (o.all && (o.maxDepth < 0 || depth <= o.maxDepth)) {
			out.WriteString(o.format(sz) + "\t" + shown + "\n")
		}
		if depth == 0 {
			rootTotal = sz
		}
		return nil
	})
	if err != nil {
		ok = false
	}
	for len(stack) > 0 {
		if len(stack) == 1 {
			rootTotal = stack[0].size
		}
		pop()
	}
	return rootTotal, ok
}

func reason(err error) string {
	if os.IsNotExist(err) {
		return "No such file or directory"
	}
	if os.IsPermission(err) {
		return "Permission denied"
	}
	if pe, ok := err.(*fs.PathError); ok {
		return pe.Err.Error()
	}
	return err.Error()
}
