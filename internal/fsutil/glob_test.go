package fsutil

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExpandArgs(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a.txt", "b.txt", "c.log"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o644)
	}
	got := ExpandArgs([]string{filepath.Join(dir, "*.txt"), "plain", "nomatch*"})
	want := []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt"), "plain", "nomatch*"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
