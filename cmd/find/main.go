// find - search for files in a directory hierarchy (GNU findutils style).
package main

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const usage = `Usage: find [-H] [-L] [-P] [PATH...] [EXPRESSION]
Search for files in a directory hierarchy. PATH defaults to '.'.

Options (before PATH):
  -L                follow symbolic links
  -P, -H            never follow symbolic links (default)

Tests:
  -name PAT  -iname PAT   base name matches glob (case-sensitive / not)
  -path PAT  -ipath PAT   whole path matches glob ('*' matches '/')
  -regex RE  -iregex RE   whole path matches regular expression
  -type f|d|l             file type (comma separated list allowed)
  -size [+-]N[ckMGwb]     size; default unit is 512-byte blocks, rounded up
  -mtime [+-]N            modified N*24 hours ago
  -mmin [+-]N             modified N minutes ago
  -newer FILE             modified more recently than FILE
  -empty                  empty file or directory
  -true  -false

Global options:
  -maxdepth N  -mindepth N  -depth

Operators (highest precedence first):
  ( EXPR )   ! EXPR  -not EXPR   EXPR -a EXPR  -and   EXPR -o EXPR  -or

Actions:
  -print  -print0  -delete  -prune
  -exec CMD ARGS... {} ;    run CMD once per file
  -exec CMD ARGS... {} +    run CMD with many files at a time
If no action is given, -print is assumed.

      --help       display this help and exit
      --version    output version information and exit
`

var out = bufio.NewWriterSize(os.Stdout, 64*1024)

func main() {
	os.Exit(run(os.Args[1:]))
}

func fatal(msg string) int {
	out.Flush()
	fmt.Fprintf(os.Stderr, "find: %s\n", msg)
	return 1
}

func run(args []string) int {
	defer out.Flush()
	cfg := &config{maxDepth: 1 << 30, now: time.Now()}

	for len(args) > 0 {
		switch args[0] {
		case "--help":
			fmt.Print(usage)
			return 0
		case "--version":
			fmt.Println("find (wintools) 0.1")
			return 0
		case "-L":
			cfg.follow = true
		case "-P", "-H":
			cfg.follow = false
		default:
			goto paths
		}
		args = args[1:]
	}
paths:
	var roots []string
	for len(args) > 0 {
		a := args[0]
		if a == "(" || a == "!" || a == ")" || (strings.HasPrefix(a, "-") && a != "-") {
			break
		}
		roots = append(roots, a)
		args = args[1:]
	}
	if len(roots) == 0 {
		roots = []string{"."}
	}

	expr, err := parseExpr(args, cfg)
	if err != nil {
		return fatal(err.Error())
	}

	status := 0
	for _, r := range roots {
		if !walkRoot(r, expr, cfg) {
			status = 1
		}
	}
	for _, x := range cfg.execs {
		x.flush()
	}
	if cfg.status != 0 {
		status = 1
	}
	return status
}

func walkRoot(root string, expr node, cfg *config) bool {
	p := filepath.ToSlash(root)
	info, err := os.Lstat(root)
	if err == nil && cfg.follow && info.Mode()&fs.ModeSymlink != 0 {
		if st, serr := os.Stat(root); serr == nil {
			info = st
		}
	}
	if err != nil {
		out.Flush()
		fmt.Fprintf(os.Stderr, "find: '%s': %s\n", root, errText(err))
		return false
	}
	w := &walker{expr: expr, cfg: cfg, ok: true}
	w.visit(p, info, 0)
	return w.ok
}

type walker struct {
	expr  node
	cfg   *config
	ok    bool
	stack []fs.FileInfo // ancestor directories, for loop detection with -L
}

func (w *walker) visit(path string, info fs.FileInfo, depth int) {
	cfg := w.cfg
	e := &entry{path: path, info: info, depth: depth}
	evalIt := func() {
		if depth >= cfg.minDepth {
			w.expr.eval(e)
		}
	}
	descend := info.IsDir() && depth < cfg.maxDepth
	if !cfg.depthFirst {
		evalIt()
		if e.prune {
			descend = false
		}
	}
	if descend {
		w.children(path, info, depth)
	}
	if cfg.depthFirst {
		evalIt()
	}
}

func (w *walker) children(path string, info fs.FileInfo, depth int) {
	if w.cfg.follow {
		for _, a := range w.stack {
			if os.SameFile(a, info) {
				out.Flush()
				fmt.Fprintf(os.Stderr, "find: File system loop detected; '%s' is part of the same file system loop as an ancestor\n", path)
				w.ok = false
				return
			}
		}
		w.stack = append(w.stack, info)
		defer func() { w.stack = w.stack[:len(w.stack)-1] }()
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		out.Flush()
		fmt.Fprintf(os.Stderr, "find: '%s': %s\n", path, errText(err))
		w.ok = false
		return
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	prefix := path
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	for _, de := range entries {
		cp := prefix + de.Name()
		ci, err := de.Info()
		if err == nil && w.cfg.follow && ci.Mode()&fs.ModeSymlink != 0 {
			if st, serr := os.Stat(cp); serr == nil {
				ci = st
			}
		}
		if err != nil {
			out.Flush()
			fmt.Fprintf(os.Stderr, "find: '%s': %s\n", cp, errText(err))
			w.ok = false
			continue
		}
		w.visit(cp, ci, depth+1)
	}
}
