package main

import "regexp"

// Expr is an expression node.
type Expr interface{ expr() }

// Stmt is a statement node.
type Stmt interface{ stmt() }

type scope int

const (
	scopeGlobal scope = iota
	scopeLocal
)

type (
	NumLit   struct{ val float64 }
	StrLit   struct{ val string }
	RegexLit struct {
		src string
		re  *regexp.Regexp
	}
	// VarRef is a scalar or array variable reference.
	VarRef struct {
		scope scope
		idx   int
		name  string
	}
	IndexExpr struct {
		arr   *VarRef
		index []Expr
	}
	FieldExpr  struct{ index Expr }
	AssignExpr struct {
		lhs Expr // VarRef, IndexExpr or FieldExpr
		op  tokKind
		rhs Expr
	}
	CondExpr   struct{ cond, yes, no Expr }
	BinaryExpr struct {
		op   tokKind
		l, r Expr
	}
	UnaryExpr struct {
		op tokKind
		e  Expr
	}
	IncDecExpr struct {
		lv  Expr
		inc bool
		pre bool
	}
	MatchExpr struct {
		l, re Expr
		neg   bool
	}
	InExpr struct {
		index []Expr
		arr   *VarRef
	}
	ConcatExpr  struct{ l, r Expr }
	BuiltinCall struct {
		name string
		args []Expr
	}
	UserCall struct {
		name string
		fn   *funcDef
		args []Expr
		line int
	}
	GetlineExpr struct {
		kind getlineKind
		lv   Expr // nil means $0
		src  Expr // file or command
	}
	// GroupList is "(a, b)": valid only as print arguments or before "in".
	GroupList struct{ exprs []Expr }
	// GroupExpr is a parenthesised expression (needed so print (a) > b is
	// understood as a comparison inside parentheses).
	GroupExpr struct{ e Expr }
)

type getlineKind int

const (
	getlineMain getlineKind = iota
	getlineFile
	getlineCmd
)

func (*NumLit) expr()      {}
func (*StrLit) expr()      {}
func (*RegexLit) expr()    {}
func (*VarRef) expr()      {}
func (*IndexExpr) expr()   {}
func (*FieldExpr) expr()   {}
func (*AssignExpr) expr()  {}
func (*CondExpr) expr()    {}
func (*BinaryExpr) expr()  {}
func (*UnaryExpr) expr()   {}
func (*IncDecExpr) expr()  {}
func (*MatchExpr) expr()   {}
func (*InExpr) expr()      {}
func (*ConcatExpr) expr()  {}
func (*BuiltinCall) expr() {}
func (*UserCall) expr()    {}
func (*GetlineExpr) expr() {}
func (*GroupList) expr()   {}
func (*GroupExpr) expr()   {}

type redirKind int

const (
	redirNone redirKind = iota
	redirFile
	redirAppend
	redirPipe
)

type (
	PrintStmt struct {
		printf bool
		args   []Expr
		redir  redirKind
		dest   Expr
	}
	ExprStmt struct{ e Expr }
	IfStmt   struct {
		cond      Expr
		then, els Stmt
	}
	WhileStmt struct {
		cond Expr
		body Stmt
	}
	DoStmt struct {
		body Stmt
		cond Expr
	}
	ForStmt struct {
		init Stmt
		cond Expr
		post Stmt
		body Stmt
	}
	ForInStmt struct {
		v    *VarRef
		arr  *VarRef
		body Stmt
	}
	BlockStmt    struct{ list []Stmt }
	NextStmt     struct{}
	NextfileStmt struct{}
	ExitStmt     struct{ e Expr }
	ReturnStmt   struct{ e Expr }
	BreakStmt    struct{}
	ContinueStmt struct{}
	DeleteStmt   struct {
		arr   *VarRef
		index []Expr // nil: delete whole array
	}
)

func (*PrintStmt) stmt()    {}
func (*ExprStmt) stmt()     {}
func (*IfStmt) stmt()       {}
func (*WhileStmt) stmt()    {}
func (*DoStmt) stmt()       {}
func (*ForStmt) stmt()      {}
func (*ForInStmt) stmt()    {}
func (*BlockStmt) stmt()    {}
func (*NextStmt) stmt()     {}
func (*NextfileStmt) stmt() {}
func (*ExitStmt) stmt()     {}
func (*ReturnStmt) stmt()   {}
func (*BreakStmt) stmt()    {}
func (*ContinueStmt) stmt() {}
func (*DeleteStmt) stmt()   {}

// item is one pattern-action rule.
type item struct {
	pattern  Expr // nil: always
	pattern2 Expr // non-nil for range patterns
	action   *BlockStmt
	inRange  bool
}

type funcDef struct {
	name   string
	params []string
	body   *BlockStmt
}

type program struct {
	begins  []*BlockStmt
	items   []*item
	ends    []*BlockStmt
	funcs   map[string]*funcDef
	globals map[string]int // name -> global index
	nglob   int
}
