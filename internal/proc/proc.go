// Package proc enumerates processes and formats process data for ps and top.
// This file holds the platform-independent logic (formatting, CPU
// percentages, filtering and sorting); proc_windows.go collects the data.
package proc

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Info describes one process. Fields that could not be read (access denied)
// are left zero and Access is false.
type Info struct {
	PID, PPID, Threads uint32
	Name               string // image name, e.g. "svchost.exe"
	Path               string // full image path, if readable
	User               string // account name without domain
	CPUTime            time.Duration
	Start              time.Time
	WorkingSet         uint64 // bytes (RSS)
	Private            uint64 // private/commit bytes (VSZ)
	CPUPct             float64
	Access             bool
}

// Cmd returns the image path, or [name] when the path is unreadable.
func (p *Info) Cmd() string {
	if p.Path != "" {
		return p.Path
	}
	if strings.HasPrefix(p.Name, "[") {
		return p.Name
	}
	return "[" + p.Name + "]"
}

// CPUTimes are cumulative system times in 100ns units. Kernel includes Idle.
type CPUTimes struct{ Idle, Kernel, User uint64 }

// CPUUsage holds percentages of total CPU capacity between two samples.
type CPUUsage struct{ User, System, Idle, Busy float64 }

// CPUUsageBetween computes the system CPU usage between two samples.
func CPUUsageBetween(prev, cur CPUTimes) CPUUsage {
	dIdle := sub(cur.Idle, prev.Idle)
	dKernel := sub(cur.Kernel, prev.Kernel)
	dUser := sub(cur.User, prev.User)
	total := dKernel + dUser
	if total == 0 {
		return CPUUsage{}
	}
	t := float64(total)
	sys := sub(dKernel, dIdle)
	return CPUUsage{
		User:   float64(dUser) / t * 100,
		System: float64(sys) / t * 100,
		Idle:   float64(dIdle) / t * 100,
		Busy:   float64(dUser+sys) / t * 100,
	}
}

func sub(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}

// CPUPercent computes a process's CPU percentage from two cumulative CPU
// times taken elapsed apart. Unless irix is set the result is divided by the
// number of CPUs (100% == all cores busy); in irix mode 100% is one core.
func CPUPercent(prev, cur, elapsed time.Duration, ncpu int, irix bool) float64 {
	if elapsed <= 0 || cur <= prev {
		return 0
	}
	pct := float64(cur-prev) / float64(elapsed) * 100
	if !irix && ncpu > 1 {
		pct /= float64(ncpu)
	}
	return pct
}

// FormatCPUTime formats d as HH:MM:SS (hours may exceed two digits).
func FormatCPUTime(d time.Duration) string {
	s := int64(d / time.Second)
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

// FormatTimePlus formats d as M:SS.hh like top's TIME+ column.
func FormatTimePlus(d time.Duration) string {
	cs := int64(d / (10 * time.Millisecond))
	return fmt.Sprintf("%d:%02d.%02d", cs/6000, cs/100%60, cs%100)
}

// FormatStart formats a start time: HH:MM today, "MonDD" this year,
// otherwise the year.
func FormatStart(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t, now = t.Local(), now.Local()
	switch {
	case t.Year() == now.Year() && t.YearDay() == now.YearDay():
		return t.Format("15:04")
	case now.Sub(t) < 365*24*time.Hour:
		return t.Format("Jan02")
	}
	return t.Format("2006")
}

// FormatSize formats a byte count compactly: 512K, 123M, 1.5G.
func FormatSize(b uint64) string {
	k := b / 1024
	if k < 10000 {
		return fmt.Sprintf("%dK", k)
	}
	if m := k / 1024; m < 10000 {
		return fmt.Sprintf("%dM", m)
	}
	return fmt.Sprintf("%.1fG", float64(b)/(1<<30))
}

// FormatUptime formats a duration like "2 days, 3:04" or "3:04".
func FormatUptime(d time.Duration) string {
	m := int(d / time.Minute)
	days, h, mm := m/1440, m/60%24, m%60
	switch days {
	case 0:
		return fmt.Sprintf("%d:%02d", h, mm)
	case 1:
		return fmt.Sprintf("1 day, %d:%02d", h, mm)
	}
	return fmt.Sprintf("%d days, %d:%02d", days, h, mm)
}

// FormatTable aligns rows into columns separated by one space. Columns with
// right[i] set are right-aligned. Trailing padding is omitted.
func FormatTable(headers []string, rows [][]string, right []bool, noHeader bool) string {
	n := len(headers)
	widths := make([]int, n)
	all := rows
	if !noHeader {
		all = append([][]string{headers}, rows...)
	}
	for _, r := range all {
		for i := 0; i < n && i < len(r); i++ {
			if l := len([]rune(r[i])); l > widths[i] {
				widths[i] = l
			}
		}
	}
	var sb strings.Builder
	for _, r := range all {
		var line strings.Builder
		for i := 0; i < n; i++ {
			cell := ""
			if i < len(r) {
				cell = r[i]
			}
			pad := widths[i] - len([]rune(cell))
			if i > 0 {
				line.WriteByte(' ')
			}
			if i < len(right) && right[i] {
				line.WriteString(strings.Repeat(" ", pad))
				line.WriteString(cell)
			} else {
				line.WriteString(cell)
				if i < n-1 {
					line.WriteString(strings.Repeat(" ", pad))
				}
			}
		}
		sb.WriteString(strings.TrimRight(line.String(), " "))
		sb.WriteByte('\n')
	}
	return sb.String()
}

// SplitList splits a comma- or space-separated list, dropping empties.
func SplitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

// ParsePIDs parses a comma-separated PID list.
func ParsePIDs(s string) ([]uint32, error) {
	var out []uint32
	for _, f := range SplitList(s) {
		n, err := strconv.ParseUint(f, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid process id: %q", f)
		}
		out = append(out, uint32(n))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty process id list")
	}
	return out, nil
}

// MatchWild reports whether name matches the wildcard pattern, ignoring case
// and an optional ".exe" suffix on the name.
func MatchWild(pattern, name string) bool {
	pattern, name = strings.ToLower(pattern), strings.ToLower(name)
	if ok, _ := path.Match(pattern, name); ok {
		return true
	}
	if t := strings.TrimSuffix(name, ".exe"); t != name {
		ok, _ := path.Match(pattern, t)
		return ok
	}
	return false
}

// Filter selects processes. Selections are ORed (like procps); an empty
// filter matches everything.
type Filter struct {
	PIDs  map[uint32]bool
	Users []string
	Names []string
}

// AddPIDs adds PIDs to the filter.
func (f *Filter) AddPIDs(pids []uint32) {
	if f.PIDs == nil {
		f.PIDs = map[uint32]bool{}
	}
	for _, p := range pids {
		f.PIDs[p] = true
	}
}

// Active reports whether any selection is set.
func (f *Filter) Active() bool {
	return len(f.PIDs) > 0 || len(f.Users) > 0 || len(f.Names) > 0
}

// Match reports whether p is selected.
func (f *Filter) Match(p *Info) bool {
	if !f.Active() {
		return true
	}
	if f.PIDs[p.PID] {
		return true
	}
	if p.User != "" {
		for _, u := range f.Users {
			if i := strings.LastIndexByte(u, '\\'); i >= 0 {
				u = u[i+1:]
			}
			if MatchWild(u, p.User) {
				return true
			}
		}
	}
	for _, n := range f.Names {
		if MatchWild(n, p.Name) {
			return true
		}
	}
	return false
}

// Apply returns the processes selected by f.
func (f *Filter) Apply(list []Info) []Info {
	if !f.Active() {
		return list
	}
	out := make([]Info, 0, len(list))
	for i := range list {
		if f.Match(&list[i]) {
			out = append(out, list[i])
		}
	}
	return out
}

// SortKey is one sort criterion.
type SortKey struct {
	Field string // canonical: pid ppid user name cmd cpu pcpu rss vsz threads start
	Desc  bool
}

var sortAliases = map[string]string{
	"pid": "pid", "ppid": "ppid", "user": "user", "name": "name", "comm": "name",
	"cmd": "cmd", "args": "cmd", "path": "cmd",
	"cpu": "cpu", "time": "cpu", "cputime": "cpu",
	"pcpu": "pcpu", "%cpu": "pcpu",
	"rss": "rss", "mem": "rss", "pmem": "rss", "%mem": "rss", "res": "rss",
	"vsz": "vsz", "size": "vsz",
	"threads": "threads", "nlwp": "threads", "thr": "threads",
	"start": "start", "stime": "start",
}

// CanonicalField maps a field name or alias to its canonical name.
func CanonicalField(s string) (string, bool) {
	f, ok := sortAliases[strings.ToLower(s)]
	return f, ok
}

// ParseSort parses a list such as "-cpu,pid". A leading "-" means
// descending, a leading "+" ascending (the default).
func ParseSort(spec string) ([]SortKey, error) {
	var keys []SortKey
	for _, f := range SplitList(spec) {
		desc := false
		switch f[0] {
		case '-':
			desc, f = true, f[1:]
		case '+':
			f = f[1:]
		}
		c, ok := CanonicalField(f)
		if !ok {
			return nil, fmt.Errorf("unknown sort key: %q", f)
		}
		keys = append(keys, SortKey{c, desc})
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("empty sort specification")
	}
	return keys, nil
}

func cmpInt[T ~int64 | ~uint64 | ~uint32 | ~float64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func cmpField(a, b *Info, f string) int {
	switch f {
	case "pid":
		return cmpInt(a.PID, b.PID)
	case "ppid":
		return cmpInt(a.PPID, b.PPID)
	case "user":
		return strings.Compare(strings.ToLower(a.User), strings.ToLower(b.User))
	case "name":
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	case "cmd":
		return strings.Compare(strings.ToLower(a.Cmd()), strings.ToLower(b.Cmd()))
	case "cpu":
		return cmpInt(int64(a.CPUTime), int64(b.CPUTime))
	case "pcpu":
		return cmpInt(a.CPUPct, b.CPUPct)
	case "rss":
		return cmpInt(a.WorkingSet, b.WorkingSet)
	case "vsz":
		return cmpInt(a.Private, b.Private)
	case "threads":
		return cmpInt(a.Threads, b.Threads)
	case "start":
		return cmpInt(a.Start.UnixNano(), b.Start.UnixNano())
	}
	return 0
}

// Sort orders list by keys; ties are broken by ascending PID.
func Sort(list []Info, keys []SortKey) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := &list[i], &list[j]
		for _, k := range keys {
			c := cmpField(a, b, k.Field)
			if k.Desc {
				c = -c
			}
			if c != 0 {
				return c < 0
			}
		}
		return a.PID < b.PID
	})
}
