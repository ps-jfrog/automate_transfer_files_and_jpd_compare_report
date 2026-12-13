package report

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/jfrog"
)

const td = "testdata"

func TestConvertUsedSpaceToBytesCases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(td, "convert_cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]any
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for in, want := range cases {
		var w int64
		if f, ok := want.(float64); ok {
			w = int64(f)
			if want.(float64) > 1<<53 {
				continue // float64 in this JSON decode cannot hold it exactly
			}
		} // malformed input yields 0
		if got := ConvertUsedSpaceToBytes(in); got != w {
			t.Errorf("Convert(%q) = %d, want %d", in, got, w)
		}
	}
	if got := ConvertUsedSpaceToBytes("999999999 GB"); got != 1073741822926258176 {
		t.Errorf("big: %d", got)
	}
}

func TestBasicReportGolden(t *testing.T) {
	got := BasicReport([]string{"a", "b"}, []string{"b", "c"}, []string{"a"}, []string{"c"}, "")
	want := "JFrog Transfer Comparison Report\n\nSource repo count: 2\nTarget repo count: 2\n\nMissing in target:\na\n\nMissing in source:\nc"
	if got != want {
		t.Errorf("got %q", got)
	}
	got = BasicReport(nil, nil, nil, nil, "Repos file not found: /x")
	want = "JFrog Transfer Comparison Report\n\nRepos file not found: /x\n\nFalling back to basic comparison:\n\n" +
		"Source repo count: 0\nTarget repo count: 0\n\nMissing in target:\n(none)\n\nMissing in source:\n(none)"
	if got != want {
		t.Errorf("got %q", got)
	}
}

func TestDetailedTableGolden(t *testing.T) {
	comps := []RepoComparison{
		{"r1", "LOCAL", "Docker", 10, 5, 2000, 1000, 1000, 50},
		{"r0", "LOCAL", "Generic", 1, 2, 10, 20, -10, 0},
	}
	got := FormatDetailedComparisonReport(comps)
	lines := strings.Split(got, "\n")
	wantHeader := "Repo Key" + strings.Repeat(" ", 56) + " Source repoType Source packageType Source filesCount Target filesCount Used Space (Source)  Used Space (Target)  SpaceInBytes Difference   Remaining Transfer %"
	if lines[0] != wantHeader {
		t.Errorf("header %q", lines[0])
	}
	if lines[1] != strings.Repeat("=", 220) {
		t.Error("rule")
	}
	wantRow := "r1" + strings.Repeat(" ", 62) + " LOCAL" + strings.Repeat(" ", 20) + " Docker" + strings.Repeat(" ", 9) +
		" 10" + strings.Repeat(" ", 13) + " 5" + strings.Repeat(" ", 14) + " 2000" + strings.Repeat(" ", 16) + " 1000" +
		strings.Repeat(" ", 16) + " 1000" + strings.Repeat(" ", 21) + " 50.00" + strings.Repeat(" ", 15)
	if lines[2] != wantRow {
		t.Errorf("row %q\nwant %q", lines[2], wantRow)
	}
	tail := strings.Join(lines[5:], "\n")
	wantTail := "Repos with space difference > 0 (1 repos):\nr1\n\nRepos with both space and file count differences > 0 (1 repos):\nr1\n\nRepos with space difference < 0 (1 repos):\nr0"
	if tail != wantTail {
		t.Errorf("tail %q", tail)
	}
}

// fakeArtifactory serves the fixture files for one side.
func fakeArtifactory(t *testing.T, variant, side string) *jfrog.ArtifactoryClient {
	t.Helper()
	info, _ := os.ReadFile(filepath.Join(td, side+"_storageinfo_"+variant+".json"))
	repos, _ := os.ReadFile(filepath.Join(td, side+"_repos_"+variant+".json"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/artifactory/api/storageinfo/calculate":
			w.Write([]byte(`{"info":"ok"}`))
		case r.URL.Path == "/artifactory/api/storageinfo":
			w.Write(info)
		case r.URL.Path == "/artifactory/api/repositories":
			w.Write(repos)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return jfrog.NewArtifactoryClient(srv.URL, "tok", true, 10, 0)
}

// fakeJF writes a jf stand-in that logs each AQL query (-d value) to logPath
// and answers with canned data.
func fakeJF(t *testing.T, logPath string) *jfrog.CLI {
	t.Helper()
	script := `#!/bin/sh
q=""; sid=""
while [ $# -gt 0 ]; do
  case "$1" in
    -d) q="$2"; shift;;
    --server-id) sid="$2"; shift;;
  esac
  shift
done
printf '%s\n====\n' "$q" >> "` + logPath + `"
if [ "$sid" = "src" ]; then
  printf '{"results": [{"size": 100}, {"size": 50}]}'
else
  printf '{"results": [{"size": 10}]}'
fi
`
	p := filepath.Join(t.TempDir(), "jf")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return jfrog.NewCLI(p)
}

func TestGenerateMatchesGoldenFiles(t *testing.T) {
	now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	defer func() { now = time.Now }()
	abs := func(n string) string { p, _ := filepath.Abs(filepath.Join(td, n)); return p }

	scenarios := []struct {
		name, variant string
		detailed      bool
		reposFile     string
		aql           bool
	}{
		{"strings_basic", "strings", false, "", false},
		{"strings_detailed", "strings", true, abs("repos_to_compare_strings.txt"), false},
		{"bytes_detailed_aql", "bytes", true, abs("repos_to_compare_bytes.txt"), true},
		{"strings_missingfile", "strings", true, "/nonexistent/repos.txt", false},
		{"strings_emptyrepos", "strings", true, abs("repos_empty.txt"), false},
		{"bytes_basic_nodiff", "bytes", false, "", false},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			if sc.aql && runtime.GOOS == "windows" {
				t.Skip("the fake jf used for AQL queries is a POSIX shell script")
			}
			out := t.TempDir()
			logPath := filepath.Join(out, "..", sc.name+"-aql.log")
			cli := fakeJF(t, logPath)
			res, err := Generate(fakeArtifactory(t, sc.variant, "src"), fakeArtifactory(t, sc.variant, "tgt"), out,
				[]string{"local"}, Options{
					DetailedComparison: sc.detailed, ReposFileForComparison: sc.reposFile, EnableAQL: sc.aql,
					SourceServerID: "src", TargetServerID: "tgt", CLI: cli,
				})
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Base(res.ReportPath) != "comparison-20260102_030405.txt" || filepath.Base(res.SummaryPath) != "comparison-summary.json" {
				t.Errorf("paths: %+v", res)
			}
			expDir := filepath.Join(td, "expected", sc.name)
			entries, err := os.ReadDir(expDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				want, _ := os.ReadFile(filepath.Join(expDir, e.Name()))
				var got []byte
				if e.Name() == "aql.log" {
					got, _ = os.ReadFile(logPath)
				} else {
					got, err = os.ReadFile(filepath.Join(out, e.Name()))
					if err != nil {
						t.Errorf("missing output %s", e.Name())
						continue
					}
				}
				if string(got) != string(want) {
					t.Errorf("%s differs from the golden file.\n--- got ---\n%s\n--- want ---\n%s", e.Name(), got, want)
				}
			}
			got, _ := os.ReadDir(out)
			if len(got) != len(entries)-boolInt(sc.aql) {
				t.Errorf("file count %d vs expected %d", len(got), len(entries))
			}
		})
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestGenerateCalculateFailureIsWarning(t *testing.T) {
	now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	defer func() { now = time.Now }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/artifactory/api/storageinfo/calculate":
			w.WriteHeader(401)
		case "/artifactory/api/storageinfo":
			w.Write([]byte(`{}`))
		default:
			w.Write([]byte(`[{"key":"x"}]`))
		}
	}))
	defer srv.Close()
	c := jfrog.NewArtifactoryClient(srv.URL, "t", true, 5, 0)
	out := t.TempDir()
	if _, err := Generate(c, c, out, []string{"local"}, Options{}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(out, "comparison-summary.json"))
	if !strings.Contains(string(b), `"source_storage": {}`) {
		t.Errorf("summary: %s", b)
	}
}
