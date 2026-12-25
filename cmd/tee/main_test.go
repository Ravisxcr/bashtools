package main

import (
	"errors"
	"io"
	"strings"
	"testing"
)

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("boom") }

func TestCopyAll(t *testing.T) {
	var a, b strings.Builder
	status := 0
	err := copyAll(strings.NewReader("hello\n"), []io.Writer{&a, failWriter{}, &b},
		[]string{"standard output", "bad", "b"}, &status)
	if err != nil || a.String() != "hello\n" || b.String() != "hello\n" || status != 1 {
		t.Errorf("a=%q b=%q status=%d err=%v", a.String(), b.String(), status, err)
	}
}
