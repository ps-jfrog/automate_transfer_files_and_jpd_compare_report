package report

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/config"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/jfrog"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/logx"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/util"
)

// Options mirrors the optional arguments of Python generate_report.
type Options struct {
	DetailedComparison     bool
	ReposFileForComparison string
	EnableAQL              bool
	SourceServerID         string
	TargetServerID         string
	CLI                    *jfrog.CLI
}

// Result holds the paths of the generated files.
type Result struct{ ReportPath, SummaryPath string }

// now is overridable in tests.
var now = time.Now

func repoNames(repos []map[string]any) []string {
	set := map[string]bool{}
	for _, r := range repos {
		if k, _ := r["key"].(string); k != "" {
			set[k] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func setDiff(a, b []string) []string {
	in := map[string]bool{}
	for _, x := range b {
		in[x] = true
	}
	out := []string{}
	for _, x := range a {
		if !in[x] {
			out = append(out, x)
		}
	}
	return out // a is sorted & unique, so out is too
}

// BasicReport renders the basic report text (no trailing newline).
func BasicReport(source, target, missingInTarget, missingInSource []string, errorPrefix string) string {
	lines := []string{"JFrog Transfer Comparison Report", ""}
	if errorPrefix != "" {
		lines = append(lines, errorPrefix, "", "Falling back to basic comparison:", "")
	}
	orNone := func(l []string) []string {
		if len(l) == 0 {
			return []string{"(none)"}
		}
		return l
	}
	lines = append(lines,
		fmt.Sprintf("Source repo count: %d", len(source)),
		fmt.Sprintf("Target repo count: %d", len(target)),
		"",
		"Missing in target:",
	)
	lines = append(lines, orNone(missingInTarget)...)
	lines = append(lines, "", "Missing in source:")
	lines = append(lines, orNone(missingInSource)...)
	return strings.Join(lines, "\n")
}

func writeBasic(path string, s, t, mt, ms []string, prefix string) error {
	return os.WriteFile(path, []byte(BasicReport(s, t, mt, ms, prefix)), 0o644)
}

// Generate writes the storageinfo dumps, summary and comparison report.
func Generate(source, target *jfrog.ArtifactoryClient, outputDir string, repoTypes []string, opts Options) (Result, error) {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return Result{}, err
	}
	tsSuffix := "-" + now().UTC().Format("20060102_150405")

	for _, c := range []struct {
		label  string
		client *jfrog.ArtifactoryClient
	}{{"source", source}, {"target", target}} {
		if err := c.client.CalculateStorage(0); err != nil {
			var he *jfrog.HTTPStatusError
			if errors.As(err, &he) {
				logx.Warnf("Storage calculation failed for %s — report will use "+
					"previously cached storage data. %s", c.label, util.HintScenarioB)
				continue
			}
			return Result{}, err
		}
	}

	sourceRaw, err := source.GetStorageInfoRaw()
	if err != nil {
		return Result{}, err
	}
	targetRaw, err := target.GetStorageInfoRaw()
	if err != nil {
		return Result{}, err
	}
	sourceTree, err := parseJNode(sourceRaw)
	if err != nil {
		return Result{}, fmt.Errorf("invalid JSON in source storage info: %w", err)
	}
	targetTree, err := parseJNode(targetRaw)
	if err != nil {
		return Result{}, fmt.Errorf("invalid JSON in target storage info: %w", err)
	}
	srcRepoList, err := source.GetRepositories(repoTypes)
	if err != nil {
		return Result{}, err
	}
	tgtRepoList, err := target.GetRepositories(repoTypes)
	if err != nil {
		return Result{}, err
	}
	sourceRepos, targetRepos := repoNames(srcRepoList), repoNames(tgtRepoList)

	sourceStoragePath := filepath.Join(outputDir, "source-storageinfo"+tsSuffix+".json")
	targetStoragePath := filepath.Join(outputDir, "target-storageinfo"+tsSuffix+".json")
	if err := os.WriteFile(sourceStoragePath, []byte(pyDumps(sourceTree)), 0o644); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(targetStoragePath, []byte(pyDumps(targetTree)), 0o644); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(filepath.Join(outputDir, "all-local-repo-source"+tsSuffix+".txt"),
		[]byte(strings.Join(sourceRepos, "\n")), 0o644); err != nil {
		return Result{}, err
	}

	missingInTarget := setDiff(sourceRepos, targetRepos)
	missingInSource := setDiff(targetRepos, sourceRepos)

	summaryOf := func(t *jnode) *jnode {
		if t.kind == 'o' {
			if v, ok := t.get("storageSummary"); ok {
				return v
			}
		}
		return jobj()
	}
	summary := jobj()
	summary.set("source_repo_count", jint(len(sourceRepos)))
	summary.set("target_repo_count", jint(len(targetRepos)))
	summary.set("missing_in_target", jarr(missingInTarget))
	summary.set("missing_in_source", jarr(missingInSource))
	summary.set("source_storage", summaryOf(sourceTree))
	summary.set("target_storage", summaryOf(targetTree))
	summaryPath := filepath.Join(outputDir, "comparison-summary.json")
	if err := os.WriteFile(summaryPath, []byte(pyDumps(summary)), 0o644); err != nil {
		return Result{}, err
	}

	reportPath := filepath.Join(outputDir, "comparison"+tsSuffix+".txt")
	res := Result{ReportPath: reportPath, SummaryPath: summaryPath}

	if opts.DetailedComparison && opts.ReposFileForComparison != "" && opts.CLI != nil &&
		opts.SourceServerID != "" && opts.TargetServerID != "" {
		reposFile := config.ExpandUser(opts.ReposFileForComparison)
		if _, statErr := os.Stat(reposFile); statErr != nil {
			return res, writeBasic(reportPath, sourceRepos, targetRepos, missingInTarget, missingInSource,
				"Repos file not found: "+reposFile)
		}
		comps, cerr := CompareRepositories(sourceStoragePath, targetStoragePath, reposFile,
			opts.SourceServerID, opts.TargetServerID, opts.CLI, opts.EnableAQL)
		if cerr == nil {
			cerr = GenerateDetailedComparisonReport(comps, reportPath)
		}
		if cerr != nil {
			return res, writeBasic(reportPath, sourceRepos, targetRepos, missingInTarget, missingInSource,
				"Error during detailed comparison: "+cerr.Error())
		}
		withDiff, withBoth := 0, 0
		for _, c := range comps {
			if c.SpaceDifference > 0 {
				withDiff++
				if c.SourceFilesCount-c.TargetFilesCount > 0 {
					withBoth++
				}
			}
		}
		d := jobj()
		d.set("total_repos_compared", jint(len(comps)))
		d.set("repos_with_space_diff", jint(withDiff))
		d.set("repos_with_both_diff", jint(withBoth))
		summary.set("detailed_comparison", d)
		if err := os.WriteFile(summaryPath, []byte(pyDumps(summary)), 0o644); err != nil {
			return res, err
		}
		return res, nil
	}
	return res, writeBasic(reportPath, sourceRepos, targetRepos, missingInTarget, missingInSource, "")
}
