//go:build windows

package transfer

import (
	"os"
	"syscall"
)

// On Windows the lock is an exclusive-share-mode handle: while one process has
// the file open with dwShareMode=0, any other open fails with a sharing
// violation. That is the same effect as portalocker's non-blocking lock and
// needs no third-party package.
func tryLockFile(path string) (*os.File, bool) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, false
	}
	h, err := syscall.CreateFile(p,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, // no sharing
		nil,
		syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0)
	if err != nil {
		return nil, false
	}
	return os.NewFile(uintptr(h), path), true
}

func unlockFile(f *os.File) error { return nil } // closing the handle releases it
