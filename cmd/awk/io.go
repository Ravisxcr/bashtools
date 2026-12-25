package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"syscall"
)

// ---- field splitting ----

type splitMode int

const (
	spWhite splitMode = iota // FS == " ": runs of blanks and newlines
	spLit                    // single character
	spRegex
	spChars // FS == "": each character is a field
)

type splitter struct {
	mode splitMode
	lit  string
	re   *regexp.Regexp
}

// newSplitter builds the field splitter for fs. In paragraph mode (RS="")
// newline always separates fields too.
func newSplitter(fs string, paragraph bool) *splitter {
	switch {
	case fs == " ":
		return &splitter{mode: spWhite}
	case fs == "":
		return &splitter{mode: spChars}
	}
	single := len([]rune(fs)) == 1 && fs != "\\"
	if single && !paragraph {
		return &splitter{mode: spLit, lit: fs}
	}
	src := fs
	if single {
		src = regexp.QuoteMeta(fs)
	} else if fs == "\\" {
		src = `\\`
	}
	if paragraph {
		src = "(" + src + ")|\n"
	}
	re, err := compileRegex(src)
	if err != nil {
		fatalf("%s", err.Error())
	}
	return &splitter{mode: spRegex, re: re}
}

func (sp *splitter) split(s string, emit func(string)) {
	if s == "" {
		return
	}
	switch sp.mode {
	case spWhite:
		i := 0
		for {
			for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
				i++
			}
			if i >= len(s) {
				return
			}
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != '\n' {
				j++
			}
			emit(s[i:j])
			i = j
		}
	case spLit:
		for {
			k := strings.Index(s, sp.lit)
			if k < 0 {
				emit(s)
				return
			}
			emit(s[:k])
			s = s[k+len(sp.lit):]
		}
	case spChars:
		for _, r := range s {
			emit(string(r))
		}
	case spRegex:
		prev := 0
		for _, m := range sp.re.FindAllStringIndex(s, -1) {
			if m[1] == m[0] {
				continue
			}
			emit(s[prev:m[0]])
			prev = m[1]
		}
		emit(s[prev:])
	}
}

// ---- record reading ----

type recordReader struct {
	r     io.Reader
	buf   []byte
	start int
	eof   bool
	err   error
}

func newRecordReader(r io.Reader) *recordReader { return &recordReader{r: r} }

var paraSep = regexp.MustCompile(`\r?\n(?:\r?\n)+`)

// fill reads more input; it returns false at end of input.
func (rr *recordReader) fill() bool {
	if rr.eof {
		return false
	}
	if rr.start > 0 {
		n := copy(rr.buf, rr.buf[rr.start:])
		rr.buf = rr.buf[:n]
		rr.start = 0
	}
	if cap(rr.buf)-len(rr.buf) < 32*1024 {
		nb := make([]byte, len(rr.buf), 2*cap(rr.buf)+64*1024)
		copy(nb, rr.buf)
		rr.buf = nb
	}
	n, err := rr.r.Read(rr.buf[len(rr.buf):cap(rr.buf)])
	rr.buf = rr.buf[:len(rr.buf)+n]
	if err != nil {
		rr.eof = true
		if err != io.EOF && !errors.Is(err, syscall.ERROR_BROKEN_PIPE) {
			rr.err = err
		}
	}
	return true
}

// read returns the next record according to the current RS.
func (rr *recordReader) read(in *interp) (string, bool) {
	switch {
	case in.paragraph:
		return rr.readParagraph()
	case in.rsRegex != nil:
		return rr.readRegex(in.rsRegex)
	}
	sep := byte('\n')
	if in.rs != "" {
		sep = in.rs[0]
	}
	for {
		data := rr.buf[rr.start:]
		if k := bytes.IndexByte(data, sep); k >= 0 {
			rec := data[:k]
			rr.start += k + 1
			if sep == '\n' && len(rec) > 0 && rec[len(rec)-1] == '\r' {
				rec = rec[:len(rec)-1]
			}
			return string(rec), true
		}
		if !rr.fill() {
			break
		}
	}
	data := rr.buf[rr.start:]
	rr.start = len(rr.buf)
	if len(data) == 0 {
		return "", false
	}
	if sep == '\n' && data[len(data)-1] == '\r' {
		data = data[:len(data)-1]
	}
	return string(data), true
}

func (rr *recordReader) readRegex(re *regexp.Regexp) (string, bool) {
	for {
		data := rr.buf[rr.start:]
		for off := 0; off < len(data); {
			m := re.FindIndex(data[off:])
			if m == nil {
				break
			}
			ms, me := off+m[0], off+m[1]
			if ms == me { // ignore empty matches
				off = ms + 1
				continue
			}
			if me == len(data) && !rr.eof {
				break // the separator might continue: read more
			}
			rec := string(data[:ms])
			rr.start += me
			return rec, true
		}
		if !rr.fill() {
			break
		}
	}
	data := rr.buf[rr.start:]
	rr.start = len(rr.buf)
	if len(data) == 0 {
		return "", false
	}
	return string(data), true
}

func (rr *recordReader) readParagraph() (string, bool) {
	// skip leading newlines
	for {
		data := rr.buf[rr.start:]
		i := 0
		for i < len(data) && (data[i] == '\n' || (data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n')) {
			i++
		}
		rr.start += i
		if rr.start < len(rr.buf) && !(rr.buf[rr.start] == '\r' && rr.start+1 == len(rr.buf)) {
			break
		}
		if !rr.fill() {
			break
		}
	}
	clean := func(b []byte) string {
		s := strings.ReplaceAll(string(b), "\r\n", "\n")
		return strings.TrimRight(s, "\r\n")
	}
	for {
		data := rr.buf[rr.start:]
		if m := paraSep.FindIndex(data); m != nil && (m[1] < len(data) || rr.eof) {
			rec := clean(data[:m[0]])
			rr.start += m[1]
			return rec, true
		}
		if !rr.fill() {
			break
		}
	}
	data := rr.buf[rr.start:]
	rr.start = len(rr.buf)
	rec := clean(data)
	if rec == "" {
		return "", false
	}
	return rec, true
}

// ---- main input ----

func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	if errors.Is(err, fs.ErrPermission) {
		return "Permission denied"
	}
	return err.Error()
}

func (in *interp) stdin() *recordReader {
	if in.stdinRR == nil {
		in.stdinRR = newRecordReader(os.Stdin)
	}
	return in.stdinRR
}

// isAssignment reports whether an operand has the form var=value.
func isAssignment(arg string) (string, string, bool) {
	name, val, ok := strings.Cut(arg, "=")
	if !ok || name == "" || !isNameStart(name[0]) {
		return "", "", false
	}
	for i := 1; i < len(name); i++ {
		if !isNameStart(name[i]) && !isDigit(name[i]) {
			return "", "", false
		}
	}
	return name, val, true
}

func (in *interp) openNextFile() bool {
	argv := in.globals[gARGV]
	for {
		argc := int(in.globals[gARGC].v.num())
		if in.argIndex >= argc {
			break
		}
		var arg string
		if argv.arr != nil {
			arg = argv.arr.m[fmt.Sprint(in.argIndex)].str(in.convfmt)
		}
		in.argIndex++
		if arg == "" {
			continue
		}
		if name, val, ok := isAssignment(arg); ok {
			in.setVarByName(name, val)
			continue
		}
		in.usedFile = true
		if arg == "-" || arg == "/dev/stdin" {
			in.mainRR = in.stdin()
		} else {
			f, err := os.Open(arg)
			if err == nil {
				if fi, serr := f.Stat(); serr == nil && fi.IsDir() {
					f.Close()
					in.warn(fmt.Sprintf("cannot read %q (Is a directory)", arg))
					continue
				}
			}
			if err != nil {
				in.warn(fmt.Sprintf("cannot open %q (%s)", arg, reason(err)))
				continue
			}
			in.mainFile = f
			in.mainRR = newRecordReader(f)
		}
		in.globals[gFILENAME].v = str(arg)
		in.globals[gFNR].v = num(0)
		return true
	}
	if !in.usedFile {
		in.usedFile = true
		in.mainRR = in.stdin()
		in.globals[gFNR].v = num(0)
		return true
	}
	return false
}

// warn reports a non-fatal error; the exit status becomes 2.
func (in *interp) warn(msg string) {
	in.out.Flush()
	fmt.Fprintf(os.Stderr, "awk: %s\n", msg)
	in.status = 2
}

func (in *interp) closeMain() {
	if in.mainFile != nil {
		in.mainFile.Close()
		in.mainFile = nil
	}
	in.mainRR = nil
}

func (in *interp) nextMainRecord() (string, bool) {
	for {
		if in.mainRR == nil {
			if !in.openNextFile() {
				return "", false
			}
		}
		rec, ok := in.mainRR.read(in)
		if ok {
			return rec, true
		}
		if err := in.mainRR.err; err != nil {
			in.warn(fmt.Sprintf("read error (%s)", reason(err)))
			in.mainRR.err = nil
		}
		in.closeMain()
	}
}

// ---- getline ----

type inStream struct {
	rr   *recordReader
	f    *os.File
	cmd  *exec.Cmd
	pipe io.ReadCloser
}

func (in *interp) getline(e *GetlineExpr) value {
	var rec string
	switch e.kind {
	case getlineMain:
		r, ok := in.nextMainRecord()
		if !ok {
			return num(0)
		}
		in.incNR()
		rec = r
	case getlineFile, getlineCmd:
		name := in.eval(e.src).str(in.convfmt)
		st := in.inputs[name]
		if st == nil {
			var err error
			if e.kind == getlineFile {
				st, err = in.openInputFile(name)
			} else {
				st, err = in.openInputCmd(name)
			}
			if err != nil {
				return num(-1)
			}
			in.inputs[name] = st
		}
		r, ok := st.rr.read(in)
		if !ok {
			if st.rr.err != nil {
				return num(-1)
			}
			return num(0)
		}
		if e.kind == getlineCmd {
			nr := in.globals[gNR]
			nr.v = num(nr.v.num() + 1)
		}
		rec = r
	}
	if e.lv == nil {
		in.setRecord(rec)
	} else {
		in.lset(in.lvalue(e.lv), strnum(rec))
	}
	return num(1)
}

func (in *interp) openInputFile(name string) (*inStream, error) {
	if name == "-" || name == "/dev/stdin" {
		return &inStream{rr: in.stdin()}, nil
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		f.Close()
		return nil, errors.New("is a directory")
	}
	return &inStream{rr: newRecordReader(f), f: f}, nil
}

// shellCommand runs command through %ComSpec% /s /c, like sh -c on Unix.
func shellCommand(command string) *exec.Cmd {
	shell := os.Getenv("ComSpec")
	if shell == "" {
		shell = "cmd.exe"
	}
	c := exec.Command(shell)
	// /s: strip exactly the outer quotes we add, keep everything inside.
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + shell + `" /s /c "` + command + `"`}
	return c
}

func (in *interp) openInputCmd(command string) (*inStream, error) {
	in.flushAll()
	c := shellCommand(command)
	c.Stdin = os.Stdin
	c.Stderr = os.Stderr
	p, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	return &inStream{rr: newRecordReader(p), cmd: c, pipe: p}, nil
}

// ---- output ----

type outStream struct {
	w         *bufio.Writer
	f         *os.File
	cmd       *exec.Cmd
	pipe      io.WriteCloser
	std       bool
	flushEach bool
}

func (in *interp) getOutput(redir redirKind, name string) *outStream {
	if st, ok := in.outputs[name]; ok {
		return st
	}
	var st *outStream
	switch {
	case redir != redirPipe && (name == "/dev/stdout" || name == "-"):
		st = &outStream{w: in.out, std: true, flushEach: in.interactive}
	case redir != redirPipe && name == "/dev/stderr":
		st = &outStream{w: in.stderr, std: true, flushEach: true}
	case redir == redirPipe:
		in.flushAll()
		c := shellCommand(name)
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		p, err := c.StdinPipe()
		if err == nil {
			err = c.Start()
		}
		if err != nil {
			fatalf("can't open pipe %q (%s)", name, reason(err))
		}
		st = &outStream{w: bufio.NewWriterSize(p, 64*1024), cmd: c, pipe: p}
	default:
		flag := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
		if redir == redirAppend {
			flag = os.O_WRONLY | os.O_CREATE | os.O_APPEND
		}
		f, err := os.OpenFile(name, flag, 0o644)
		if err != nil {
			fatalf("can't redirect to %q (%s)", name, reason(err))
		}
		st = &outStream{w: bufio.NewWriterSize(f, 64*1024), f: f}
	}
	in.outputs[name] = st
	return st
}

func (in *interp) writeOut(w *bufio.Writer, s string) {
	if _, err := w.WriteString(s); err != nil {
		if w == in.out {
			// stdout went away (e.g. "| head"): stop quietly
			in.closeAll()
			os.Exit(2)
		}
		fatalf("write error (%s)", reason(err))
	}
}

func (in *interp) lineFlush() {
	if in.interactive {
		in.out.Flush()
	}
}

func (in *interp) print(s *PrintStmt) {
	var line string
	switch {
	case s.printf:
		args := make([]value, len(s.args))
		for i, a := range s.args {
			args[i] = in.eval(a)
		}
		line = formatPrintf(args[0].str(in.convfmt), args[1:], in.convfmt)
	case len(s.args) == 0:
		line = in.getRecord() + in.ors
	case len(s.args) == 1:
		line = in.printStr(in.eval(s.args[0])) + in.ors
	default:
		var b strings.Builder
		for i, a := range s.args {
			if i > 0 {
				b.WriteString(in.ofs)
			}
			b.WriteString(in.printStr(in.eval(a)))
		}
		b.WriteString(in.ors)
		line = b.String()
	}
	if s.redir == redirNone {
		in.writeOut(in.out, line)
		in.lineFlush()
		return
	}
	st := in.getOutput(s.redir, in.eval(s.dest).str(in.convfmt))
	in.writeOut(st.w, line)
	if st.flushEach {
		st.w.Flush()
	}
}

func (in *interp) printStr(v value) string {
	if v.kind == kNum {
		return numToStr(v.n, in.ofmt)
	}
	return v.s
}

func (in *interp) flushAll() {
	in.out.Flush()
	in.stderr.Flush()
	for _, st := range in.outputs {
		st.w.Flush()
	}
}

func exitStatus(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

func (in *interp) closeOutput(name string, st *outStream) int {
	delete(in.outputs, name)
	err := st.w.Flush()
	switch {
	case st.std:
		if err != nil {
			return -1
		}
		return 0
	case st.cmd != nil:
		st.pipe.Close()
		return exitStatus(st.cmd.Wait())
	default:
		if cerr := st.f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return -1
		}
		return 0
	}
}

func (in *interp) closeInput(name string, st *inStream) int {
	delete(in.inputs, name)
	switch {
	case st.cmd != nil:
		st.pipe.Close()
		return exitStatus(st.cmd.Wait())
	case st.f != nil:
		if st.f.Close() != nil {
			return -1
		}
	}
	return 0
}

// closeStream implements close(name).
func (in *interp) closeStream(name string) int {
	res := -1
	found := false
	if st, ok := in.outputs[name]; ok {
		found = true
		res = in.closeOutput(name, st)
	}
	if st, ok := in.inputs[name]; ok {
		r := in.closeInput(name, st)
		if !found {
			res = r
		}
	}
	return res
}

func (in *interp) closeAll() {
	in.out.Flush()
	in.stderr.Flush()
	names := make([]string, 0, len(in.outputs))
	for name := range in.outputs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		in.closeOutput(name, in.outputs[name])
	}
	for name, st := range in.inputs {
		in.closeInput(name, st)
	}
	in.closeMain()
}

// system runs command via the shell and returns its exit status.
func (in *interp) system(command string) int {
	in.flushAll()
	c := shellCommand(command)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		in.warn(fmt.Sprintf("system: %s", reason(err)))
		return -1
	}
	return exitStatus(c.Wait())
}
