//go:build linux

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func acquirePrivacyGuard(path string) (*os.File, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, errors.New("could not create private lock state")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return nil, errors.New("private lock state must be an owner-only directory")
	}
	fd, err := syscall.Open(path+".guard", syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, errors.New("could not open the private lock guard")
	}
	f := os.NewFile(uintptr(fd), path+".guard")
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		f.Close()
		return nil, errors.New("the private lock guard must be an owner-only regular file")
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another private session is active for this checkout")
	}
	return f, nil
}

func setPrivacyLock(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		info, checkErr := os.Lstat(path)
		if checkErr == nil && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && info.Size() == 0 &&
			info.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid()) {
			return nil
		}
	}
	if err != nil {
		return errors.New("could not set the private lock")
	}
	if err := f.Close(); err != nil {
		return errors.New("could not close the private lock")
	}
	return syncPrivacyState(path)
}

func clearPrivacyLock(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("could not clear the private lock")
	}
	if err := syncPrivacyState(path); err != nil {
		// If clearance was interrupted, require recovery on the next launch.
		_ = setPrivacyLock(path)
		return err
	}
	return nil
}

func syncPrivacyState(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return errors.New("could not open private lock state for synchronization")
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return errors.New("could not synchronize private lock state")
	}
	return nil
}
