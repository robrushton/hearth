//go:build windows

package main

import (
	"log"
	"os"
	"os/exec"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const isWindows = true

var (
	jobOnce sync.Once
	job     windows.Handle
)

// stopWithUs puts a child process in a Windows job object that is closed,
// killing the child, when this program exits for any reason (even if it is
// closed from Task Manager), so LiveKit never outlives the server.
func stopWithUs(cmd *exec.Cmd) {
	jobOnce.Do(func() {
		h, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			log.Printf("job object: %v", err)
			return
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
			BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
				LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
			},
		}
		if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			log.Printf("job object: %v", err)
			return
		}
		job = h // left open on purpose: it closes when we exit
	})
	if job == 0 {
		return
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(p)
	_ = windows.AssignProcessToJobObject(job, p)
}

// noConsoleFreeze turns off QuickEdit selection in the server's console window.
// With it on, a click in the window starts a selection and Windows pauses
// everything the program writes there until it is cleared; the server logs
// every API request, so the whole app would hang. Text can still be copied by
// choosing Mark from the window menu.
func noConsoleFreeze() {
	in := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if windows.GetConsoleMode(in, &mode) != nil {
		return // not a console (a service, or input redirected)
	}
	mode &^= windows.ENABLE_QUICK_EDIT_MODE
	mode |= windows.ENABLE_EXTENDED_FLAGS
	_ = windows.SetConsoleMode(in, mode)
}

// waitForExit waits until a process has ended.
func waitForExit(pid int, timeout time.Duration) {
	p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // gone already
	}
	defer windows.CloseHandle(p)
	_, _ = windows.WaitForSingleObject(p, uint32(timeout.Milliseconds()))
}

// diskFree is the free space on dir's drive, or 0 if unknown.
func diskFree(dir string) int64 {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0
	}
	var free uint64
	if windows.GetDiskFreeSpaceEx(p, &free, nil, nil) != nil {
		return 0
	}
	return int64(free)
}
