// Package repolist loads the list of repository keys to transfer/compare.
package repolist

import (
	"fmt"
	"os"
	"strings"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/config"
)

// Load returns the inline list when non-empty, otherwise the repo keys read
// from path (blank lines and '#' comments ignored).
func Load(path string, inline []string) ([]string, error) {
	if len(inline) > 0 {
		var out []string
		for _, r := range inline {
			if s := strings.TrimSpace(r); s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	}
	p := config.ExpandUser(path)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("Repo list not found: %s", p)
		}
		return nil, err
	}
	var repos []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		repos = append(repos, s)
	}
	if len(repos) == 0 {
		return nil, fmt.Errorf("Repo list is empty after filtering")
	}
	return repos, nil
}
