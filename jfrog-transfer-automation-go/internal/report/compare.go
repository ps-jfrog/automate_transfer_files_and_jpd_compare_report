// Package report builds the source/target comparison reports. It is a port of
// the Python report/generator.py and report/compare_adapter.py.
package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/jfrog"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/repolist"
)

// RepoComparison is one row of the detailed comparison.
type RepoComparison struct {
	RepoKey            string
	SourceRepoType     string
	SourcePackageType  string
	SourceFilesCount   int64
	TargetFilesCount   int64
	SourceSpaceBytes   int64
	TargetSpaceBytes   int64
	SpaceDifference    int64
	TransferPercentage float64
}

func parseFloat(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// ConvertUsedSpaceToBytes converts strings such as "1.5 GB" to bytes. The
// unit check order (MB, GB, TB, bytes, KB, plain number) is the Python one.
// Unparsable input yields 0 (Python raised ValueError for a malformed value
// that carried a unit suffix; the Go port is lenient there).
func ConvertUsedSpaceToBytes(s string) int64 {
	if s == "" || s == "N/A" {
		return 0
	}
	conv := func(unit string, mult float64) int64 {
		f, ok := parseFloat(strings.ReplaceAll(s, unit, ""))
		if !ok {
			return 0
		}
		return int64(f * mult)
	}
	switch {
	case strings.Contains(s, "MB"):
		f, ok := parseFloat(strings.ReplaceAll(s, " MB", ""))
		if !ok {
			return 0
		}
		return int64(f * 1024 * 1024)
	case strings.Contains(s, "GB"):
		f, ok := parseFloat(strings.ReplaceAll(s, " GB", ""))
		if !ok {
			return 0
		}
		return int64(f * 1024 * 1024 * 1024)
	case strings.Contains(s, "TB"):
		f, ok := parseFloat(strings.ReplaceAll(s, " TB", ""))
		if !ok {
			return 0
		}
		return int64(f * 1024 * 1024 * 1024 * 1024)
	case strings.Contains(s, "bytes"):
		return conv(" bytes", 1)
	case strings.Contains(s, "KB"):
		return conv(" KB", 1024)
	default:
		f, ok := parseFloat(s)
		if !ok {
			return 0
		}
		return int64(f)
	}
}

// RepoDetail pairs the source and target summary entries of one repo.
type RepoDetail struct {
	RepoKey string
	Source  map[string]any
	Target  map[string]any
}

func summaryByKey(data map[string]any) (map[string]map[string]any, error) {
	out := map[string]map[string]any{}
	list, _ := data["repositoriesSummaryList"].([]any)
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("unexpected entry in repositoriesSummaryList")
		}
		k, ok := m["repoKey"].(string)
		if !ok {
			return nil, fmt.Errorf("'repoKey' missing in repositoriesSummaryList entry")
		}
		out[k] = m
	}
	return out, nil
}

// ExtractRepoDetails pairs summary entries for the requested keys; keys found
// on neither side are skipped.
func ExtractRepoDetails(repoKeys []string, source, target map[string]any) ([]RepoDetail, error) {
	sd, err := summaryByKey(source)
	if err != nil {
		return nil, err
	}
	td, err := summaryByKey(target)
	if err != nil {
		return nil, err
	}
	var out []RepoDetail
	for _, k := range repoKeys {
		s, t := sd[k], td[k]
		if s != nil || t != nil {
			out = append(out, RepoDetail{RepoKey: k, Source: s, Target: t})
		}
	}
	return out, nil
}

// toInt64 converts a decoded JSON number (json.Number, float64, int...) or
// numeric string to int64, truncating fractions like Python int().
func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
		if f, err := n.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f), true
		}
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) {
			return int64(n), true
		}
	case int:
		return int64(n), true
	case int64:
		return n, true
	case string:
		if i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64); err == nil {
			return i, true
		}
	}
	return 0, false
}

// pyStr mimics Python str() for scalar JSON values.
func pyStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	default:
		return fmt.Sprint(x)
	}
}

// GetSpaceBytes returns the repo's used space in bytes.
func GetSpaceBytes(repo map[string]any, sourceHasBytes bool) int64 {
	if len(repo) == 0 {
		return 0
	}
	if v, ok := repo["usedSpaceInBytes"]; ok && sourceHasBytes {
		n, _ := toInt64(v)
		return n
	}
	if v, ok := repo["usedSpace"]; ok {
		return ConvertUsedSpaceToBytes(pyStr(v))
	}
	return 0
}

// ExecuteAQLQuerySimple runs an AQL query via `jf rt curl` and returns
// (item count, total size). Any failure yields (0, 0).
func ExecuteAQLQuerySimple(cli *jfrog.CLI, serverID, aql string) (int64, int64) {
	args := []string{"rt", "curl", "-s", "-XPOST", "/api/search/aql",
		"-H", "Content-Type: text/plain", "-d", aql, "-L", "--server-id", serverID}
	res, err := cli.Run(args, jfrog.RunOptions{})
	if err != nil || res.ReturnCode != 0 {
		return 0, 0
	}
	var data struct {
		Results []map[string]any `json:"results"`
	}
	dec := json.NewDecoder(strings.NewReader(res.Stdout))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return 0, 0
	}
	var total int64
	for _, it := range data.Results {
		if s, ok := it["size"]; ok {
			n, _ := toInt64(s)
			total += n
		}
	}
	return int64(len(data.Results)), total
}

// DockerUploadsAQL is the exclusion query for Docker repositories.
func DockerUploadsAQL(repoKey string) string {
	return `items.find(
        { "repo": "` + repoKey + `",
             "$or": [
                {"name": {"$match": "repository.catalog"}},
                {"path": {"$match": ".jfrog"}},
                {"path": {"$match": "*_uploads"}}
            ]
        }
    )`
}

// DotFoldersAQL is the exclusion query for non-Docker repositories.
func DotFoldersAQL(repoKey string) string {
	return `items.find(
        {
            "repo": "` + repoKey + `",
            "$and": [
                {"path": {"$match": ".*"}},
                {"path": {"$ne": "."}}
            ]
        }
    )`
}

func readJSONFile(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

func asInt(v any) int64 {
	n, _ := toInt64(v)
	return n
}

func strOr(m map[string]any, key, def string) string {
	if v, ok := m[key]; ok {
		return pyStr(v)
	}
	return def
}

// CompareRepositories compares the repos listed in reposFile between the two
// storageinfo documents, sorted by space difference descending (stable).
func CompareRepositories(sourceStoragePath, targetStoragePath, reposFile, sourceServerID, targetServerID string,
	cli *jfrog.CLI, enableAQL bool) ([]RepoComparison, error) {
	sourceData, err := readJSONFile(sourceStoragePath)
	if err != nil {
		return nil, err
	}
	targetData, err := readJSONFile(targetStoragePath)
	if err != nil {
		return nil, err
	}
	keys, err := repolist.Load(reposFile, nil)
	if err != nil {
		return nil, err
	}
	details, err := ExtractRepoDetails(keys, sourceData, targetData)
	if err != nil {
		return nil, err
	}
	sourceHasBytes := false
	for _, d := range details {
		if d.Source != nil {
			if _, ok := d.Source["usedSpaceInBytes"]; ok {
				sourceHasBytes = true
				break
			}
		}
	}
	var comps []RepoComparison
	for _, d := range details {
		src, tgt := d.Source, d.Target
		if src == nil {
			src = map[string]any{}
		}
		if tgt == nil {
			tgt = map[string]any{}
		}
		c := RepoComparison{
			RepoKey:           d.RepoKey,
			SourceRepoType:    strOr(src, "repoType", "N/A"),
			SourcePackageType: strOr(src, "packageType", "N/A"),
			SourceFilesCount:  asInt(src["filesCount"]),
			TargetFilesCount:  asInt(tgt["filesCount"]),
			SourceSpaceBytes:  GetSpaceBytes(src, sourceHasBytes),
			TargetSpaceBytes:  GetSpaceBytes(tgt, sourceHasBytes),
		}
		if enableAQL {
			q := DotFoldersAQL
			if c.SourcePackageType == "Docker" {
				q = DockerUploadsAQL
			}
			sc, ss := ExecuteAQLQuerySimple(cli, sourceServerID, q(d.RepoKey))
			tc, ts := ExecuteAQLQuerySimple(cli, targetServerID, q(d.RepoKey))
			c.SourceFilesCount -= sc
			c.TargetFilesCount -= tc
			c.SourceSpaceBytes -= ss
			c.TargetSpaceBytes -= ts
		}
		c.SpaceDifference = c.SourceSpaceBytes - c.TargetSpaceBytes
		if c.SourceSpaceBytes != 0 {
			c.TransferPercentage = float64(c.SpaceDifference) / float64(c.SourceSpaceBytes) * 100
		}
		comps = append(comps, c)
	}
	sort.SliceStable(comps, func(i, j int) bool { return comps[i].SpaceDifference > comps[j].SpaceDifference })
	return comps, nil
}

// FormatDetailedComparisonReport renders the tabular report (no trailing newline).
func FormatDetailedComparisonReport(comps []RepoComparison) string {
	lines := []string{
		fmt.Sprintf("%-64s %-15s %-15s %-15s %-15s %-20s %-20s %-25s %-20s",
			"Repo Key", "Source repoType", "Source packageType", "Source filesCount",
			"Target filesCount", "Used Space (Source)", "Used Space (Target)",
			"SpaceInBytes Difference", "Remaining Transfer %"),
		strings.Repeat("=", 220),
	}
	var withDiff, withBoth, withNeg []string
	for _, c := range comps {
		if c.SpaceDifference > 0 {
			withDiff = append(withDiff, c.RepoKey)
			if c.SourceFilesCount-c.TargetFilesCount > 0 {
				withBoth = append(withBoth, c.RepoKey)
			}
		} else if c.SpaceDifference < 0 {
			withNeg = append(withNeg, c.RepoKey)
		}
		lines = append(lines, fmt.Sprintf("%-64s %-25s %-15s %-15d %-15d %-20d %-20d %-25d %-20.2f",
			c.RepoKey, c.SourceRepoType, c.SourcePackageType, c.SourceFilesCount, c.TargetFilesCount,
			c.SourceSpaceBytes, c.TargetSpaceBytes, c.SpaceDifference, c.TransferPercentage))
	}
	join := func(l []string) string {
		s := append([]string(nil), l...)
		sort.Strings(s)
		return strings.Join(s, ";")
	}
	lines = append(lines,
		"",
		fmt.Sprintf("Repos with space difference > 0 (%d repos):", len(withDiff)),
		join(withDiff),
		"",
		fmt.Sprintf("Repos with both space and file count differences > 0 (%d repos):", len(withBoth)),
		join(withBoth),
		"",
		fmt.Sprintf("Repos with space difference < 0 (%d repos):", len(withNeg)),
		join(withNeg),
	)
	return strings.Join(lines, "\n")
}

// GenerateDetailedComparisonReport writes the tabular report to outputPath.
func GenerateDetailedComparisonReport(comps []RepoComparison, outputPath string) error {
	return os.WriteFile(outputPath, []byte(FormatDetailedComparisonReport(comps)), 0o644)
}
