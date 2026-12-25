package main

import "testing"

func TestHumanSize(t *testing.T) {
	cases := []struct {
		n    int64
		base float64
		want string
	}{
		{0, 1024, "0"},
		{512, 1024, "512"},
		{1024, 1024, "1.0K"},
		{1025, 1024, "1.1K"},
		{1536, 1024, "1.5K"},
		{10 * 1024, 1024, "10K"},
		{10*1024 + 1, 1024, "11K"},
		{3 << 20, 1024, "3.0M"},
		{5 << 30, 1024, "5.0G"},
		{1500, 1000, "1.5k"},
		{2_000_000, 1000, "2.0M"},
	}
	for _, c := range cases {
		if got := humanSize(c.n, c.base); got != c.want {
			t.Errorf("humanSize(%d,%v)=%q want %q", c.n, c.base, got, c.want)
		}
	}
}

func TestFormatUnits(t *testing.T) {
	o := &options{unit: 1024}
	if got := o.format(1); got != "1" {
		t.Errorf("got %s", got)
	}
	if got := o.format(2049); got != "3" {
		t.Errorf("got %s", got)
	}
	o.unit = 1
	if got := o.format(2049); got != "2049" {
		t.Errorf("got %s", got)
	}
}
