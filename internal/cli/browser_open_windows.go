//go:build windows

package cli

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// The window station calls of user32, which golang.org/x/sys/windows does not
// wrap.
var (
	user32                        = windows.NewLazySystemDLL("user32.dll")
	procGetProcessWindowStation   = user32.NewProc("GetProcessWindowStation")
	procGetUserObjectInformationW = user32.NewProc("GetUserObjectInformationW")
)

const (
	uoiFlags   = 1      // UOI_FLAGS
	wsfVisible = 0x0001 // WSF_VISIBLE
)

// userObjectFlags is USEROBJECTFLAGS.
type userObjectFlags struct {
	inherit  int32
	reserved int32
	flags    uint32
}

// windowsSession returns the session of this process and whether its window
// station is visible (browser_open.go).
func windowsSession() (uint32, bool, error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return 0, false, err
	}
	// Call panics on a procedure that cannot be found (a Windows without
	// user32): that is no desktop.
	for _, proc := range []*windows.LazyProc{procGetProcessWindowStation, procGetUserObjectInformationW} {
		if err := proc.Find(); err != nil {
			return session, false, err
		}
	}
	// The handle of the process's window station is not closed.
	station, _, err := procGetProcessWindowStation.Call()
	if station == 0 {
		return session, false, err
	}
	var f userObjectFlags
	var needed uint32
	ok, _, err := procGetUserObjectInformationW.Call(station, uoiFlags,
		uintptr(unsafe.Pointer(&f)), unsafe.Sizeof(f), uintptr(unsafe.Pointer(&needed)))
	if ok == 0 {
		return session, false, err
	}
	return session, f.flags&wsfVisible != 0, nil
}
