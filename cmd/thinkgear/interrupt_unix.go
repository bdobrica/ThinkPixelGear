//go:build unix

package main

import (
	"os/exec"
	"syscall"
)

func isolateInterrupts(cmd *exec.Cmd) {
	// The launcher handles terminal Ctrl+C through turn/interrupt.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
