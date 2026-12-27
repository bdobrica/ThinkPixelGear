//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package main

import "os"

func checkHistoryDirectory(string, bool) error      { return errHistoryPlatform }
func openHistoryFile(string, int) (*os.File, error) { return nil, errHistoryPlatform }
func lockHistory(string) (*os.File, error)          { return nil, errHistoryPlatform }
