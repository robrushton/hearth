//go:build !windows

package main

import "os/exec"

const isWindows = false

func stopWithUs(cmd *exec.Cmd) {} // Unix: LiveKit is stopped by the signal handler in main

func noConsoleFreeze() {} // only Windows consoles pause a program for a selection
