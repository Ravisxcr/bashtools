// Package fsutil holds code shared by the wintools commands.
package fsutil

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ExpandArgs expands wildcard patterns (*, ?, [...]) in args, since cmd.exe
// does not do it for us. Arguments without wildcards, and patterns that match
// nothing, are passed through unchanged (Unix shell behaviour).
func ExpandArgs(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.ContainsAny(a, "*?[") {
			out = append(out, a)
			continue
		}
		matches, err := filepath.Glob(a)
		if err != nil || len(matches) == 0 {
			out = append(out, a)
			continue
		}
		sort.Strings(matches)
		out = append(out, matches...)
	}
	return out
}

// Exists reports whether path exists.
func Exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
