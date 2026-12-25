// id - print real and effective user and group IDs (GNU coreutils style,
// Windows mapping).
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const usage = `Usage: id [OPTION]... [USER]...
Print user and group information for each specified USER,
or (when USER omitted) for the current process.

  -a             ignore, for compatibility with other versions
  -Z, --context  print only the security context (not supported)
  -g, --group    print only the effective group ID
  -G, --groups   print all group IDs
  -n, --name     print a name instead of a number, for -u,-g,-G
  -r, --real     print the real ID instead of the effective ID, with -u,-g,-G
                 (accepted; Windows has a single token user)
  -u, --user     print only the effective user ID
  -z, --zero     delimit entries with NUL characters, not whitespace;
                 not permitted in default format
      --help     display this help and exit
      --version  output version information and exit

Without any OPTION, print some useful set of identified information.

Windows mapping: an ID is the relative identifier (RID), the last component
of the account's SID (e.g. 1001 for S-1-5-21-...-1001, 544 for
BUILTIN\Administrators, 0 for Everyone), so different SIDs can share an ID.
Names are account names without the domain. For the current process the
user, primary group and groups come from the process token; only enabled
groups are listed (deny-only groups of a non-elevated token, the logon
session SID and the integrity label are left out). For another USER the
groups are the local groups it belongs to (NetUserGetLocalGroups, including
indirect membership) and the primary group is the domain's "None"/"Domain
Users" group (RID 513).
`

// account is one user or group.
type account struct {
	sid  string // string SID, used to remove duplicates
	id   uint32 // RID
	name string // "" if the SID has no name
}

func (a account) String() string {
	if a.name == "" {
		return strconv.FormatUint(uint64(a.id), 10)
	}
	return fmt.Sprintf("%d(%s)", a.id, a.name)
}

type identity struct {
	user, group account
	groups      []account // supplementary groups, primary group excluded
}

// rid returns the last sub-authority of a string SID.
func rid(sid string) uint32 {
	i := strings.LastIndexByte(sid, '-')
	n, err := strconv.ParseUint(sid[i+1:], 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

func fromSID(s *syscall.SID) account {
	str, err := s.String()
	if err != nil {
		return account{}
	}
	a := account{sid: str, id: rid(str)}
	if name, _, _, err := s.LookupAccount(""); err == nil {
		a.name = name
	}
	return a
}

// dedupe drops groups equal to the primary group or repeated (by SID).
func dedupe(primary account, groups []account) []account {
	seen := map[string]bool{primary.sid: true}
	var out []account
	for _, g := range groups {
		if seen[g.sid] {
			continue
		}
		seen[g.sid] = true
		out = append(out, g)
	}
	return out
}

const (
	seGroupEnabled   = 0x00000004
	seGroupIntegrity = 0x00000020
	seGroupLogonID   = 0xC0000000
)

// tokenGroups mirrors TOKEN_GROUPS.
type tokenGroups struct {
	GroupCount uint32
	Groups     [1]syscall.SIDAndAttributes
}

func current() (identity, error) {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return identity{}, err
	}
	defer tok.Close()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return identity{}, err
	}
	pg, err := tok.GetTokenPrimaryGroup()
	if err != nil {
		return identity{}, err
	}
	id := identity{user: fromSID(tu.User.Sid), group: fromSID(pg.PrimaryGroup)}

	var n uint32
	syscall.GetTokenInformation(tok, syscall.TokenGroups, nil, 0, &n)
	if n == 0 {
		return id, nil
	}
	buf := make([]byte, n)
	if err := syscall.GetTokenInformation(tok, syscall.TokenGroups, &buf[0], n, &n); err != nil {
		return id, nil
	}
	tg := (*tokenGroups)(unsafe.Pointer(&buf[0]))
	var groups []account
	for _, g := range unsafe.Slice(&tg.Groups[0], tg.GroupCount) {
		if g.Attributes&seGroupEnabled == 0 || g.Attributes&seGroupLogonID == seGroupLogonID || g.Attributes&seGroupIntegrity != 0 {
			continue
		}
		groups = append(groups, fromSID(g.Sid))
	}
	id.groups = dedupe(id.group, groups)
	return id, nil
}

var (
	netapi32                  = syscall.NewLazyDLL("netapi32.dll")
	procNetUserGetLocalGroups = netapi32.NewProc("NetUserGetLocalGroups")
)

// localGroups returns the names of the local groups user belongs to.
func localGroups(user string) []string {
	u, err := syscall.UTF16PtrFromString(user)
	if err != nil {
		return nil
	}
	var buf *byte
	var read, total uint32
	const lgIncludeIndirect = 1
	r, _, _ := procNetUserGetLocalGroups.Call(0, uintptr(unsafe.Pointer(u)), 0, lgIncludeIndirect,
		uintptr(unsafe.Pointer(&buf)), 0xFFFFFFFF, uintptr(unsafe.Pointer(&read)), uintptr(unsafe.Pointer(&total)))
	if buf != nil {
		defer syscall.NetApiBufferFree(buf)
	}
	if r != 0 || buf == nil {
		return nil
	}
	var out []string
	for _, p := range unsafe.Slice((**uint16)(unsafe.Pointer(buf)), read) {
		out = append(out, syscall.UTF16ToString(unsafe.Slice(p, 256)))
	}
	return out
}

func sidAccount(sidStr string) account {
	s, err := syscall.StringToSid(sidStr)
	if err != nil {
		return account{sid: sidStr, id: rid(sidStr)}
	}
	return fromSID(s)
}

// lookup resolves a USER operand. ok is false if no such user exists.
func lookup(name string, self identity) (identity, bool) {
	sid, _, typ, err := syscall.LookupSID("", name)
	if err != nil || typ != syscall.SidTypeUser {
		return identity{}, false
	}
	sidStr, err := sid.String()
	if err != nil {
		return identity{}, false
	}
	if strings.EqualFold(sidStr, self.user.sid) {
		return self, true
	}
	id := identity{user: fromSID(sid)}
	id.group = sidAccount(sidStr[:strings.LastIndexByte(sidStr, '-')] + "-513")
	var groups []account
	for _, g := range localGroups(name) {
		if gs, _, _, err := syscall.LookupSID("", g); err == nil {
			groups = append(groups, fromSID(gs))
		}
	}
	id.groups = dedupe(id.group, groups)
	return id, true
}

type options struct {
	only       byte // 0, 'u', 'g' or 'G'
	name, zero bool
}

// format renders id for o; the result includes the terminator.
func format(id identity, o options) string {
	term := "\n"
	delim := " "
	if o.zero {
		term, delim = "\x00", "\x00"
	}
	pick := func(a account) string {
		if o.name && a.name != "" {
			return a.name
		}
		return strconv.FormatUint(uint64(a.id), 10)
	}
	switch o.only {
	case 'u':
		return pick(id.user) + term
	case 'g':
		return pick(id.group) + term
	case 'G':
		items := []string{pick(id.group)}
		for _, g := range id.groups {
			items = append(items, pick(g))
		}
		return strings.Join(items, delim) + term
	}
	items := []string{id.group.String()}
	for _, g := range id.groups {
		items = append(items, g.String())
	}
	return fmt.Sprintf("uid=%s gid=%s groups=%s\n", id.user, id.group, strings.Join(items, ","))
}

func main() {
	var o options
	var users []string
	setOnly := func(c byte) {
		if o.only != 0 && o.only != c {
			fail("cannot print \"only\" of more than one choice")
		}
		o.only = c
	}
	context := false
	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			users = append(users, args...)
			args = nil
		case strings.HasPrefix(arg, "--"):
			switch arg[2:] {
			case "user":
				setOnly('u')
			case "group":
				setOnly('g')
			case "groups":
				setOnly('G')
			case "name":
				o.name = true
			case "real":
			case "zero":
				o.zero = true
			case "context":
				context = true
			case "help":
				fmt.Print(usage)
				return
			case "version":
				fmt.Println("id (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		case strings.HasPrefix(arg, "-") && arg != "-":
			for i := 1; i < len(arg); i++ {
				switch c := arg[i]; c {
				case 'u', 'g', 'G':
					setOnly(c)
				case 'n':
					o.name = true
				case 'r', 'a':
				case 'z':
					o.zero = true
				case 'Z':
					context = true
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		default:
			users = append(users, arg)
		}
	}
	if context {
		fail("--context (-Z) works only on an SELinux-enabled kernel")
	}
	if o.only == 0 && o.name {
		fail("cannot print only names or real IDs in default format")
	}
	if o.only == 0 && o.zero {
		fail("option --zero not permitted in default format")
	}

	self, err := current()
	if err != nil {
		fmt.Fprintf(os.Stderr, "id: cannot read the process token: %v\n", err)
		os.Exit(1)
	}
	if len(users) == 0 {
		fmt.Print(format(self, o))
		return
	}
	status := 0
	for _, u := range users {
		id, ok := lookup(u, self)
		if !ok {
			fmt.Fprintf(os.Stderr, "id: '%s': no such user\n", u)
			status = 1
			continue
		}
		fmt.Print(format(id, o))
	}
	os.Exit(status)
}

func fail(msg string) {
	fmt.Fprintf(os.Stderr, "id: %s\n", msg)
	os.Exit(1)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "id: %s\nTry 'id --help' for more information.\n", msg)
	os.Exit(1)
}
