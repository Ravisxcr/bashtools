package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// entry is one file visited by the walker.
type entry struct {
	path  string // slash-separated path as printed
	info  fs.FileInfo
	depth int
	prune bool // set by -prune
}

// node is a node of the parsed expression tree.
type node interface {
	eval(e *entry) bool
}

type config struct {
	maxDepth   int
	minDepth   int
	depthFirst bool
	follow     bool
	now        time.Time
	hasAction  bool
	status     int // set to 1 when an action fails
	execs      []*execNode
}

type parseError string

func (p parseError) Error() string { return string(p) }

type parser struct {
	toks []string
	pos  int
	cfg  *config
}

// parseExpr parses an expression token list. An empty list yields an
// always-true node. When no action is present, -print is appended.
func parseExpr(toks []string, cfg *config) (n node, err error) {
	defer func() {
		if r := recover(); r != nil {
			if pe, ok := r.(parseError); ok {
				n, err = nil, pe
				return
			}
			panic(r)
		}
	}()
	p := &parser{toks: toks, cfg: cfg}
	if len(toks) == 0 {
		return &printNode{}, nil
	}
	n = p.parseOr()
	if p.pos < len(p.toks) {
		if p.toks[p.pos] == ")" {
			panic(parseError("unmatched ')'"))
		}
		panic(parseError(fmt.Sprintf("unexpected extra argument '%s'", p.toks[p.pos])))
	}
	if !cfg.hasAction {
		n = &andNode{n, &printNode{}}
	}
	return n, nil
}

func (p *parser) peek() (string, bool) {
	if p.pos < len(p.toks) {
		return p.toks[p.pos], true
	}
	return "", false
}

func (p *parser) next() string {
	t := p.toks[p.pos]
	p.pos++
	return t
}

func (p *parser) arg(name string) string {
	if p.pos >= len(p.toks) {
		panic(parseError(fmt.Sprintf("missing argument to '%s'", name)))
	}
	return p.next()
}

func (p *parser) parseOr() node {
	left := p.parseAnd()
	for {
		t, ok := p.peek()
		if !ok || (t != "-o" && t != "-or") {
			return left
		}
		p.pos++
		left = &orNode{left, p.parseAnd()}
	}
}

func (p *parser) parseAnd() node {
	left := p.parseNot()
	for {
		t, ok := p.peek()
		if !ok || t == ")" || t == "-o" || t == "-or" {
			return left
		}
		if t == "-a" || t == "-and" {
			p.pos++
		}
		left = &andNode{left, p.parseNot()}
	}
}

func (p *parser) parseNot() node {
	t, ok := p.peek()
	if ok && (t == "!" || t == "-not") {
		p.pos++
		return &notNode{p.parseNot()}
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() node {
	if p.pos >= len(p.toks) {
		panic(parseError("expected an expression"))
	}
	t := p.next()
	switch t {
	case "(":
		n := p.parseOr()
		if c, ok := p.peek(); !ok || c != ")" {
			panic(parseError("unmatched '('"))
		}
		p.pos++
		return n
	case ")":
		panic(parseError("unexpected ')'"))
	case "-name":
		return &nameNode{pat: p.arg(t)}
	case "-iname":
		return &nameNode{pat: p.arg(t), fold: true}
	case "-path", "-wholename":
		return &nameNode{pat: p.arg(t), whole: true}
	case "-ipath", "-iwholename":
		return &nameNode{pat: p.arg(t), whole: true, fold: true}
	case "-regex", "-iregex":
		expr := p.arg(t)
		if t == "-iregex" {
			expr = "(?i)" + expr
		}
		re, err := regexp.Compile("^(?:" + expr + ")$")
		if err != nil {
			panic(parseError(fmt.Sprintf("invalid regular expression '%s': %v", expr, err)))
		}
		return &regexNode{re}
	case "-type":
		a := p.arg(t)
		set := map[byte]bool{}
		for _, c := range strings.Split(a, ",") {
			if c != "f" && c != "d" && c != "l" {
				panic(parseError(fmt.Sprintf("unknown argument to -type: %s", a)))
			}
			set[c[0]] = true
		}
		return &typeNode{set}
	case "-size":
		return parseSize(p.arg(t))
	case "-mtime":
		return &timeNode{cmp: parseCmp(p.arg(t), t), unit: 24 * time.Hour, cfg: p.cfg, floor: true}
	case "-mmin":
		return &timeNode{cmp: parseCmp(p.arg(t), t), unit: time.Minute, cfg: p.cfg}
	case "-newer":
		f := p.arg(t)
		st, err := os.Stat(f)
		if err != nil {
			panic(parseError(fmt.Sprintf("'%s': %s", f, errText(err))))
		}
		return &newerNode{st.ModTime()}
	case "-maxdepth":
		p.cfg.maxDepth = parseInt(p.arg(t), t)
		return trueNode{}
	case "-mindepth":
		p.cfg.minDepth = parseInt(p.arg(t), t)
		return trueNode{}
	case "-depth":
		p.cfg.depthFirst = true
		return trueNode{}
	case "-follow":
		p.cfg.follow = true
		return trueNode{}
	case "-empty":
		return emptyNode{p.cfg}
	case "-true":
		return trueNode{}
	case "-false":
		return falseNode{}
	case "-prune":
		return pruneNode{}
	case "-print":
		p.cfg.hasAction = true
		return &printNode{}
	case "-print0":
		p.cfg.hasAction = true
		return &printNode{nul: true}
	case "-delete":
		p.cfg.hasAction = true
		p.cfg.depthFirst = true
		return &deleteNode{p.cfg}
	case "-exec":
		p.cfg.hasAction = true
		var args []string
		for {
			if p.pos >= len(p.toks) {
				panic(parseError("missing argument to '-exec'"))
			}
			a := p.next()
			if a == ";" {
				break
			}
			if a == "+" && len(args) > 0 && args[len(args)-1] == "{}" {
				args = args[:len(args)-1]
				if len(args) == 0 {
					panic(parseError("missing command for '-exec'"))
				}
				x := &execNode{args: args, batch: true, cfg: p.cfg}
				p.cfg.execs = append(p.cfg.execs, x)
				return x
			}
			args = append(args, a)
		}
		if len(args) == 0 {
			panic(parseError("missing command for '-exec'"))
		}
		return &execNode{args: args, cfg: p.cfg}
	}
	panic(parseError(fmt.Sprintf("unknown predicate '%s'", t)))
}

func parseInt(s, name string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		panic(parseError(fmt.Sprintf("invalid argument '%s' to '%s'", s, name)))
	}
	return n
}

// cmp is a numeric comparison: -1 (less than), 0 (exactly), +1 (greater than).
type cmp struct {
	dir int
	n   int64
}

func (c cmp) match(v int64) bool {
	switch c.dir {
	case 1:
		return v > c.n
	case -1:
		return v < c.n
	}
	return v == c.n
}

func parseCmp(s, name string) cmp {
	c := cmp{}
	switch {
	case strings.HasPrefix(s, "+"):
		c.dir, s = 1, s[1:]
	case strings.HasPrefix(s, "-"):
		c.dir, s = -1, s[1:]
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		panic(parseError(fmt.Sprintf("invalid argument to '%s': '%s'", name, s)))
	}
	c.n = n
	return c
}

func parseSize(s string) node {
	unit := int64(512)
	body := s
	if body != "" {
		switch body[len(body)-1] {
		case 'c':
			unit, body = 1, body[:len(body)-1]
		case 'w':
			unit, body = 2, body[:len(body)-1]
		case 'b':
			unit, body = 512, body[:len(body)-1]
		case 'k':
			unit, body = 1<<10, body[:len(body)-1]
		case 'M':
			unit, body = 1<<20, body[:len(body)-1]
		case 'G':
			unit, body = 1<<30, body[:len(body)-1]
		}
	}
	return &sizeNode{cmp: parseCmp(body, "-size"), unit: unit}
}

func errText(err error) string {
	if os.IsNotExist(err) {
		return "No such file or directory"
	}
	if pe, ok := err.(*fs.PathError); ok {
		return pe.Err.Error()
	}
	return err.Error()
}

// ---- nodes ----

type andNode struct{ l, r node }
type orNode struct{ l, r node }
type notNode struct{ n node }
type trueNode struct{}
type falseNode struct{}
type pruneNode struct{}

func (n *andNode) eval(e *entry) bool { return n.l.eval(e) && n.r.eval(e) }
func (n *orNode) eval(e *entry) bool  { return n.l.eval(e) || n.r.eval(e) }
func (n *notNode) eval(e *entry) bool { return !n.n.eval(e) }
func (trueNode) eval(*entry) bool     { return true }
func (falseNode) eval(*entry) bool    { return false }
func (pruneNode) eval(e *entry) bool  { e.prune = true; return true }

func baseName(p string) string {
	t := strings.TrimRight(p, "/")
	if t == "" {
		return p
	}
	if i := strings.LastIndexByte(t, '/'); i >= 0 {
		return t[i+1:]
	}
	return t
}

type nameNode struct {
	pat   string
	whole bool
	fold  bool
}

func (n *nameNode) eval(e *entry) bool {
	s := e.path
	if !n.whole {
		s = baseName(s)
	}
	return globMatch(n.pat, s, n.fold)
}

// globMatch implements shell-style matching: * ? [set] [!set] \x.
// Unlike path.Match, '*' also matches '/', as in find -path.
func globMatch(pat, s string, fold bool) bool {
	if fold {
		pat, s = strings.ToLower(pat), strings.ToLower(s)
	}
	return glob(pat, s)
}

func glob(p, s string) bool {
	for len(p) > 0 {
		switch p[0] {
		case '*':
			for len(p) > 0 && p[0] == '*' {
				p = p[1:]
			}
			if len(p) == 0 {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if glob(p, s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if len(s) == 0 {
				return false
			}
			p, s = p[1:], s[1:]
		case '[':
			if len(s) == 0 {
				return false
			}
			ok, rest, valid := matchSet(p, s[0])
			if !valid { // treat '[' literally
				if s[0] != '[' {
					return false
				}
				p, s = p[1:], s[1:]
				continue
			}
			if !ok {
				return false
			}
			p, s = rest, s[1:]
		case '\\':
			if len(p) > 1 {
				p = p[1:]
			}
			fallthrough
		default:
			if len(s) == 0 || s[0] != p[0] {
				return false
			}
			p, s = p[1:], s[1:]
		}
	}
	return len(s) == 0
}

func matchSet(p string, c byte) (matched bool, rest string, valid bool) {
	i := 1
	neg := false
	if i < len(p) && (p[i] == '!' || p[i] == '^') {
		neg = true
		i++
	}
	first := true
	for i < len(p) {
		if p[i] == ']' && !first {
			return matched != neg, p[i+1:], true
		}
		first = false
		lo := p[i]
		if lo == '\\' && i+1 < len(p) {
			i++
			lo = p[i]
		}
		hi := lo
		if i+2 < len(p) && p[i+1] == '-' && p[i+2] != ']' {
			hi = p[i+2]
			i += 2
		}
		if c >= lo && c <= hi {
			matched = true
		}
		i++
	}
	return false, "", false
}

type regexNode struct{ re *regexp.Regexp }

func (n *regexNode) eval(e *entry) bool { return n.re.MatchString(e.path) }

type typeNode struct{ set map[byte]bool }

func (n *typeNode) eval(e *entry) bool {
	m := e.info.Mode()
	switch {
	case m&fs.ModeSymlink != 0:
		return n.set['l']
	case m.IsDir():
		return n.set['d']
	case m.IsRegular():
		return n.set['f']
	}
	return false
}

type sizeNode struct {
	cmp  cmp
	unit int64
}

func (n *sizeNode) eval(e *entry) bool {
	units := (e.info.Size() + n.unit - 1) / n.unit
	return n.cmp.match(units)
}

type timeNode struct {
	cmp   cmp
	unit  time.Duration
	cfg   *config
	floor bool
}

func (n *timeNode) eval(e *entry) bool {
	age := n.cfg.now.Sub(e.info.ModTime())
	var v int64
	if n.floor {
		v = int64(age / n.unit)
	} else {
		v = int64((age + n.unit - 1) / n.unit)
	}
	if age < 0 {
		v = 0
	}
	return n.cmp.match(v)
}

type newerNode struct{ t time.Time }

func (n *newerNode) eval(e *entry) bool { return e.info.ModTime().After(n.t) }

type emptyNode struct{ cfg *config }

func (n emptyNode) eval(e *entry) bool {
	if e.info.IsDir() {
		f, err := os.Open(e.path)
		if err != nil {
			return false
		}
		defer f.Close()
		names, _ := f.Readdirnames(1)
		return len(names) == 0
	}
	return e.info.Mode().IsRegular() && e.info.Size() == 0
}

type printNode struct{ nul bool }

func (n *printNode) eval(e *entry) bool {
	out.WriteString(e.path)
	if n.nul {
		out.WriteByte(0)
	} else {
		out.WriteByte('\n')
	}
	return true
}

type deleteNode struct{ cfg *config }

func (n *deleteNode) eval(e *entry) bool {
	if e.depth == 0 && (e.path == "." || e.path == "..") {
		return true // never delete the current directory itself
	}
	err := os.Remove(e.path)
	if err != nil && os.IsPermission(err) {
		if os.Chmod(e.path, 0o666) == nil {
			err = os.Remove(e.path)
		}
	}
	if err != nil {
		out.Flush()
		fmt.Fprintf(os.Stderr, "find: cannot delete '%s': %s\n", e.path, errText(err))
		n.cfg.status = 1
		return false
	}
	return true
}

type execNode struct {
	args    []string
	batch   bool
	cfg     *config
	pending []string
	size    int
}

const maxCmdLen = 24000

func (n *execNode) eval(e *entry) bool {
	if n.batch {
		if n.size+len(e.path)+1 > maxCmdLen && len(n.pending) > 0 {
			n.flush()
		}
		n.pending = append(n.pending, e.path)
		n.size += len(e.path) + 1
		return true
	}
	args := make([]string, len(n.args))
	for i, a := range n.args {
		args[i] = strings.ReplaceAll(a, "{}", e.path)
	}
	return n.run(args)
}

func (n *execNode) flush() {
	if len(n.pending) == 0 {
		return
	}
	args := append(append([]string{}, n.args...), n.pending...)
	n.pending, n.size = nil, 0
	if !n.run(args) {
		n.cfg.status = 1
	}
}

func (n *execNode) run(args []string) bool {
	out.Flush()
	c := exec.Command(args[0], args[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			fmt.Fprintf(os.Stderr, "find: '%s': %s\n", args[0], err)
			n.cfg.status = 1
		}
		return false
	}
	return true
}
