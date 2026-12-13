package repolist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadFromFileSkipsBlanksAndComments(t *testing.T) {
	p := filepath.Join(t.TempDir(), "repos.txt")
	os.WriteFile(p, []byte("# header\r\nrepo-a\r\n\r\n  repo-b  \n#repo-c\n"), 0o644)
	got, err := Load(p, nil)
	if err != nil || strings.Join(got, ",") != "repo-a,repo-b" {
		t.Fatalf("got %v err %v", got, err)
	}
}

func TestLoadInlineWinsOverFile(t *testing.T) {
	got, err := Load("/does/not/exist", []string{" a ", "", "b"})
	if err != nil || strings.Join(got, ",") != "a,b" {
		t.Fatalf("got %v err %v", got, err)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.txt"), nil); err == nil || !strings.Contains(err.Error(), "Repo list not found") {
		t.Fatalf("missing file: %v", err)
	}
	p := filepath.Join(t.TempDir(), "empty.txt")
	os.WriteFile(p, []byte("# only comments\n\n"), 0o644)
	if _, err := Load(p, nil); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty file: %v", err)
	}
}
