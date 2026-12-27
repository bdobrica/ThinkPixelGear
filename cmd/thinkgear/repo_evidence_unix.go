//go:build unix

package main

import (
	"os"
	"syscall"
)

// A file replaced by a FIFO between the metadata check and open must not block.
const evidenceReadFlags = os.O_RDONLY | syscall.O_NONBLOCK
