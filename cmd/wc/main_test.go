package main

import (
	"strings"
	"testing"
)

func TestCount(t *testing.T) {
	c, _ := count(strings.NewReader("héllo wörld\r\nfoo\tbar\n\nlast"))
	if c.lines != 3 || c.words != 5 || c.chars != 26 || c.bytes != 28 {
		t.Errorf("got %+v", c)
	}
	if c.maxLen != 11 {
		t.Errorf("maxLen = %d", c.maxLen)
	}
}
