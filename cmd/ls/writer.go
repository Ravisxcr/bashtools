package main

import (
	"bufio"
	"io"
)

type writer struct{ *bufio.Writer }

func newWriter(w io.Writer) *writer { return &writer{bufio.NewWriterSize(w, 64*1024)} }

func (w *writer) line(s string) {
	w.WriteString(s)
	w.WriteByte('\n')
}

func (w *writer) flush() { w.Flush() }
