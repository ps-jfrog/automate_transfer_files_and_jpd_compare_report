// Package version carries build metadata injected with -ldflags at release time.
package version

import (
	"fmt"
	"runtime"
)

// These are overridden at build time:
//
//	-ldflags "-X .../internal/version.Version=v1.2.3 -X .../internal/version.Commit=abc123 -X .../internal/version.Date=2026-12-11T00:00:00Z"
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// String returns a one-line human readable description.
func String() string {
	return fmt.Sprintf("jfrog-transfer-automation %s (commit %s, built %s, %s, %s/%s)",
		Version, Commit, Date, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}
