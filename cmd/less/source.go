package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// source holds the lines of one input. A background goroutine appends to it
// while the pager is already displaying, so every accessor locks.
type source struct {
	name string // display name ("standard input" for -)
	path string // file name as given, "-" for stdin, "" for built-in text

	open func() (io.Reader, *os.File, error) // nil: r is already set

	mu      sync.Mutex
	lines   []string
	partial []byte // trailing text without a newline yet
	bytes   int64
	eof     bool
	err     error
	started bool
	notify  func()

	r    io.Reader
	file *os.File // regular files only: polled for growth in follow mode
}

// newReaderSource wraps an already open reader.
func newReaderSource(name string, r io.Reader) *source {
	s := &source{name: name, path: name, r: r}
	if f, ok := r.(*os.File); ok {
		if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() {
			s.file = f
		}
	}
	return s
}

// newFileSource opens path lazily, when the file is first displayed.
func newFileSource(path string) *source {
	s := &source{name: path, path: path}
	s.open = func() (io.Reader, *os.File, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, err
		}
		return f, f, nil
	}
	return s
}

// newTextSource returns a fully loaded source holding text.
func newTextSource(name, text string) *source {
	s := &source{name: name, started: true}
	s.add([]byte(text))
	s.eof = true
	return s
}

// start begins reading in the background (once). notify is called, from the
// reading goroutine, whenever new data or EOF arrives; it may be nil.
// A later call with a non-nil notify replaces the callback.
func (s *source) start(notify func()) {
	s.mu.Lock()
	if notify != nil {
		s.notify = notify
	}
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	go s.readLoop()
}

func (s *source) fire() {
	s.mu.Lock()
	f := s.notify
	s.mu.Unlock()
	if f != nil {
		f()
	}
}

// readAll reads synchronously until EOF (used by cat mode helpers and tests).
func (s *source) readAll() {
	s.mu.Lock()
	s.started = true
	s.mu.Unlock()
	s.readLoop()
}

func (s *source) readLoop() {
	notify := s.fire
	if s.open != nil {
		r, f, err := s.open()
		if err != nil {
			s.mu.Lock()
			s.err, s.eof = err, true
			s.mu.Unlock()
			notify()
			return
		}
		s.mu.Lock()
		s.r, s.file = r, f
		s.mu.Unlock()
	}
	buf := make([]byte, 64*1024)
	for {
		n, err := s.r.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.add(buf[:n])
			s.mu.Unlock()
			notify()
		}
		if err != nil {
			s.mu.Lock()
			s.eof = true
			if err != io.EOF {
				s.err = err
			}
			s.mu.Unlock()
			notify()
			return
		}
	}
}

// add appends data; the caller holds mu (or owns s exclusively).
func (s *source) add(b []byte) {
	s.bytes += int64(len(b))
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			s.partial = append(s.partial, b...)
			return
		}
		var line string
		if len(s.partial) > 0 {
			line = string(append(s.partial, b[:i]...))
			s.partial = s.partial[:0]
		} else {
			line = string(b[:i])
		}
		s.lines = append(s.lines, strings.TrimSuffix(line, "\r"))
		b = b[i+1:]
	}
}

// poll reads data appended to a regular file after EOF (follow mode). It
// reports whether anything new arrived.
func (s *source) poll() bool {
	s.mu.Lock()
	f, done := s.file, s.eof
	s.mu.Unlock()
	if f == nil || !done {
		return false
	}
	got := false
	buf := make([]byte, 64*1024)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.add(buf[:n])
			s.mu.Unlock()
			got = true
		}
		if n == 0 || err != nil {
			return got
		}
	}
}

// count returns the number of lines, counting an unterminated last line.
func (s *source) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.lines)
	if len(s.partial) > 0 {
		n++
	}
	return n
}

// line returns line i (0-based); out of range gives "".
func (s *source) line(i int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= 0 && i < len(s.lines) {
		return s.lines[i]
	}
	if i == len(s.lines) && len(s.partial) > 0 {
		return strings.TrimSuffix(string(s.partial), "\r")
	}
	return ""
}

// state returns EOF, the read error and the bytes read so far.
func (s *source) state() (eof bool, err error, n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.eof, s.err, s.bytes
}

func (s *source) isEOF() bool {
	eof, _, _ := s.state()
	return eof
}

// waitFor polls until cond() holds, EOF is reached or timeout expires.
func (s *source) waitFor(cond func() bool, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for !cond() && !s.isEOF() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
}
