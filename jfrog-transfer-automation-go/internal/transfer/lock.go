// Package transfer drives `jf rt transfer-files`: pre-flight checks, the
// single_command and per_repo modes, isolated CLI homes, stuck detection and
// log demultiplexing.
package transfer

import (
	"os"
	"path/filepath"
)

// RunLock is a non-blocking exclusive lock on a file (the run lock at
// <output_dir>/.lock) that prevents overlapping runs across processes.
type RunLock struct {
	Path string
	f    *os.File
}

// NewRunLock returns an unlocked RunLock for path.
func NewRunLock(path string) *RunLock { return &RunLock{Path: path} }

// Acquire tries to take the lock without waiting. It reports false when
// another process holds it.
func (l *RunLock) Acquire() bool {
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o755); err != nil {
		return false
	}
	f, ok := tryLockFile(l.Path)
	if !ok {
		return false
	}
	l.f = f
	return true
}

// Release drops the lock and removes the lock file (best effort).
func (l *RunLock) Release() {
	if l.f == nil {
		return
	}
	_ = unlockFile(l.f)
	_ = l.f.Close()
	l.f = nil
	_ = os.Remove(l.Path)
}
