package transfer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunLockExclusive(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", ".lock")
	a, b := NewRunLock(p), NewRunLock(p)
	if !a.Acquire() {
		t.Fatal("first acquire should succeed")
	}
	if b.Acquire() {
		t.Fatal("second acquire must fail while held")
	}
	a.Release()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("lock file should be removed on release, stat err=%v", err)
	}
	if !b.Acquire() {
		t.Fatal("acquire after release should succeed")
	}
	b.Release()
}
