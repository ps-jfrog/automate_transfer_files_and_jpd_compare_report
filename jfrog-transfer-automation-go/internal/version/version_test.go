package version

import (
	"runtime"
	"strings"
	"testing"
)

func TestStringDefaults(t *testing.T) {
	got := String()
	want := "jfrog-transfer-automation dev (commit none, built unknown, " + runtime.Version() + ", " + runtime.GOOS + "/" + runtime.GOARCH + ")"
	if got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestStringUsesInjectedValues(t *testing.T) {
	oldV, oldC, oldD := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = oldV, oldC, oldD })
	Version, Commit, Date = "v1.2.3", "abc1234", "2026-12-11T00:00:00Z"

	got := String()
	for _, part := range []string{"v1.2.3", "commit abc1234", "built 2026-12-11T00:00:00Z", runtime.GOOS + "/" + runtime.GOARCH} {
		if !strings.Contains(got, part) {
			t.Errorf("String() = %q, missing %q", got, part)
		}
	}
}
