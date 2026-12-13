package cli

import (
	"testing"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/transfer"
)

func transferLock(t *testing.T, path string) func() {
	t.Helper()
	l := transfer.NewRunLock(path)
	if !l.Acquire() {
		t.Fatal("could not take lock for test")
	}
	return l.Release
}
