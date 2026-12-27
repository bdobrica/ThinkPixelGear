//go:build !unix

package main

import "os"

const evidenceReadFlags = os.O_RDONLY
