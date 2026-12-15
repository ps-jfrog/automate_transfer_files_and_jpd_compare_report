package cli

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain lets the test binary double as a minimal fake `jf`.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_JF_ACTIVE") == "1" {
		os.Exit(fakeJF(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeJF(args []string) int {
	log := func(s string) {
		if p := os.Getenv("FAKE_JF_LOG"); p != "" {
			f, _ := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			fmt.Fprintln(f, s)
			f.Close()
		}
	}
	switch {
	case len(args) > 0 && args[0] == "--version":
		fmt.Println("jf version fake")
	case len(args) > 1 && args[0] == "c" && args[1] == "show" && len(args) == 2:
		fmt.Println("Server ID:\tsrc\nServer ID:\tdst")
	case len(args) > 2 && args[0] == "c" && args[1] == "show":
		if args[2] == "missing" {
			return 1
		}
		fmt.Printf("Server ID:\t%s\nJFrog Platform URL:\thttp://x/\nAccess token:\t***\n", args[2])
	case len(args) > 2 && args[0] == "c" && args[1] == "export":
		fmt.Println(base64.StdEncoding.EncodeToString([]byte(`{"serverId":"` + args[2] + `","url":"http://127.0.0.1:1/","accessToken":"t"}`)))
	case len(args) > 1 && args[0] == "rt" && args[1] == "transfer-settings":
		log("SETTINGS")
	case len(args) > 1 && args[0] == "rt" && args[1] == "transfer-files":
		log("TRANSFER-FILES " + strings.Join(args[2:], " "))
		for _, a := range args {
			if a == "--include-repos" {
				fmt.Println("for repo 'repo-a'")
			}
		}
	default:
		return 99
	}
	return 0
}

func writeCfg(t *testing.T, extra string) (cfgPath, outDir, logPath string) {
	t.Helper()
	exe, _ := os.Executable()
	dir := t.TempDir()
	outDir = filepath.Join(dir, "runs")
	logPath = filepath.Join(dir, "jf.log")
	os.WriteFile(filepath.Join(dir, "repos.txt"), []byte("# c\nrepo-a\n"), 0o644)
	cfgPath = filepath.Join(dir, "config.yaml")
	body := fmt.Sprintf(`
schedule:
  timezone: UTC
  start_time: "01:00"
jfrog:
  jfrog_cli_path: %q
  source_server_id: src
  target_server_id: dst
transfer:
  include_repos_file: repos.txt
  skip_prechecks: true
  filestore: true
  poll_interval_seconds: 1
report:
  output_dir: ./runs
  enabled: false
%s
`, exe, extra)
	os.WriteFile(cfgPath, []byte(body), 0o644)
	t.Setenv("FAKE_JF_ACTIVE", "1")
	t.Setenv("FAKE_JF_LOG", logPath)
	return
}

func TestRunOnceEndToEndWritesStateFiles(t *testing.T) {
	cfg, out, logPath := writeCfg(t, "")
	if rc := Run([]string{"run-once", "--config", cfg}); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	b, _ := os.ReadFile(filepath.Join(out, "current_run.json"))
	if !strings.Contains(string(b), `"status": "completed"`) || !strings.Contains(string(b), `"ended_at"`) {
		t.Fatalf("current_run.json:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(out, "last_run_time.json")); err != nil {
		t.Fatal("last_run_time.json missing")
	}
	if _, err := os.Stat(filepath.Join(out, ".lock")); !os.IsNotExist(err) {
		t.Fatal("lock must be released")
	}
	runs, _ := filepath.Glob(filepath.Join(out, "20*"))
	if len(runs) != 1 {
		t.Fatalf("expected one run dir, got %v", runs)
	}
	for _, f := range []string{"run.log", "summary.json", "logs/transfer.log", "logs/repo-a.log"} {
		if _, err := os.Stat(filepath.Join(runs[0], f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	jl, _ := os.ReadFile(logPath)
	if !strings.Contains(string(jl), "TRANSFER-FILES --include-repos repo-a --ignore-state=false --filestore src dst") {
		t.Fatalf("unexpected jf calls:\n%s", jl)
	}
}

func TestDryRunTouchesNothing(t *testing.T) {
	cfg, _, logPath := writeCfg(t, "")
	if rc := Run([]string{"--dry-run", "run-once", "--config", cfg}); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	if b, _ := os.ReadFile(logPath); strings.Contains(string(b), "TRANSFER-FILES") {
		t.Fatal("dry-run must not start a transfer")
	}
}

func TestRunOnceSkipsWhenLockHeld(t *testing.T) {
	cfg, out, _ := writeCfg(t, "")
	os.MkdirAll(out, 0o755)
	// hold the lock via the same mechanism the tool uses
	held := transferLock(t, filepath.Join(out, ".lock"))
	defer held()
	if rc := Run([]string{"run-once", "--config", cfg}); rc != 1 {
		t.Fatalf("expected rc=1 when a run is in progress, got %d", rc)
	}
}

func TestClearLockResetsStaleRunning(t *testing.T) {
	cfg, out, _ := writeCfg(t, "")
	os.MkdirAll(out, 0o755)
	os.WriteFile(filepath.Join(out, ".lock"), nil, 0o644)
	os.WriteFile(filepath.Join(out, "current_run.json"), []byte(`{"status":"running","started_at":1.0}`), 0o644)
	if rc := Run([]string{"clear-lock", "--config", cfg}); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	b, _ := os.ReadFile(filepath.Join(out, "current_run.json"))
	if !strings.Contains(string(b), `"cleared_stale"`) || !strings.Contains(string(b), `"previous_status"`) {
		t.Fatalf("%s", b)
	}
	if _, err := os.Stat(filepath.Join(out, ".lock")); !os.IsNotExist(err) {
		t.Fatal("stale lock should be removed")
	}
}

func TestValidateAndErrors(t *testing.T) {
	cfg, _, _ := writeCfg(t, "")
	if rc := Run([]string{"validate", "--config", cfg}); rc != 0 {
		t.Fatalf("validate rc=%d", rc)
	}
	bad, _, _ := writeCfg(t, "")
	b, _ := os.ReadFile(bad)
	os.WriteFile(bad, []byte(strings.Replace(string(b), "source_server_id: src", "source_server_id: missing", 1)), 0o644)
	if rc := Run([]string{"validate", "--config", bad}); rc != 1 {
		t.Fatalf("expected rc=1 for an unknown server id, got %d", rc)
	}
	// adaptive_threads without max_total_threads is rejected
	cfg2, _, _ := writeCfg(t, "")
	b, _ = os.ReadFile(cfg2)
	os.WriteFile(cfg2, []byte(strings.Replace(string(b), "skip_prechecks: true", "skip_prechecks: true\n  adaptive_threads: true", 1)), 0o644)
	if rc := Run([]string{"validate", "--config", cfg2}); rc != 1 {
		t.Fatalf("adaptive_threads without cap should fail, rc=%d", rc)
	}
}

func TestStopMarksCurrentRun(t *testing.T) {
	cfg, out, _ := writeCfg(t, "")
	os.MkdirAll(out, 0o755)
	os.WriteFile(filepath.Join(out, "current_run.json"), []byte(`{"status":"running","started_at":1.0,"run_dir":"/x"}`), 0o644)
	// fake jf has no `transfer-files --stop` handler beyond TRANSFER-FILES => rc 0
	if rc := Run([]string{"stop", "--config", cfg}); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	b, _ := os.ReadFile(filepath.Join(out, "current_run.json"))
	if !strings.Contains(string(b), `"status": "stopped"`) || !strings.Contains(string(b), "stopped_at") {
		t.Fatalf("%s", b)
	}
}
