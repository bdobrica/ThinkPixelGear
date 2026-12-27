//go:build !unix && !windows

package main

import "os/exec"

func isolateInterrupts(*exec.Cmd) {}
