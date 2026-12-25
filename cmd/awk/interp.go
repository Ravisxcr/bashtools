package main

import (
	"bufio"
	"fmt"
	"math"
	"math/rand"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unsafe"
)

// cell holds a variable: a scalar or an array.
type cell struct {
	v      value
	arr    *array
	ref    *cell  // uninitialised argument: becomes the caller's array if used as one
	scalar bool   // assigned a scalar value
	buf    []byte // backing store for x = x y appends (see appendAssign)
}

type array struct{ m map[string]value }

func newArray() *array { return &array{m: map[string]value{}} }

type ctrl int

const (
	cNone ctrl = iota
	cBreak
	cContinue
	cNext
	cNextFile
	cExit
	cReturn
)

// ctrlPanic carries next/nextfile/exit out of a user function call.
type ctrlPanic struct{ c ctrl }

// runtimeError is a fatal error: "awk: msg", exit status 2.
type runtimeError struct{ msg string }

func fatalf(format string, a ...interface{}) {
	panic(&runtimeError{msg: fmt.Sprintf(format, a...)})
}

type interp struct {
	prog    *program
	globals []*cell
	frame   []*cell
	retVal  value

	// current record
	record      string
	recordValid bool    // false when $0 must be rebuilt from the fields
	fields      []value // fields[0] unused
	nf          int
	fieldsValid bool
	recSplit    *splitter

	// cached special variables
	fsSplit   *splitter
	fsPara    *splitter // FS plus newline, for paragraph mode
	ofs, ors  string
	subsep    string
	convfmt   string
	ofmt      string
	rs        string
	rsRegex   *regexp.Regexp
	paragraph bool

	// I/O
	out         *bufio.Writer
	interactive bool
	stderr      *bufio.Writer
	outputs     map[string]*outStream
	inputs      map[string]*inStream
	stdinRR     *recordReader

	// main input
	argIndex int
	mainRR   *recordReader
	mainFile *os.File
	usedFile bool

	exitCode   int
	status     int // 2 after a non-fatal error (unreadable file)
	regexCache map[string]*regexp.Regexp
	rng        *rand.Rand
	seed       float64
	inBegEnd   bool
}

func newInterp(prog *program, argv []string) *interp {
	in := &interp{
		prog:       prog,
		globals:    make([]*cell, prog.nglob),
		outputs:    map[string]*outStream{},
		inputs:     map[string]*inStream{},
		regexCache: map[string]*regexp.Regexp{},
		rng:        rand.New(rand.NewSource(0)),
		argIndex:   1,
	}
	for i := range in.globals {
		in.globals[i] = &cell{}
	}
	in.out = bufio.NewWriterSize(os.Stdout, 64*1024)
	in.stderr = bufio.NewWriter(os.Stderr)
	if fi, err := os.Stdout.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		in.interactive = true
	}
	set := func(i int, v value) { in.globals[i].v = v; in.specialSet(i, v) }
	set(gFS, str(" "))
	set(gOFS, str(" "))
	set(gORS, str("\n"))
	set(gRS, str("\n"))
	set(gSUBSEP, str("\034"))
	set(gCONVFMT, str("%.6g"))
	set(gOFMT, str("%.6g"))
	in.globals[gNR].v = num(0)
	in.globals[gFNR].v = num(0)
	in.globals[gNF].v = num(0)
	in.globals[gRSTART].v = num(0)
	in.globals[gRLENGTH].v = num(-1)
	in.fieldsValid = true
	in.recordValid = true
	in.recSplit = in.fsSplit

	env := newArray()
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		env.m[strings.ToUpper(k)] = strnum(v)
	}
	in.globals[gENVIRON].arr = env
	av := newArray()
	for i, a := range argv {
		av.m[strconv.Itoa(i)] = strnum(a)
	}
	in.globals[gARGV].arr = av
	in.globals[gARGC].v = num(float64(len(argv)))
	return in
}

// setVarByName performs a -v or operand assignment.
func (in *interp) setVarByName(name, val string) {
	i, ok := in.prog.globals[name]
	if !ok {
		return
	}
	c := in.globals[i]
	if c.arr != nil {
		fatalf("cannot assign to array %s", name)
	}
	v := strnum(unescapeString(val))
	c.v = v
	c.scalar = true
	if i < nSpecial {
		in.specialSet(i, v)
	}
}

func (in *interp) specialSet(i int, v value) {
	switch i {
	case gNF:
		n := v.num()
		if n < 0 || n > 1e7 {
			fatalf("NF set to invalid value %s", v.str(in.convfmt))
		}
		in.setNF(int(n))
	case gFS:
		in.fsSplit = newSplitter(v.str(in.convfmt), false)
		in.fsPara = newSplitter(v.str(in.convfmt), true)
	case gOFS:
		in.ofs = v.str(in.convfmt)
	case gORS:
		in.ors = v.str(in.convfmt)
	case gSUBSEP:
		in.subsep = v.str(in.convfmt)
	case gCONVFMT:
		in.convfmt = v.str("%.6g")
	case gOFMT:
		in.ofmt = v.str(in.convfmt)
	case gRS:
		in.setRS(v.str(in.convfmt))
	}
}

func (in *interp) setRS(rs string) {
	in.rs = rs
	in.paragraph = rs == ""
	in.rsRegex = nil
	if len(rs) > 1 {
		re, err := compileRegex(rs)
		if err != nil {
			fatalf("%s", err.Error())
		}
		in.rsRegex = re
	}
}

// ---- running ----

// run executes the program and returns the exit status.
func (in *interp) run() (status int) {
	defer func() {
		if r := recover(); r != nil {
			re, ok := r.(*runtimeError)
			if !ok {
				panic(r)
			}
			in.out.Flush()
			fmt.Fprintf(os.Stderr, "awk: %s\n", re.msg)
			in.closeAll()
			status = 2
		}
	}()
	c := cNone
	in.inBegEnd = true
	for _, b := range in.prog.begins {
		if c = in.runAction(b); c == cExit {
			break
		}
		in.checkBegEndCtrl(c)
	}
	in.inBegEnd = false
	if c != cExit && (len(in.prog.items) > 0 || len(in.prog.ends) > 0) {
		for {
			rec, ok := in.nextMainRecord()
			if !ok {
				break
			}
			in.incNR()
			in.setRecord(rec)
			c = in.runItems()
			if c == cExit {
				break
			}
			if c == cNextFile {
				in.closeMain()
			}
		}
	}
	in.inBegEnd = true
	for _, b := range in.prog.ends {
		c = in.runAction(b)
		if c == cExit {
			break
		}
		in.checkBegEndCtrl(c)
	}
	in.closeAll()
	if err := in.out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "awk: write error: %v\n", err)
		return 2
	}
	if in.exitCode == 0 && in.status != 0 {
		return in.status
	}
	return in.exitCode & 0xff
}

func (in *interp) checkBegEndCtrl(c ctrl) {
	if c == cNext || c == cNextFile {
		fatalf("next or nextfile used in BEGIN or END action")
	}
}

// catchCtrl turns a ctrlPanic from a user function into a ctrl code.
func (in *interp) catchCtrl(c *ctrl) {
	if r := recover(); r != nil {
		cp, ok := r.(ctrlPanic)
		if !ok {
			panic(r)
		}
		in.frame = nil
		*c = cp.c
	}
}

func (in *interp) runAction(b *BlockStmt) (c ctrl) {
	defer in.catchCtrl(&c)
	return in.execList(b.list)
}

func (in *interp) runItems() (c ctrl) {
	defer in.catchCtrl(&c)
	for _, it := range in.prog.items {
		matched := false
		switch {
		case it.pattern == nil:
			matched = true
		case it.pattern2 == nil:
			matched = in.eval(it.pattern).bool()
		case !it.inRange:
			if in.eval(it.pattern).bool() {
				matched = true
				it.inRange = !in.eval(it.pattern2).bool()
			}
		default:
			matched = true
			if in.eval(it.pattern2).bool() {
				it.inRange = false
			}
		}
		if !matched {
			continue
		}
		if it.action == nil {
			in.writeOut(in.out, in.getRecord())
			in.writeOut(in.out, in.ors)
			in.lineFlush()
			continue
		}
		switch c := in.execList(it.action.list); c {
		case cNext:
			return cNone
		case cExit, cNextFile:
			return c
		}
	}
	return cNone
}

func (in *interp) incNR() {
	nr := in.globals[gNR]
	nr.v = num(nr.v.num() + 1)
	fnr := in.globals[gFNR]
	fnr.v = num(fnr.v.num() + 1)
}

// ---- records and fields ----

func (in *interp) setRecord(s string) {
	in.record = s
	in.recordValid = true
	in.fieldsValid = false
	if in.paragraph {
		in.recSplit = in.fsPara
	} else {
		in.recSplit = in.fsSplit
	}
}

func (in *interp) getRecord() string {
	if !in.recordValid {
		var b strings.Builder
		for i := 1; i <= in.nf; i++ {
			if i > 1 {
				b.WriteString(in.ofs)
			}
			b.WriteString(in.fields[i].str(in.convfmt))
		}
		in.record = b.String()
		in.recordValid = true
	}
	return in.record
}

func (in *interp) ensureFields() {
	if in.fieldsValid {
		return
	}
	in.fieldsValid = true
	in.fields = append(in.fields[:0], value{})
	in.recSplit.split(in.record, func(s string) {
		in.fields = append(in.fields, strnum(s))
	})
	in.nf = len(in.fields) - 1
	in.globals[gNF].v = num(float64(in.nf))
}

func (in *interp) getField(i int) value {
	if i == 0 {
		return strnum(in.getRecord())
	}
	in.ensureFields()
	if i > in.nf {
		return value{}
	}
	return in.fields[i]
}

func (in *interp) setField(i int, v value) {
	if i == 0 {
		in.setRecord(v.str(in.convfmt))
		return
	}
	in.ensureFields()
	if i > in.nf {
		for len(in.fields) <= i {
			in.fields = append(in.fields, value{})
		}
		in.nf = i
		in.globals[gNF].v = num(float64(i))
	}
	if v.kind == kUninit {
		v = str("")
	}
	in.fields[i] = v
	in.recordValid = false
}

func (in *interp) setNF(n int) {
	in.ensureFields()
	for len(in.fields) <= n {
		in.fields = append(in.fields, value{})
	}
	in.fields = in.fields[:n+1]
	in.nf = n
	in.globals[gNF].v = num(float64(n))
	in.recordValid = false
}

func (in *interp) fieldIndex(e Expr) int {
	v := in.eval(e)
	n := v.num()
	if n < 0 || math.IsNaN(n) {
		fatalf("attempt to access field %s", v.str(in.convfmt))
	}
	if n > 1e7 {
		fatalf("field index %s too large", v.str(in.convfmt))
	}
	return int(n)
}

// ---- variables ----

func (in *interp) cellOf(v *VarRef) *cell {
	if v.scope == scopeLocal {
		return in.frame[v.idx]
	}
	return in.globals[v.idx]
}

func (in *interp) arrayOf(v *VarRef) *array {
	return cellArray(in.cellOf(v), v.name)
}

func cellArray(c *cell, name string) *array {
	if c.arr != nil {
		return c.arr
	}
	if c.scalar {
		fatalf("can't use scalar %s as array", name)
	}
	if c.ref != nil {
		c.arr = cellArray(c.ref, name)
	} else {
		c.arr = newArray()
	}
	return c.arr
}

func (in *interp) key(index []Expr) string {
	if len(index) == 1 {
		return in.eval(index[0]).str(in.convfmt)
	}
	var b strings.Builder
	for i, e := range index {
		if i > 0 {
			b.WriteString(in.subsep)
		}
		b.WriteString(in.eval(e).str(in.convfmt))
	}
	return b.String()
}

type lrKind int

const (
	lrCell lrKind = iota
	lrElem
	lrField
)

type lref struct {
	kind  lrKind
	c     *cell
	gidx  int // global index for special-variable hooks, or -1
	name  string
	arr   *array
	key   string
	field int
}

func (in *interp) lvalue(e Expr) lref {
	switch e := e.(type) {
	case *VarRef:
		r := lref{kind: lrCell, c: in.cellOf(e), gidx: -1, name: e.name}
		if e.scope == scopeGlobal {
			r.gidx = e.idx
		}
		return r
	case *IndexExpr:
		arr := in.arrayOf(e.arr)
		return lref{kind: lrElem, arr: arr, key: in.key(e.index)}
	case *FieldExpr:
		return lref{kind: lrField, field: in.fieldIndex(e.index)}
	case *GroupExpr:
		return in.lvalue(e.e)
	}
	fatalf("assignment to non-variable")
	return lref{}
}

func (in *interp) lget(r lref) value {
	switch r.kind {
	case lrCell:
		if r.c.arr != nil {
			fatalf("attempt to use array %s in a scalar context", r.name)
		}
		if r.gidx == gNF {
			in.ensureFields()
		}
		return r.c.v
	case lrElem:
		return r.arr.m[r.key]
	}
	return in.getField(r.field)
}

func (in *interp) lset(r lref, v value) {
	switch r.kind {
	case lrCell:
		if r.c.arr != nil {
			fatalf("can't assign to %s; it's an array name", r.name)
		}
		r.c.v = v
		r.c.scalar = true
		if r.gidx >= 0 && r.gidx < nSpecial {
			in.specialSet(r.gidx, v)
		}
	case lrElem:
		r.arr.m[r.key] = v
	default:
		in.setField(r.field, v)
	}
}

// ---- statements ----

func (in *interp) execList(list []Stmt) ctrl {
	for _, s := range list {
		if c := in.exec(s); c != cNone {
			return c
		}
	}
	return cNone
}

func (in *interp) exec(s Stmt) ctrl {
	switch s := s.(type) {
	case *ExprStmt:
		in.eval(s.e)
	case *PrintStmt:
		in.print(s)
	case *BlockStmt:
		return in.execList(s.list)
	case *IfStmt:
		if in.eval(s.cond).bool() {
			return in.exec(s.then)
		} else if s.els != nil {
			return in.exec(s.els)
		}
	case *WhileStmt:
		for in.eval(s.cond).bool() {
			switch c := in.exec(s.body); c {
			case cBreak:
				return cNone
			case cNone, cContinue:
			default:
				return c
			}
		}
	case *DoStmt:
		for {
			switch c := in.exec(s.body); c {
			case cBreak:
				return cNone
			case cNone, cContinue:
			default:
				return c
			}
			if !in.eval(s.cond).bool() {
				break
			}
		}
	case *ForStmt:
		if s.init != nil {
			in.exec(s.init)
		}
		for s.cond == nil || in.eval(s.cond).bool() {
			switch c := in.exec(s.body); c {
			case cBreak:
				return cNone
			case cNone, cContinue:
			default:
				return c
			}
			if s.post != nil {
				in.exec(s.post)
			}
		}
	case *ForInStmt:
		arr := in.arrayOf(s.arr)
		r := in.lvalue(s.v)
		for _, k := range sortedKeys(arr) {
			if _, ok := arr.m[k]; !ok {
				continue
			}
			in.lset(r, strnum(k))
			switch c := in.exec(s.body); c {
			case cBreak:
				return cNone
			case cNone, cContinue:
			default:
				return c
			}
		}
	case *NextStmt:
		if in.inBegEnd && in.frame == nil {
			fatalf("next used in BEGIN or END action")
		}
		return cNext
	case *NextfileStmt:
		return cNextFile
	case *ExitStmt:
		if s.e != nil {
			in.exitCode = int(in.eval(s.e).num())
		}
		return cExit
	case *ReturnStmt:
		if s.e != nil {
			in.retVal = in.eval(s.e)
		} else {
			in.retVal = value{}
		}
		return cReturn
	case *BreakStmt:
		return cBreak
	case *ContinueStmt:
		return cContinue
	case *DeleteStmt:
		arr := in.arrayOf(s.arr)
		if s.index == nil {
			arr.m = map[string]value{}
		} else {
			delete(arr.m, in.key(s.index))
		}
	default:
		fatalf("unknown statement %T", s)
	}
	return cNone
}

// sortedKeys returns the keys of arr in a stable order: numeric keys in
// numeric order first, then the rest in string order.
func sortedKeys(arr *array) []string {
	keys := make([]string, 0, len(arr.m))
	for k := range arr.m {
		keys = append(keys, k)
	}
	type nk struct {
		n  float64
		ok bool
	}
	nums := make(map[string]nk, len(keys))
	for _, k := range keys {
		n, ok := looksNumeric(k)
		nums[k] = nk{n, ok}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := nums[keys[i]], nums[keys[j]]
		if a.ok != b.ok {
			return a.ok
		}
		if a.ok && a.n != b.n {
			return a.n < b.n
		}
		return keys[i] < keys[j]
	})
	return keys
}

// ---- expressions ----

func (in *interp) eval(e Expr) value {
	switch e := e.(type) {
	case *NumLit:
		return num(e.val)
	case *StrLit:
		return str(e.val)
	case *RegexLit:
		return boolVal(e.re.MatchString(in.getRecord()))
	case *VarRef:
		c := in.cellOf(e)
		if c.arr != nil {
			fatalf("attempt to use array %s in a scalar context", e.name)
		}
		if e.scope == scopeGlobal && e.idx == gNF {
			in.ensureFields()
		}
		return c.v
	case *IndexExpr:
		arr := in.arrayOf(e.arr)
		k := in.key(e.index)
		v, ok := arr.m[k]
		if !ok {
			arr.m[k] = value{} // referencing an element creates it
		}
		return v
	case *FieldExpr:
		return in.getField(in.fieldIndex(e.index))
	case *GroupExpr:
		return in.eval(e.e)
	case *AssignExpr:
		return in.assign(e)
	case *CondExpr:
		if in.eval(e.cond).bool() {
			return in.eval(e.yes)
		}
		return in.eval(e.no)
	case *BinaryExpr:
		return in.binary(e)
	case *UnaryExpr:
		v := in.eval(e.e)
		switch e.op {
		case tNot:
			return boolVal(!v.bool())
		case tSub:
			return num(-v.num())
		}
		return num(v.num())
	case *IncDecExpr:
		r := in.lvalue(e.lv)
		old := in.lget(r).num()
		n := old + 1
		if !e.inc {
			n = old - 1
		}
		in.lset(r, num(n))
		if e.pre {
			return num(n)
		}
		return num(old)
	case *MatchExpr:
		s := in.eval(e.l).str(in.convfmt)
		m := in.regexOf(e.re).MatchString(s)
		return boolVal(m != e.neg)
	case *InExpr:
		arr := in.arrayOf(e.arr)
		_, ok := arr.m[in.key(e.index)]
		return boolVal(ok)
	case *ConcatExpr:
		l := in.eval(e.l).str(in.convfmt)
		return str(l + in.eval(e.r).str(in.convfmt))
	case *BuiltinCall:
		return in.builtin(e)
	case *UserCall:
		return in.callUser(e)
	case *GetlineExpr:
		return in.getline(e)
	case *GroupList:
		fatalf("illegal grouping of expressions")
	}
	fatalf("unknown expression %T", e)
	return value{}
}

func (in *interp) assign(e *AssignExpr) value {
	if e.op == tAssign {
		if v, ok := in.appendAssign(e); ok {
			return v
		}
	}
	rhs := in.eval(e.rhs)
	r := in.lvalue(e.lhs)
	var v value
	if e.op == tAssign {
		v = rhs
		if v.kind == kUninit {
			v = value{kind: kUninit}
		}
	} else {
		l := in.lget(r).num()
		v = num(in.arith(e.op, l, rhs.num()))
	}
	in.lset(r, v)
	return v
}

func (in *interp) arith(op tokKind, a, b float64) float64 {
	switch op {
	case tAdd, tAddAssign:
		return a + b
	case tSub, tSubAssign:
		return a - b
	case tMul, tMulAssign:
		return a * b
	case tDiv, tDivAssign:
		if b == 0 {
			fatalf("division by zero")
		}
		return a / b
	case tMod, tModAssign:
		if b == 0 {
			fatalf("division by zero in %%")
		}
		return math.Mod(a, b)
	case tPow, tPowAssign:
		return pow(a, b)
	}
	return 0
}

func pow(a, b float64) float64 {
	if b == math.Trunc(b) && b >= 0 && b < 1024 {
		r := 1.0
		x := a
		n := int(b)
		for n > 0 {
			if n&1 != 0 {
				r *= x
			}
			x *= x
			n >>= 1
		}
		return r
	}
	return math.Pow(a, b)
}

func (in *interp) binary(e *BinaryExpr) value {
	switch e.op {
	case tAnd:
		return boolVal(in.eval(e.l).bool() && in.eval(e.r).bool())
	case tOr:
		return boolVal(in.eval(e.l).bool() || in.eval(e.r).bool())
	}
	l := in.eval(e.l)
	r := in.eval(e.r)
	switch e.op {
	case tLess, tLE, tGreater, tGE, tEQ, tNE:
		return boolVal(in.compare(e.op, l, r))
	}
	return num(in.arith(e.op, l.num(), r.num()))
}

func (in *interp) compare(op tokKind, a, b value) bool {
	if a.isNumeric() && b.isNumeric() {
		x, y := a.num(), b.num()
		switch op {
		case tLess:
			return x < y
		case tLE:
			return x <= y
		case tGreater:
			return x > y
		case tGE:
			return x >= y
		case tEQ:
			return x == y
		}
		return x != y
	}
	s, t := a.str(in.convfmt), b.str(in.convfmt)
	switch op {
	case tLess:
		return s < t
	case tLE:
		return s <= t
	case tGreater:
		return s > t
	case tGE:
		return s >= t
	case tEQ:
		return s == t
	}
	return s != t
}

func (in *interp) regexOf(e Expr) *regexp.Regexp {
	if r, ok := e.(*RegexLit); ok {
		return r.re
	}
	return in.dynRegex(in.eval(e).str(in.convfmt))
}

func (in *interp) dynRegex(s string) *regexp.Regexp {
	if re, ok := in.regexCache[s]; ok {
		return re
	}
	re, err := compileRegex(s)
	if err != nil {
		fatalf("%s", err.Error())
	}
	if len(in.regexCache) > 500 {
		in.regexCache = map[string]*regexp.Regexp{}
	}
	in.regexCache[s] = re
	return re
}

func (in *interp) callUser(e *UserCall) value {
	f := e.fn
	frame := make([]*cell, len(f.params))
	for i := range frame {
		c := &cell{}
		if i < len(e.args) {
			a := e.args[i]
			if g, ok := a.(*GroupExpr); ok {
				a = g.e
			}
			if vr, ok := a.(*VarRef); ok {
				src := in.cellOf(vr)
				switch {
				case src.arr != nil:
					c.arr = src.arr
				case !src.scalar && src.v.kind == kUninit && !(vr.scope == scopeGlobal && vr.idx < nSpecial):
					c.ref = src
				default:
					if vr.scope == scopeGlobal && vr.idx == gNF {
						in.ensureFields()
					}
					c.v = src.v
				}
			} else {
				c.v = in.eval(a)
			}
		}
		frame[i] = c
	}
	saved := in.frame
	in.frame = frame
	c := in.execList(f.body.list)
	in.frame = saved
	switch c {
	case cReturn:
		v := in.retVal
		in.retVal = value{}
		return v
	case cNext, cNextFile, cExit:
		panic(ctrlPanic{c})
	}
	return value{}
}

// appendAssign handles "x = x expr" for a plain scalar variable in
// amortised linear time: the string is grown in a byte buffer owned by the
// variable. Earlier string values only ever see a prefix of the buffer and
// bytes are never rewritten, so sharing the storage is safe.
func (in *interp) appendAssign(e *AssignExpr) (value, bool) {
	lv, ok := e.lhs.(*VarRef)
	if !ok || (lv.scope == scopeGlobal && lv.idx < nSpecial) {
		return value{}, false
	}
	cat, ok := e.rhs.(*ConcatExpr)
	if !ok {
		return value{}, false
	}
	rv, ok := cat.l.(*VarRef)
	if !ok || rv.scope != lv.scope || rv.idx != lv.idx {
		return value{}, false
	}
	c := in.cellOf(lv)
	if c.arr != nil {
		return value{}, false
	}
	s := c.v.str(in.convfmt)
	add := in.eval(cat.r).str(in.convfmt)
	if c.arr != nil {
		fatalf("can't assign to %s; it's an array name", lv.name)
	}
	if len(c.buf) == 0 || len(s) != len(c.buf) || unsafe.StringData(s) != &c.buf[0] {
		nb := make([]byte, len(s), 2*(len(s)+len(add))+16)
		copy(nb, s)
		c.buf = nb
	}
	c.buf = append(c.buf, add...)
	v := str("")
	if len(c.buf) > 0 {
		v = str(unsafe.String(&c.buf[0], len(c.buf)))
	}
	c.v = v
	c.scalar = true
	return v, true
}
