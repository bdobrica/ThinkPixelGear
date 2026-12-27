package main

import (
	"os/exec"
	"syscall"
)

func isolateInterrupts(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
