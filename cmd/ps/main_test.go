package main

import (
	"strings"
	"testing"
	"time"

	"wintools/internal/proc"
)

func TestParseColumns(t *testing.T) {
	cols, err := parseColumns([]string{"pid,comm", "time=CPU"})
	if err != nil || len(cols) != 3 {
		t.Fatalf("got %v %v", cols, err)
	}
	if cols[1].header != "NAME" || cols[2].header != "CPU" {
		t.Errorf("headers %q %q", cols[1].header, cols[2].header)
	}
	if _, err := parseColumns([]string{"pid,nope"}); err == nil {
		t.Error("expected error")
	}
}

func TestBuildTable(t *testing.T) {
	list := []proc.Info{
		{PID: 4, Name: "System", Access: true, CPUTime: 3661 * time.Second, WorkingSet: 2048 * 1024},
		{PID: 1000, Name: "locked.exe"},
	}
	cols, _ := parseColumns([]string{"pid,name,time,rss"})
	got := buildTable(list, cols, time.Now(), false)
	want := "" +
		" PID NAME           TIME  RSS\n" +
		"   4 System     01:01:01 2048\n" +
		"1000 locked.exe\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := buildTable(list, cols, time.Now(), true); strings.Contains(got, "PID") {
		t.Errorf("headers not suppressed: %q", got)
	}
}
