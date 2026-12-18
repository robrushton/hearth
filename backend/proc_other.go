//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

const isWindows = false

func stopWithUs(cmd *exec.Cmd) {} // Unix: LiveKit is stopped by the signal handler in main

func noConsoleFreeze() {} // only Windows consoles pause a program for a selection

// diskFree is the free space on dir's drive, or 0 if unknown.
func diskFree(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
