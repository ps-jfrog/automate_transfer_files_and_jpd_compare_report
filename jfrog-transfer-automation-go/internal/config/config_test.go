package config

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadDefaultsWhenMissing(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(filepath.Join(dir, "nope.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transfer.Mode != "single_command" || cfg.Transfer.Threads != 8 || cfg.Transfer.Filestore {
		t.Fatalf("defaults wrong: %+v", cfg.Transfer)
	}
	if len(cfg.Warnings) == 0 {
		t.Fatal("expected a missing-file warning")
	}
}

func TestPathResolutionRules(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	p := write(t, dir, "config.yaml", `
transfer:
  include_repos_file: "repos.txt"
report:
  output_dir: "./runs"
  repos_file_for_comparison: "cmp.txt"
`)
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "repos.txt"); cfg.Transfer.IncludeReposFile != want {
		t.Errorf("include_repos_file = %q, want %q", cfg.Transfer.IncludeReposFile, want)
	}
	if want := filepath.Join(dir, "runs"); cfg.Report.OutputDir != want {
		t.Errorf("output_dir = %q, want %q", cfg.Report.OutputDir, want)
	}
	if want := filepath.Join(dir, "cmp.txt"); cfg.Report.ReposFileForComparison != want {
		t.Errorf("repos_file_for_comparison = %q, want %q", cfg.Report.ReposFileForComparison, want)
	}
}

func TestIncludeReposFileWithDirComponentsStaysCWDRelative(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "config.yaml", "transfer:\n  include_repos_file: \"lists/repos.txt\"\n")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transfer.IncludeReposFile != "lists/repos.txt" {
		t.Fatalf("got %q, expected the value untouched", cfg.Transfer.IncludeReposFile)
	}
}

func TestDefaultIncludeReposFileIsNotResolved(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "config.yaml", "schedule:\n  start_time: \"01:00\"\n")
	cfg, _ := Load(p)
	if cfg.Transfer.IncludeReposFile != "repos.txt" {
		t.Fatalf("default include_repos_file should stay bare, got %q", cfg.Transfer.IncludeReposFile)
	}
}

func TestTimestampNormalisation(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		`created_after: 2024-01-15T10:20:30Z`:           "2024-01-15T10:20:30.000Z",
		`created_after: 2024-01-15T10:20:30.123456Z`:    "2024-01-15T10:20:30.123Z",
		`created_after: 2024-01-15`:                     "2024-01-15T00:00:00.000Z",
		`created_after: 2024-01-15T10:20:30+02:00`:      "2024-01-15T08:20:30.000Z",
		`created_after: "2024-01-15T00:00:00.000Z"`:     "2024-01-15T00:00:00.000Z",
		`created_after: "  2024-02-01T12:30:00.000Z  "`: "2024-02-01T12:30:00.000Z",
		`created_after: null`:                           "",
	}
	for line, want := range cases {
		p := write(t, dir, "c.yaml", "transfer:\n  "+line+"\n")
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		if got := string(cfg.Transfer.CreatedAfter); got != want {
			t.Errorf("%s => %q, want %q", line, got, want)
		}
	}
}

func TestRepoTypeScalarOrList(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "a.yaml", "report:\n  repo_type: federated\n")
	cfg, _ := Load(p)
	if len(cfg.Report.RepoType) != 1 || cfg.Report.RepoType[0] != "federated" {
		t.Fatalf("scalar: %v", cfg.Report.RepoType)
	}
	p = write(t, dir, "b.yaml", "report:\n  repo_type: [local, federated]\n")
	cfg, _ = Load(p)
	if len(cfg.Report.RepoType) != 2 {
		t.Fatalf("list: %v", cfg.Report.RepoType)
	}
}

func TestUnknownKeysWarnNotFail(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "c.yaml", "transfer:\n  bogus: 1\nnonsense: 2\n")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Warnings) != 2 {
		t.Fatalf("warnings: %v", cfg.Warnings)
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Setenv("JFROG_SOURCE_ACCESS_TOKEN", "s")
	t.Setenv("JFROG_TARGET_ACCESS_TOKEN", "t")
	cfg := ApplyEnvOverrides(Defaults())
	if cfg.JFrog.SourceAccessToken != "s" || cfg.JFrog.TargetAccessToken != "t" {
		t.Fatalf("%+v", cfg.JFrog)
	}
}

func TestSampleConfigParses(t *testing.T) {
	sample := filepath.Join("..", "..", "config.sample.yaml")
	if _, err := os.Stat(sample); err != nil {
		t.Fatalf("sample config not found: %v", err)
	}
	cfg, err := Load(sample)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transfer.Threads != 256 || cfg.Transfer.MaxTotalThreads == nil || *cfg.Transfer.MaxTotalThreads != 1024 {
		t.Fatalf("unexpected: %+v", cfg.Transfer)
	}
	if string(cfg.Transfer.CreatedAfter) != "2026-07-01T00:00:00.000Z" {
		t.Fatalf("created_after = %q", cfg.Transfer.CreatedAfter)
	}
	if len(cfg.Report.RepoType) != 2 {
		t.Fatalf("repo_type %v", cfg.Report.RepoType)
	}
	if cfg.Notify.Email.FromAddress != "jfrog-automation@example.com" {
		t.Fatalf("from: %q", cfg.Notify.Email.FromAddress)
	}
	if len(cfg.Warnings) != 0 {
		t.Fatalf("sample should produce no warnings: %v", cfg.Warnings)
	}
	if cfg.Transfer.SkipPrechecks != Defaults().Transfer.SkipPrechecks {
		t.Fatalf("config.sample.yaml transfer.skip_prechecks (%t) must equal the built-in default (%t)", cfg.Transfer.SkipPrechecks, Defaults().Transfer.SkipPrechecks)
	}
	if cfg.Transfer.Filestore != Defaults().Transfer.Filestore {
		t.Fatalf("config.sample.yaml transfer.filestore (%t) must equal the built-in default (%t)", cfg.Transfer.Filestore, Defaults().Transfer.Filestore)
	}
	if cfg.Logging != Defaults().Logging {
		t.Fatalf("config.sample.yaml logging %+v must equal the built-in defaults %+v", cfg.Logging, Defaults().Logging)
	}
}

func TestLoggingDefaultsAndOverrides(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(filepath.Join(dir, "missing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Logging.MaxSizeMB != 10 || cfg.Logging.BackupCount != 5 {
		t.Fatalf("defaults: %+v", cfg.Logging)
	}
	p := write(t, dir, "c.yaml", "logging:\n  max_size_mb: 20\n  backup_count: 0\n")
	cfg, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Logging.MaxSizeMB != 20 || cfg.Logging.BackupCount != 0 {
		t.Fatalf("overrides (0 backups is valid): %+v", cfg.Logging)
	}
	if len(cfg.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", cfg.Warnings)
	}
}

func TestLoggingInvalidValuesFallBackWithWarning(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "c.yaml", "logging:\n  max_size_mb: 0\n  backup_count: -2\n  bogus: 1\n")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Logging.MaxSizeMB != 10 || cfg.Logging.BackupCount != 5 {
		t.Fatalf("fallback: %+v", cfg.Logging)
	}
	if len(cfg.Warnings) != 3 { // two corrections + one unknown key
		t.Fatalf("warnings: %v", cfg.Warnings)
	}
}

func TestMaxRestartsDefaultZeroAndNegative(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(filepath.Join(dir, "missing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transfer.MaxRestarts != 3 {
		t.Fatalf("default: %d", cfg.Transfer.MaxRestarts)
	}
	cfg, err = Load(write(t, dir, "z.yaml", "transfer:\n  max_restarts: 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transfer.MaxRestarts != 0 || len(cfg.Warnings) != 0 {
		t.Fatalf("0 must be accepted silently: %d %v", cfg.Transfer.MaxRestarts, cfg.Warnings)
	}
	cfg, err = Load(write(t, dir, "n.yaml", "transfer:\n  max_restarts: -1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transfer.MaxRestarts != 3 || len(cfg.Warnings) != 1 {
		t.Fatalf("negative must fall back to 3 with a warning: %d %v", cfg.Transfer.MaxRestarts, cfg.Warnings)
	}
}
