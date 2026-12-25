// chown - change file owner (GNU coreutils style, Windows owner SID).
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"wintools/internal/fsutil"
)

const usage = `Usage: chown [OPTION]... [OWNER][:GROUP] FILE...
  or:  chown [OPTION]... --show FILE...
Change the owner of each FILE to OWNER.

  -R, --recursive   operate on files and directories recursively
  -v, --verbose     output a diagnostic for every file processed
  -f, --silent, --quiet  suppress most error messages
  -h, --no-dereference   accepted (symlinks are never followed when recursing)
      --show        print the current owner of each FILE and exit
      --help        display this help and exit
      --version     output version information and exit

Windows mapping: OWNER is an account name (user, DOMAIN\user, BUILTIN\Administrators)
or a literal SID (S-1-5-...); it is resolved with LookupAccountName and applied
with SetNamedSecurityInfo (owner information only). Numeric uids are not
supported. GROUP is accepted but ignored (a warning is printed). Setting an
owner other than yourself needs SeRestorePrivilege (administrator); this
program tries to enable SeRestorePrivilege and SeTakeOwnershipPrivilege
automatically and reports "Operation not permitted" if that is not enough.
An empty OWNER (":GROUP") changes nothing.
Wildcards in FILE are expanded.
`

const (
	seFileObject          = 1
	ownerSecInfo          = 1
	errorPrivilegeNotHeld = 1314
)

var (
	advapi32                 = syscall.NewLazyDLL("advapi32.dll")
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procSetNamedSecInfo      = advapi32.NewProc("SetNamedSecurityInfoW")
	procGetNamedSecInfo      = advapi32.NewProc("GetNamedSecurityInfoW")
	procOpenProcessToken     = advapi32.NewProc("OpenProcessToken")
	procLookupPrivilegeValue = advapi32.NewProc("LookupPrivilegeValueW")
	procAdjustTokenPrivs     = advapi32.NewProc("AdjustTokenPrivileges")
	procLocalFree            = kernel32.NewProc("LocalFree")
	procGetCurrentProcess    = kernel32.NewProc("GetCurrentProcess")
)

type options struct {
	recursive, verbose, silent bool
}

func main() {
	var o options
	var operands []string
	show := false

	args := os.Args[1:]
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--":
			operands = append(operands, args...)
			args = nil
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			operands = append(operands, arg)
		case strings.HasPrefix(arg, "--"):
			switch arg {
			case "--recursive":
				o.recursive = true
			case "--verbose":
				o.verbose = true
			case "--silent", "--quiet":
				o.silent = true
			case "--no-dereference":
			case "--show":
				show = true
			case "--help":
				fmt.Print(usage)
				return
			case "--version":
				fmt.Println("chown (wintools) 0.1")
				return
			default:
				fatalUsage(fmt.Sprintf("unrecognized option '%s'", arg))
			}
		default:
			for _, c := range arg[1:] {
				switch c {
				case 'R':
					o.recursive = true
				case 'v':
					o.verbose = true
				case 'f':
					o.silent = true
				case 'h':
				default:
					fatalUsage(fmt.Sprintf("invalid option -- '%c'", c))
				}
			}
		}
	}

	var spec string
	if !show {
		if len(operands) == 0 {
			fatalUsage("missing operand")
		}
		spec, operands = operands[0], operands[1:]
	}
	if len(operands) == 0 {
		if show {
			fatalUsage("missing operand")
		}
		fatalUsage(fmt.Sprintf("missing operand after '%s'", spec))
	}

	status := 0
	if show {
		for _, f := range fsutil.ExpandArgs(operands) {
			own, err := getOwner(f)
			if err != nil {
				fmt.Fprintf(os.Stderr, "chown: cannot access '%s': %s\n", f, reason(err))
				status = 1
				continue
			}
			fmt.Printf("%s\t%s\n", own, f)
		}
		os.Exit(status)
	}

	owner, group, _ := strings.Cut(spec, ":")
	if strings.Contains(spec, ":") && group != "" {
		fmt.Fprintf(os.Stderr, "chown: warning: group '%s' ignored (Windows has no primary group semantics here)\n", group)
	}
	if owner == "" {
		os.Exit(0)
	}
	sid, err := resolveSID(owner)
	if err != nil {
		fmt.Fprintf(os.Stderr, "chown: invalid user: '%s'\n", owner)
		os.Exit(1)
	}
	enablePrivilege("SeRestorePrivilege")
	enablePrivilege("SeTakeOwnershipPrivilege")

	for _, f := range fsutil.ExpandArgs(operands) {
		if !process(f, owner, sid, o) {
			status = 1
		}
	}
	os.Exit(status)
}

func fatalUsage(msg string) {
	fmt.Fprintf(os.Stderr, "chown: %s\nTry 'chown --help' for more information.\n", msg)
	os.Exit(1)
}

func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "No such file or directory"
	}
	var en syscall.Errno
	if errors.As(err, &en) && (en == errorPrivilegeNotHeld || en == syscall.ERROR_ACCESS_DENIED) {
		return "Operation not permitted"
	}
	return err.Error()
}

func resolveSID(name string) (*syscall.SID, error) {
	if strings.HasPrefix(strings.ToUpper(name), "S-1-") {
		return syscall.StringToSid(name)
	}
	sid, _, _, err := syscall.LookupSID("", name)
	return sid, err
}

func process(root, ownerName string, sid *syscall.SID, o options) bool {
	if !o.recursive {
		return setOne(root, ownerName, sid, o)
	}
	ok := true
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if !o.silent {
				fmt.Fprintf(os.Stderr, "chown: cannot access '%s': %s\n", p, reason(err))
			}
			ok = false
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 && p != root {
			return nil
		}
		if !setOne(p, ownerName, sid, o) {
			ok = false
		}
		return nil
	})
	return ok
}

func setOne(path, ownerName string, sid *syscall.SID, o options) bool {
	if _, err := os.Lstat(path); err != nil {
		if !o.silent {
			fmt.Fprintf(os.Stderr, "chown: cannot access '%s': %s\n", path, reason(err))
		}
		return false
	}
	cur, _ := getOwner(path)
	if err := setOwner(path, sid); err != nil {
		if !o.silent {
			fmt.Fprintf(os.Stderr, "chown: changing ownership of '%s': %s\n", path, reason(err))
		}
		return false
	}
	if o.verbose {
		now, _ := getOwner(path)
		if now == cur {
			fmt.Printf("ownership of '%s' retained as %s\n", path, now)
		} else {
			fmt.Printf("changed ownership of '%s' from %s to %s\n", path, cur, now)
		}
	}
	return true
}

func setOwner(path string, sid *syscall.SID) error {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r, _, _ := procSetNamedSecInfo.Call(uintptr(unsafe.Pointer(p)), seFileObject, ownerSecInfo,
		uintptr(unsafe.Pointer(sid)), 0, 0, 0)
	if r != 0 {
		return syscall.Errno(r) // returns the Win32 error code directly
	}
	return nil
}

// getOwner returns "DOMAIN\name" (or the SID string if unresolvable).
func getOwner(path string) (string, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var sid *syscall.SID
	var sd uintptr
	r, _, _ := procGetNamedSecInfo.Call(uintptr(unsafe.Pointer(p)), seFileObject, ownerSecInfo,
		uintptr(unsafe.Pointer(&sid)), 0, 0, 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 {
		return "", syscall.Errno(r)
	}
	defer procLocalFree.Call(sd)
	s, _ := sid.String()
	acct, dom, _, err := sid.LookupAccount("")
	if err != nil {
		return s, nil
	}
	if dom != "" {
		return dom + `\` + acct, nil
	}
	return acct, nil
}

func enablePrivilege(name string) {
	cp, _, _ := procGetCurrentProcess.Call()
	var tok syscall.Token
	const tokenAdjust, tokenQuery = 0x20, 0x8
	if r, _, _ := procOpenProcessToken.Call(cp, tokenAdjust|tokenQuery, uintptr(unsafe.Pointer(&tok))); r == 0 {
		return
	}
	defer tok.Close()
	n, _ := syscall.UTF16PtrFromString(name)
	var luid [2]uint32 // LUID: LowPart, HighPart
	if r, _, _ := procLookupPrivilegeValue.Call(0, uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(&luid))); r == 0 {
		return
	}
	// TOKEN_PRIVILEGES{Count=1, LUID, Attributes=SE_PRIVILEGE_ENABLED}
	tp := [4]uint32{1, luid[0], luid[1], 2}
	procAdjustTokenPrivs.Call(uintptr(tok), 0, uintptr(unsafe.Pointer(&tp)), 0, 0, 0)
}
