//go:build linux

package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

func snapshotPrivateCheckout(profile privateProfile, d disclosureCheck) (string, error) {
	const byteLimit = 64 << 20
	const entryLimit = 4096
	root, err := os.OpenRoot(profile.checkout)
	if err != nil {
		return "", errors.New("could not open the checkout snapshot")
	}
	defer root.Close()
	snapshot, err := os.MkdirTemp("", "thinkgear-private-seed-")
	if err != nil {
		return "", errors.New("could not stage the checkout snapshot")
	}
	remaining, entries := int64(byteLimit), entryLimit
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		entries--
		if entries < 0 {
			return errors.New("the private checkout snapshot exceeds 4096 entries")
		}
		relative := filepath.FromSlash(name)
		if entry.Name() == ".git" || entry.Name() == ".codex" ||
			d.protects(filepath.Join(profile.checkout, relative)) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		dest := filepath.Join(snapshot, relative)
		if entry.IsDir() {
			return os.Mkdir(dest, 0700)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		copied, err := copyPrivateSource(root, name, dest, remaining)
		remaining -= copied
		return err
	})
	if err != nil {
		_ = os.RemoveAll(snapshot)
		return "", errors.New("could not build the private checkout snapshot within its size and file limits")
	}
	return snapshot, nil
}

func copyPrivateSource(root *os.Root, name, dest string, limit int64) (int64, error) {
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() > limit {
		return 0, errors.New("source file is unavailable or exceeds the snapshot limit")
	}
	in, err := root.OpenFile(name, evidenceReadFlags, 0)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	after, err := in.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return 0, errors.New("source file changed during the snapshot")
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600|before.Mode().Perm()&0100)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(in, limit+1))
	closeErr := out.Close()
	if n > limit {
		return n, errors.New("the private checkout snapshot exceeds 64 MiB")
	}
	return n, errors.Join(err, closeErr)
}
