package main

import "testing"

func TestParseKeyDef(t *testing.T) {
	k, err := parseKeyDef("2.3b,4.2nr")
	if err != nil {
		t.Fatal(err)
	}
	if k.sf != 2 || k.sc != 3 || k.ef != 4 || k.ec != 2 || !k.startBlanks || !k.opts.num || !k.opts.rev {
		t.Errorf("got %+v", k)
	}
	k, _ = parseKeyDef("3")
	if k.sf != 3 || k.sc != 1 || k.ef != 0 {
		t.Errorf("got %+v", k)
	}
	for _, bad := range []string{"0", "a", "1.0", "1,", "1x", "1,0"} {
		if _, err := parseKeyDef(bad); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}

func TestExtract(t *testing.T) {
	c := newComparator(nil, keyOpts{}, "", false, true)
	cases := []struct{ line, key, want string }{
		{"a b c", "2,2", " b"},
		{"a b c", "2b,2", "b"},
		{"a  bcd c", "2.3,2.3", "b"},
		{"a  bcd c", "2.2b,2", "cd"},
		{"one two", "3", ""},
	}
	for _, tc := range cases {
		k, _ := parseKeyDef(tc.key)
		if got := string(c.extract([]byte(tc.line), k)); got != tc.want {
			t.Errorf("%q key %s = %q, want %q", tc.line, tc.key, got, tc.want)
		}
	}
	c = newComparator(nil, keyOpts{}, ":", true, true)
	k, _ := parseKeyDef("2,2")
	if got := string(c.extract([]byte("x:yy:z"), k)); got != "yy" {
		t.Errorf("sep extract = %q", got)
	}
}

func TestCompare(t *testing.T) {
	sign := func(i int) int {
		if i < 0 {
			return -1
		} else if i > 0 {
			return 1
		}
		return 0
	}
	tests := []struct {
		a, b string
		o    keyOpts
		want int
	}{
		{"10", "9", keyOpts{num: true}, 1},
		{"10", "9", keyOpts{}, -1},
		{"-5", "3", keyOpts{num: true}, -1},
		{"1.50", "1.5", keyOpts{num: true}, 0},
		{"abc", "ABD", keyOpts{fold: true}, -1},
		{"2K", "1500", keyOpts{human: true}, 1},
		{"1G", "1023M", keyOpts{human: true}, 1},
		{"file10", "file9", keyOpts{ver: true}, 1},
		{"file01", "file1", keyOpts{ver: true}, 0},
	}
	for _, tc := range tests {
		if got := sign(compareValues([]byte(tc.a), []byte(tc.b), tc.o)); got != tc.want {
			t.Errorf("%q vs %q %+v = %d, want %d", tc.a, tc.b, tc.o, got, tc.want)
		}
	}
}

func TestCompareKeysReverse(t *testing.T) {
	k, _ := parseKeyDef("2nr")
	c := newComparator([]keyDef{k}, keyOpts{}, "", false, false)
	if c.compare([]byte("x 1"), []byte("y 2")) <= 0 {
		t.Error("reverse numeric: 1 should sort after 2")
	}
}
