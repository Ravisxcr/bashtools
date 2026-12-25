package main

import "testing"

func TestParseMode(t *testing.T) {
	cases := []struct {
		spec string
		cur  uint32
		want uint32
		bad  bool
	}{
		{"644", 0, 0o644, false},
		{"0444", 0, 0o444, false},
		{"u+x", 0o644, 0o744, false},
		{"a-w", 0o666, 0o444, false},
		{"go=r", 0o666, 0o644, false},
		{"u=rw,go=", 0o777, 0o600, false},
		{"+w", 0o444, 0o644, false}, // umask 022 filters g,o
		{"-w", 0o666, 0o466, false}, // no WHO: umask 022 leaves g,o untouched
		{"a+w", 0o444, 0o666, false},
		{"u=g", 0o470, 0o770, false},
		{"u-w,a+r", 0o200, 0o444, false},
		{"", 0, 0, true},
		{"u+q", 0, 0, true},
		{"889", 0, 0, true},
		{"u", 0, 0, true},
	}
	for _, c := range cases {
		got, err := parseMode(c.spec, c.cur, false)
		if c.bad {
			if err == nil {
				t.Errorf("%q: expected error", c.spec)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%q cur=%o: got %o err=%v want %o", c.spec, c.cur, got, err, c.want)
		}
	}
}

func TestExecX(t *testing.T) {
	if got, _ := parseMode("a+X", 0o644, false); got != 0o644 {
		t.Errorf("X on plain file: %o", got)
	}
	if got, _ := parseMode("a+X", 0o644, true); got != 0o755 {
		t.Errorf("X on dir: %o", got)
	}
}
