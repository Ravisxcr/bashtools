package main

import (
	"fmt"
)

// Indices of the built-in variables in the globals table.
const (
	gNF = iota
	gNR
	gFNR
	gFS
	gOFS
	gORS
	gRS
	gFILENAME
	gSUBSEP
	gRSTART
	gRLENGTH
	gCONVFMT
	gOFMT
	gENVIRON
	gARGC
	gARGV
	nSpecial
)

var specialNames = [nSpecial]string{
	"NF", "NR", "FNR", "FS", "OFS", "ORS", "RS", "FILENAME", "SUBSEP",
	"RSTART", "RLENGTH", "CONVFMT", "OFMT", "ENVIRON", "ARGC", "ARGV",
}

type parser struct {
	src  string
	toks []token
	p    int
	prog *program

	locals   map[string]int // parameters of the function being parsed
	funcName string
	loops    int
	inBegEnd bool
	noGt     bool // in print arguments: '>' is a redirection
	groupOK  bool // a "(a, b)" list is allowed (print arguments)
	calls    []*UserCall
}

// parseProgram parses awk source into a program.
func parseProgram(src string) (prog *program, err error) {
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{src: src, toks: toks, prog: &program{
		funcs:   map[string]*funcDef{},
		globals: map[string]int{},
	}}
	for i, n := range specialNames {
		p.prog.globals[n] = i
	}
	p.prog.nglob = nSpecial
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*syntaxError)
			if !ok {
				panic(r)
			}
			prog, err = nil, se
		}
	}()
	p.parse()
	return p.prog, nil
}

func (p *parser) tok() token { return p.toks[p.p] }

func (p *parser) peekKind(n int) tokKind {
	if p.p+n < len(p.toks) {
		return p.toks[p.p+n].kind
	}
	return tEOF
}

func (p *parser) advance() token {
	t := p.toks[p.p]
	if t.kind != tEOF {
		p.p++
	}
	return t
}

func (p *parser) is(k tokKind) bool { return p.toks[p.p].kind == k }

func (p *parser) fail(t token, msg string) {
	end := t.end
	if t.kind == tNewline || t.kind == tEOF {
		end = t.pos
	}
	panic(&syntaxError{line: t.line, msg: msg, context: contextAt(p.src, t.pos, end)})
}

func (p *parser) unexpected() {
	t := p.tok()
	p.fail(t, "unexpected "+t.String())
}

func (p *parser) expect(k tokKind) token {
	if !p.is(k) {
		t := p.tok()
		p.fail(t, fmt.Sprintf("expected %s, found %s", tokNames[k], t.String()))
	}
	return p.advance()
}

func (p *parser) optNewlines() {
	for p.is(tNewline) {
		p.advance()
	}
}

func (p *parser) skipTerms() {
	for p.is(tNewline) || p.is(tSemicolon) {
		p.advance()
	}
}

func (p *parser) isTerm() bool {
	switch p.tok().kind {
	case tSemicolon, tNewline, tRbrace, tEOF:
		return true
	}
	return false
}

func (p *parser) parse() {
	p.skipTerms()
	for !p.is(tEOF) {
		p.item()
		p.skipTerms()
	}
	for _, c := range p.calls {
		f, ok := p.prog.funcs[c.name]
		if !ok {
			panic(&syntaxError{line: c.line, msg: "calling undefined function " + c.name})
		}
		if len(c.args) > len(f.params) {
			panic(&syntaxError{line: c.line, msg: fmt.Sprintf("function %s called with %d args, accepts only %d", c.name, len(c.args), len(f.params))})
		}
		c.fn = f
	}
	for name := range p.prog.funcs {
		if _, ok := p.prog.globals[name]; ok {
			panic(&syntaxError{line: 1, msg: "function name " + name + " used as a variable"})
		}
	}
}

func (p *parser) item() {
	switch p.tok().kind {
	case tBegin, tEnd:
		isBegin := p.advance().kind == tBegin
		p.optNewlines()
		if !p.is(tLbrace) {
			p.fail(p.tok(), "BEGIN and END need an action")
		}
		p.inBegEnd = true
		b := p.block()
		p.inBegEnd = false
		if isBegin {
			p.prog.begins = append(p.prog.begins, b)
		} else {
			p.prog.ends = append(p.prog.ends, b)
		}
	case tFunction:
		p.function()
	case tLbrace:
		p.prog.items = append(p.prog.items, &item{action: p.block()})
	default:
		it := &item{pattern: p.expr()}
		if p.is(tComma) {
			p.advance()
			p.optNewlines()
			it.pattern2 = p.expr()
		}
		if p.is(tLbrace) {
			it.action = p.block()
		} else if !p.isTerm() {
			p.unexpected()
		}
		p.prog.items = append(p.prog.items, it)
	}
}

func (p *parser) function() {
	p.advance()
	t := p.tok()
	if t.kind != tName && t.kind != tFuncName {
		p.fail(t, "expected function name, found "+t.String())
	}
	p.advance()
	name := t.text
	if _, dup := p.prog.funcs[name]; dup {
		p.fail(t, "function "+name+" redefined")
	}
	if _, ok := specialIndex(name); ok {
		p.fail(t, "cannot use special variable "+name+" as a function name")
	}
	p.expect(tLparen)
	f := &funcDef{name: name}
	p.locals = map[string]int{}
	for !p.is(tRparen) {
		pt := p.expect(tName)
		if pt.text == name {
			p.fail(pt, "function "+name+": cannot use function name as parameter")
		}
		if _, dup := p.locals[pt.text]; dup {
			p.fail(pt, "duplicate parameter "+pt.text)
		}
		if _, ok := specialIndex(pt.text); ok {
			p.fail(pt, "cannot use special variable "+pt.text+" as a parameter")
		}
		p.locals[pt.text] = len(f.params)
		f.params = append(f.params, pt.text)
		if p.is(tComma) {
			p.advance()
			p.optNewlines()
		} else if !p.is(tRparen) {
			p.unexpected()
		}
	}
	p.advance()
	p.optNewlines()
	p.funcName = name
	p.prog.funcs[name] = f // allow recursion to resolve
	f.body = p.block()
	p.locals = nil
	p.funcName = ""
}

func specialIndex(name string) (int, bool) {
	for i, n := range specialNames {
		if n == name {
			return i, true
		}
	}
	return 0, false
}

func (p *parser) block() *BlockStmt {
	p.expect(tLbrace)
	b := &BlockStmt{}
	for {
		p.skipTerms()
		if p.is(tRbrace) {
			p.advance()
			return b
		}
		if p.is(tEOF) {
			p.fail(p.tok(), "missing }")
		}
		b.list = append(b.list, p.stmt())
	}
}

func (p *parser) endSimple() {
	switch p.tok().kind {
	case tSemicolon, tNewline:
		p.advance()
	case tRbrace, tEOF:
	default:
		p.unexpected()
	}
}

// body parses a loop or if body: either ';' (empty) or a statement.
func (p *parser) body() Stmt {
	if p.is(tSemicolon) {
		p.advance()
		return &BlockStmt{}
	}
	p.optNewlines()
	return p.stmt()
}

func (p *parser) stmt() Stmt {
	switch p.tok().kind {
	case tLbrace:
		return p.block()
	case tSemicolon:
		p.advance()
		return &BlockStmt{}
	case tIf:
		p.advance()
		p.expect(tLparen)
		cond := p.expr()
		p.expect(tRparen)
		s := &IfStmt{cond: cond, then: p.body()}
		save := p.p
		p.skipTerms()
		if p.is(tElse) {
			p.advance()
			p.optNewlines()
			s.els = p.body()
		} else {
			p.p = save
		}
		return s
	case tWhile:
		p.advance()
		p.expect(tLparen)
		cond := p.expr()
		p.expect(tRparen)
		p.loops++
		b := p.body()
		p.loops--
		return &WhileStmt{cond: cond, body: b}
	case tDo:
		p.advance()
		p.optNewlines()
		p.loops++
		b := p.stmt()
		p.loops--
		p.skipTerms()
		p.expect(tWhile)
		p.expect(tLparen)
		cond := p.expr()
		p.expect(tRparen)
		p.endSimple()
		return &DoStmt{body: b, cond: cond}
	case tFor:
		p.advance()
		p.expect(tLparen)
		if p.is(tName) && p.peekKind(1) == tIn && p.peekKind(2) == tName && p.peekKind(3) == tRparen {
			v := p.varRef(p.advance())
			p.advance()
			arr := p.varRef(p.advance())
			p.advance()
			p.loops++
			b := p.body()
			p.loops--
			return &ForInStmt{v: v, arr: arr, body: b}
		}
		s := &ForStmt{}
		if !p.is(tSemicolon) {
			s.init = p.simpleStmt()
		}
		p.expect(tSemicolon)
		p.optNewlines()
		if !p.is(tSemicolon) {
			s.cond = p.expr()
		}
		p.expect(tSemicolon)
		p.optNewlines()
		if !p.is(tRparen) {
			s.post = p.simpleStmt()
		}
		p.expect(tRparen)
		p.loops++
		s.body = p.body()
		p.loops--
		return s
	}
	s := p.simpleStmt()
	p.endSimple()
	return s
}

func (p *parser) simpleStmt() Stmt {
	t := p.tok()
	switch t.kind {
	case tPrint, tPrintf:
		return p.printStmt()
	case tDelete:
		p.advance()
		paren := false
		if p.is(tLparen) {
			paren = true
			p.advance()
		}
		arr := p.varRef(p.expect(tName))
		s := &DeleteStmt{arr: arr}
		if p.is(tLbracket) {
			p.advance()
			s.index = p.exprList(tRbracket)
			p.expect(tRbracket)
		}
		if paren {
			p.expect(tRparen)
		}
		return s
	case tNext, tNextfile:
		p.advance()
		if p.inBegEnd {
			p.fail(t, t.String()+" used in BEGIN or END action")
		}
		if t.kind == tNext {
			return &NextStmt{}
		}
		return &NextfileStmt{}
	case tExit:
		p.advance()
		s := &ExitStmt{}
		if !p.isTerm() {
			s.e = p.expr()
		}
		return s
	case tReturn:
		p.advance()
		if p.funcName == "" {
			p.fail(t, "return not in function")
		}
		s := &ReturnStmt{}
		if !p.isTerm() {
			s.e = p.expr()
		}
		return s
	case tBreak, tContinue:
		p.advance()
		if p.loops == 0 {
			p.fail(t, t.String()+" is not allowed outside a loop")
		}
		if t.kind == tBreak {
			return &BreakStmt{}
		}
		return &ContinueStmt{}
	}
	return &ExprStmt{e: p.expr()}
}

func (p *parser) printStmt() Stmt {
	s := &PrintStmt{printf: p.advance().kind == tPrintf}
	switch p.tok().kind {
	case tSemicolon, tNewline, tRbrace, tEOF, tGreater, tAppend, tPipe:
	default:
		saveGt, saveGroup := p.noGt, p.groupOK
		p.noGt = true
		p.groupOK = p.is(tLparen)
		s.args = p.exprList(tEOF)
		p.noGt, p.groupOK = saveGt, saveGroup
		if len(s.args) == 1 {
			if g, ok := s.args[0].(*GroupList); ok {
				s.args = g.exprs
			}
		}
	}
	if s.printf && len(s.args) == 0 {
		p.fail(p.tok(), "printf: no format")
	}
	switch p.tok().kind {
	case tGreater:
		s.redir = redirFile
	case tAppend:
		s.redir = redirAppend
	case tPipe:
		s.redir = redirPipe
	default:
		return s
	}
	p.advance()
	saveGt := p.noGt
	p.noGt = true
	s.dest = p.concat()
	p.noGt = saveGt
	return s
}

// exprList parses comma separated expressions (allowing newlines after
// commas). end is the closing token (only used to allow an empty list).
func (p *parser) exprList(end tokKind) []Expr {
	var list []Expr
	if end != tEOF && p.is(end) {
		return nil
	}
	for {
		list = append(list, p.expr())
		if !p.is(tComma) {
			return list
		}
		p.advance()
		p.optNewlines()
	}
}

func (p *parser) varRef(t token) *VarRef {
	name := t.text
	if p.locals != nil {
		if i, ok := p.locals[name]; ok {
			return &VarRef{scope: scopeLocal, idx: i, name: name}
		}
	}
	if _, ok := p.prog.funcs[name]; ok && p.locals == nil {
		p.fail(t, "function name "+name+" used as a variable")
	}
	i, ok := p.prog.globals[name]
	if !ok {
		i = p.prog.nglob
		p.prog.globals[name] = i
		p.prog.nglob++
	}
	return &VarRef{scope: scopeGlobal, idx: i, name: name}
}

func isLvalue(e Expr) bool {
	switch e.(type) {
	case *VarRef, *IndexExpr, *FieldExpr:
		return true
	}
	return false
}

func isAssignOp(k tokKind) bool {
	switch k {
	case tAssign, tAddAssign, tSubAssign, tMulAssign, tDivAssign, tModAssign, tPowAssign:
		return true
	}
	return false
}

// expr parses an expression including assignment (lowest precedence).
func (p *parser) expr() Expr {
	lhs := p.ternary()
	if isAssignOp(p.tok().kind) && isLvalue(lhs) {
		op := p.advance().kind
		p.optNewlines()
		rhs := p.expr()
		return &AssignExpr{lhs: lhs, op: op, rhs: rhs}
	}
	return lhs
}

func (p *parser) ternary() Expr {
	cond := p.or()
	if !p.is(tQuestion) {
		return cond
	}
	p.advance()
	p.optNewlines()
	yes := p.expr()
	p.optNewlines()
	p.expect(tColon)
	p.optNewlines()
	no := p.expr()
	return &CondExpr{cond: cond, yes: yes, no: no}
}

func (p *parser) or() Expr {
	e := p.and()
	for p.is(tOr) {
		p.advance()
		p.optNewlines()
		e = &BinaryExpr{op: tOr, l: e, r: p.and()}
	}
	return e
}

func (p *parser) and() Expr {
	e := p.in()
	for p.is(tAnd) {
		p.advance()
		p.optNewlines()
		e = &BinaryExpr{op: tAnd, l: e, r: p.in()}
	}
	return e
}

func (p *parser) in() Expr {
	e := p.match()
	for p.is(tIn) {
		p.advance()
		arr := p.varRef(p.expect(tName))
		var index []Expr
		if g, ok := e.(*GroupList); ok {
			index = g.exprs
		} else {
			index = []Expr{e}
		}
		e = &InExpr{index: index, arr: arr}
	}
	return e
}

func (p *parser) match() Expr {
	e := p.compare()
	for p.is(tMatch) || p.is(tNoMatch) {
		neg := p.advance().kind == tNoMatch
		e = &MatchExpr{l: e, re: p.compare(), neg: neg}
	}
	return e
}

func (p *parser) compare() Expr {
	e := p.pipeGetline()
	switch k := p.tok().kind; k {
	case tLess, tLE, tNE, tEQ, tGE, tGreater:
		if k == tGreater && p.noGt {
			return e
		}
		p.advance()
		return &BinaryExpr{op: k, l: e, r: p.pipeGetline()}
	}
	return e
}

func (p *parser) pipeGetline() Expr {
	e := p.concat()
	for p.is(tPipe) && p.peekKind(1) == tGetline {
		p.advance()
		p.advance()
		e = &GetlineExpr{kind: getlineCmd, src: e, lv: p.optLvalue()}
	}
	return e
}

func (p *parser) startsConcat() bool {
	switch p.tok().kind {
	case tNumber, tString, tRegex, tName, tFuncName, tBuiltin, tDollar, tNot, tLparen, tIncr, tDecr, tSub, tAdd:
		return true
	}
	return false
}

func (p *parser) concat() Expr {
	e := p.additive()
	for p.startsConcat() {
		if p.is(tNot) {
			// "a !b" is not concatenation (avoid clashing with != / !~)
			break
		}
		e = &ConcatExpr{l: e, r: p.additive()}
	}
	return e
}

func (p *parser) additive() Expr {
	e := p.mul()
	for p.is(tAdd) || p.is(tSub) {
		op := p.advance().kind
		e = &BinaryExpr{op: op, l: e, r: p.mul()}
	}
	return e
}

func (p *parser) mul() Expr {
	e := p.unary()
	for p.is(tMul) || p.is(tDiv) || p.is(tMod) {
		op := p.advance().kind
		e = &BinaryExpr{op: op, l: e, r: p.unary()}
	}
	return e
}

func (p *parser) unary() Expr {
	switch p.tok().kind {
	case tNot, tSub, tAdd:
		op := p.advance().kind
		return &UnaryExpr{op: op, e: p.unary()}
	}
	return p.pow()
}

func (p *parser) pow() Expr {
	e := p.postfix()
	if p.is(tPow) {
		p.advance()
		return &BinaryExpr{op: tPow, l: e, r: p.powRHS()}
	}
	return e
}

func (p *parser) powRHS() Expr {
	switch p.tok().kind {
	case tNot, tSub, tAdd:
		op := p.advance().kind
		return &UnaryExpr{op: op, e: p.powRHS()}
	}
	return p.pow()
}

func (p *parser) postfix() Expr {
	e := p.primary()
	if (p.is(tIncr) || p.is(tDecr)) && isLvalue(e) {
		inc := p.advance().kind == tIncr
		return &IncDecExpr{lv: e, inc: inc}
	}
	return e
}

// optLvalue parses the optional variable after getline.
func (p *parser) optLvalue() Expr {
	switch p.tok().kind {
	case tName, tDollar:
		return p.primary()
	}
	return nil
}

func (p *parser) primary() Expr {
	t := p.tok()
	switch t.kind {
	case tNumber:
		p.advance()
		return &NumLit{val: t.num}
	case tString:
		p.advance()
		return &StrLit{val: t.text}
	case tRegex:
		p.advance()
		re, err := compileRegex(t.text)
		if err != nil {
			p.fail(t, err.Error())
		}
		return &RegexLit{src: t.text, re: re}
	case tLparen:
		p.advance()
		saveGt, saveGroup := p.noGt, p.groupOK
		p.noGt, p.groupOK = false, false
		e := p.expr()
		if p.is(tComma) {
			p.advance()
			p.optNewlines()
			list := append([]Expr{e}, p.exprList(tEOF)...)
			p.expect(tRparen)
			p.noGt = saveGt
			p.groupOK = saveGroup
			if !p.is(tIn) && !saveGroup {
				p.fail(t, "illegal grouping (a, b) outside print or 'in'")
			}
			return &GroupList{exprs: list}
		}
		p.expect(tRparen)
		p.noGt, p.groupOK = saveGt, saveGroup
		return &GroupExpr{e: e}
	case tDollar:
		p.advance()
		switch p.tok().kind {
		case tIncr, tDecr, tSub, tAdd, tNot:
			if p.is(tIncr) || p.is(tDecr) {
				return &FieldExpr{index: p.primary()}
			}
			op := p.advance().kind
			return &FieldExpr{index: &UnaryExpr{op: op, e: p.primary()}}
		}
		return &FieldExpr{index: p.primary()}
	case tIncr, tDecr:
		p.advance()
		lt := p.tok()
		lv := p.primary()
		if !isLvalue(lv) {
			p.fail(lt, "++ or -- applied to a non-variable")
		}
		return &IncDecExpr{lv: lv, inc: t.kind == tIncr, pre: true}
	case tName:
		p.advance()
		v := p.varRef(t)
		if p.is(tLbracket) {
			p.advance()
			saveGt := p.noGt
			p.noGt = false
			index := p.exprList(tRbracket)
			p.noGt = saveGt
			if len(index) == 0 {
				p.unexpected()
			}
			p.expect(tRbracket)
			return &IndexExpr{arr: v, index: index}
		}
		return v
	case tFuncName:
		p.advance()
		if p.locals != nil {
			if _, ok := p.locals[t.text]; ok {
				p.fail(t, "attempt to call parameter "+t.text+" as a function")
			}
		}
		p.expect(tLparen)
		saveGt := p.noGt
		p.noGt = false
		p.optNewlines()
		args := p.exprList(tRparen)
		p.optNewlines()
		p.noGt = saveGt
		p.expect(tRparen)
		c := &UserCall{name: t.text, args: args, line: t.line}
		p.calls = append(p.calls, c)
		return c
	case tBuiltin:
		p.advance()
		var args []Expr
		if p.is(tLparen) {
			p.advance()
			saveGt := p.noGt
			p.noGt = false
			p.optNewlines()
			args = p.exprList(tRparen)
			p.optNewlines()
			p.noGt = saveGt
			p.expect(tRparen)
		} else if t.text != "length" {
			p.fail(p.tok(), "expected ( after "+t.text)
		}
		p.checkBuiltin(t, args)
		return &BuiltinCall{name: t.text, args: args}
	case tGetline:
		p.advance()
		g := &GetlineExpr{kind: getlineMain, lv: p.optLvalue()}
		if p.is(tLess) {
			p.advance()
			g.kind = getlineFile
			g.src = p.primary()
		}
		return g
	}
	p.unexpected()
	return nil
}

func (p *parser) checkBuiltin(t token, args []Expr) {
	lo, hi := 0, 0
	switch t.text {
	case "length":
		lo, hi = 0, 1
	case "substr":
		lo, hi = 2, 3
	case "index", "atan2":
		lo, hi = 2, 2
	case "split":
		lo, hi = 2, 3
	case "sub", "gsub":
		lo, hi = 2, 3
	case "match":
		lo, hi = 2, 2
	case "sprintf":
		lo, hi = 1, 1<<30
	case "sin", "cos", "exp", "log", "sqrt", "int", "tolower", "toupper", "system", "close":
		lo, hi = 1, 1
	case "rand":
		lo, hi = 0, 0
	case "srand", "fflush":
		lo, hi = 0, 1
	}
	if len(args) < lo || len(args) > hi {
		p.fail(t, fmt.Sprintf("%s: wrong number of arguments (%d)", t.text, len(args)))
	}
	switch t.text {
	case "split":
		if _, ok := args[1].(*VarRef); !ok {
			p.fail(t, "split: second argument must be an array name")
		}
	case "sub", "gsub":
		if len(args) == 3 && !isLvalue(args[2]) {
			p.fail(t, t.text+": third argument must be a variable, field or array element")
		}
	}
}
