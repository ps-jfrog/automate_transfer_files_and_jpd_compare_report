package transfer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/config"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/jfrog"
)

func newTestRunner(t *testing.T, mut func(c *config.AppConfig)) (*Runner, *config.AppConfig, string, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	cfg := config.Defaults()
	cfg.Transfer.SkipPrechecks = false // most tests exercise the pre-flight check; the built-in default skips it
	cfg.JFrog.JFrogCLIPath = exe
	cfg.JFrog.SourceServerID = "src"
	cfg.JFrog.TargetServerID = "dst"
	cfg.Report.OutputDir = out
	cfg.Transfer.IncludeReposInline = []string{"repo-a", "repo-b"}
	cfg.Transfer.PollIntervalSeconds = 1
	if mut != nil {
		mut(cfg)
	}
	logPath := filepath.Join(t.TempDir(), "fake-jf.log")
	t.Setenv("FAKE_JF_ACTIVE", "1")
	t.Setenv("FAKE_JF_LOG", logPath)
	r := NewRunner(cfg, jfrog.NewCLI(exe))
	r.sleep = func(time.Duration) { time.Sleep(50 * time.Millisecond) }
	return r, cfg, filepath.Join(out, "run"), logPath
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func TestBuildTransferArgs(t *testing.T) {
	r, _, _, _ := newTestRunner(t, func(c *config.AppConfig) { c.Transfer.Filestore = true })
	got := strings.Join(r.BuildTransferArgs([]string{"repo-a"}), " ")
	want := "rt transfer-files --include-repos repo-a --ignore-state=false --filestore src dst"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	r, _, _, _ = newTestRunner(t, func(c *config.AppConfig) {
		c.Transfer.Filestore = false
		c.Transfer.IgnoreState = true
		c.Transfer.CreatedAfter = "2024-01-15T00:00:00.000Z"
		c.Transfer.DownloadedAfter = "2024-02-01T12:30:00.000Z"
	})
	got = strings.Join(r.BuildTransferArgs([]string{"a", "b"}), " ")
	want = "rt transfer-files --include-repos a;b --ignore-state=true --created-after 2024-01-15T00:00:00.000Z --downloaded-after 2024-02-01T12:30:00.000Z src dst"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestEffectiveThreads(t *testing.T) {
	ten := func(n int) *int { return &n }
	cases := []struct {
		threads, batch int
		max            *int
		active, want   int
	}{
		{256, 4, nil, 0, 256},
		{256, 4, ten(0), 0, 256},
		{256, 4, ten(1024), 0, 256},
		{512, 4, ten(1024), 0, 256},
		{1024, 4, ten(1024), 2, 512},
		{8, 4, ten(3), 0, 1}, // never below 1
		{1024, 4, ten(1024), 1, 1024},
	}
	for _, c := range cases {
		if got := EffectiveThreads(c.threads, c.batch, c.max, c.active); got != c.want {
			t.Errorf("EffectiveThreads(%d,%d,%v,%d)=%d want %d", c.threads, c.batch, c.max, c.active, got, c.want)
		}
	}
}

func TestSingleCommandHappyPathAndDemux(t *testing.T) {
	r, _, runDir, logPath := newTestRunner(t, func(c *config.AppConfig) { c.Transfer.Threads = 16 })
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := r.RunAndMonitor(runDir, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "completed" {
		t.Fatalf("status %s: %s", res.Status, res.Message)
	}
	combined := readFile(t, filepath.Join(runDir, "logs", "transfer.log"))
	a := readFile(t, filepath.Join(runDir, "logs", "repo-a.log"))
	b := readFile(t, filepath.Join(runDir, "logs", "repo-b.log"))
	if !strings.Contains(combined, "preamble") || !strings.Contains(combined, "working on repo-a") || !strings.Contains(combined, "working on repo-b") {
		t.Fatalf("combined log incomplete:\n%s", combined)
	}
	if strings.Contains(a, "preamble") || strings.Contains(a, "repo-b") || !strings.Contains(a, "working on repo-a") {
		t.Fatalf("repo-a.log wrong:\n%s", a)
	}
	if strings.Contains(b, "repo-a") || !strings.Contains(b, "working on repo-b") {
		t.Fatalf("repo-b.log wrong:\n%s", b)
	}
	log := readFile(t, logPath)
	if !strings.Contains(log, "SETTINGS 16 home=.") && !strings.Contains(log, "SETTINGS 16") {
		t.Fatalf("threads not set via stdin:\n%s", log)
	}
	if !strings.Contains(log, "PRECHECKS") || !strings.Contains(log, "TRANSFER repos=repo-a;repo-b") {
		t.Fatalf("expected prechecks + transfer:\n%s", log)
	}
	if !strings.Contains(log, "env=INFO") {
		t.Fatalf("JFROG_CLI_LOG_LEVEL not passed:\n%s", log)
	}
	if _, err := os.Stat(filepath.Join(runDir, "summary.json")); err != nil {
		t.Fatalf("summary.json missing: %v", err)
	}
}

func TestPrechecksFailureStopsBeforeTransfer(t *testing.T) {
	r, _, runDir, logPath := newTestRunner(t, nil)
	t.Setenv("FAKE_PRECHECK_RC", "1")
	os.MkdirAll(runDir, 0o755)
	res, err := r.RunAndMonitor(runDir, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "prechecks_failed" {
		t.Fatalf("status %s", res.Status)
	}
	if strings.Contains(readFile(t, logPath), "TRANSFER") {
		t.Fatal("transfer must not start after a failed pre-check")
	}
}

func TestSkipPrechecks(t *testing.T) {
	r, _, runDir, logPath := newTestRunner(t, func(c *config.AppConfig) { c.Transfer.SkipPrechecks = true })
	os.MkdirAll(runDir, 0o755)
	if _, err := r.RunAndMonitor(runDir, 0, false, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readFile(t, logPath), "PRECHECKS") {
		t.Fatal("prechecks should be skipped")
	}
}

func TestSingleCommandNonZeroExitIsPartial(t *testing.T) {
	r, _, runDir, _ := newTestRunner(t, nil)
	t.Setenv("FAKE_TRANSFER", "fail")
	os.MkdirAll(runDir, 0o755)
	res, _ := r.RunAndMonitor(runDir, 0, false, nil)
	if res.Status != "partial" || !strings.Contains(res.Message, "exit code 1") {
		t.Fatalf("%+v", res)
	}
}

func TestSingleCommandStuckRestartsThenGivesUp(t *testing.T) {
	r, _, runDir, logPath := newTestRunner(t, func(c *config.AppConfig) { c.Transfer.StuckTimeoutSeconds = 2 })
	t.Setenv("FAKE_TRANSFER", "hang")
	os.MkdirAll(runDir, 0o755)
	start := time.Now()
	res, err := r.RunAndMonitor(runDir, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || !strings.Contains(res.Message, "stuck after 3 restart attempts") {
		t.Fatalf("%+v", res)
	}
	// 1 initial + 3 restarts = 4 launches. A launch is only recorded once the
	// fake jf has started, which can lag under -race, so allow some slack; the
	// restart count itself is asserted via the message above.
	if n := strings.Count(readFile(t, logPath), "TRANSFER"); n < 2 || n > 4 {
		t.Fatalf("expected 2-4 recorded launches, got %d", n)
	}
	if time.Since(start) > 40*time.Second {
		t.Fatal("took too long; hung processes were probably not killed")
	}
}

func TestSingleCommandEndTimeStopsAndKills(t *testing.T) {
	r, _, runDir, logPath := newTestRunner(t, nil)
	t.Setenv("FAKE_TRANSFER", "hang")
	os.MkdirAll(runDir, 0o755)
	end := float64(time.Now().Add(1500*time.Millisecond).UnixNano()) / 1e9
	res, err := r.RunAndMonitor(runDir, end, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "completed" || res.Message != "Transfer stopped due to end_time" {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(readFile(t, logPath), "STOP") {
		t.Fatal("expected a platform-side --stop at end_time")
	}
}

func TestSingleCommandStopRequested(t *testing.T) {
	r, _, runDir, _ := newTestRunner(t, nil)
	t.Setenv("FAKE_TRANSFER", "hang")
	os.MkdirAll(runDir, 0o755)
	calls := 0
	res, _ := r.RunAndMonitor(runDir, 0, false, func() bool { calls++; return calls > 3 })
	if res.Status != "stopped" {
		t.Fatalf("%+v", res)
	}
}

func TestDryRunHasNoSideEffects(t *testing.T) {
	for _, mode := range []string{"single_command", "per_repo"} {
		r, _, runDir, logPath := newTestRunner(t, func(c *config.AppConfig) { c.Transfer.Mode = mode })
		os.MkdirAll(runDir, 0o755)
		res, err := r.RunAndMonitor(runDir, 0, true, nil)
		if err != nil || res.Status != "dry_run" {
			t.Fatalf("%s: %v %+v", mode, err, res)
		}
		if l := readFile(t, logPath); l != "" {
			t.Fatalf("%s: dry run must not invoke jf, got:\n%s", mode, l)
		}
	}
}

func perRepoCfg(c *config.AppConfig) {
	c.Transfer.Mode = "per_repo"
	c.Transfer.JFrogCLIHomeStrategy = "per_repo_isolated"
	c.Transfer.BatchSize = 2
	c.Transfer.IncludeReposInline = []string{"repo-a", "repo-b", "repo-c"}
}

func TestPerRepoBatchesIsolatedHomesAndConfigSync(t *testing.T) {
	r, cfg, runDir, logPath := newTestRunner(t, perRepoCfg)
	os.MkdirAll(runDir, 0o755)
	res, err := r.RunAndMonitor(runDir, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "completed" || res.Message != "Completed: 3, Failed: 0" {
		t.Fatalf("%+v", res)
	}
	for _, repo := range []string{"repo-a", "repo-b", "repo-c"} {
		if _, err := os.Stat(filepath.Join(cfg.Report.OutputDir, "cli_homes", repo, "jfrog-cli.conf.v6")); err != nil {
			t.Errorf("config not synced into home of %s: %v", repo, err)
		}
		if !strings.Contains(readFile(t, filepath.Join(runDir, "logs", repo+".log")), "working on "+repo) {
			t.Errorf("%s.log missing output", repo)
		}
	}
	log := readFile(t, logPath)
	if n := strings.Count(log, "IMPORT"); n != 2 { // src + dst imported once into the first home
		t.Errorf("expected exactly 2 imports (bootstrap of first home only), got %d\n%s", n, log)
	}
	if n := strings.Count(log, "PRECHECKS"); n != 1 {
		t.Errorf("expected one precheck (first repo only), got %d", n)
	}
	if n := strings.Count(log, "TRANSFER"); n != 3 {
		t.Errorf("expected 3 transfers, got %d", n)
	}
	// every transfer runs with its own home dir
	for _, repo := range []string{"repo-a", "repo-b", "repo-c"} {
		if !strings.Contains(log, "TRANSFER repos="+repo+" home="+repo) {
			t.Errorf("transfer for %s not run in its isolated home\n%s", repo, log)
		}
	}
}

func TestPerRepoOneFailureIsIsolated(t *testing.T) {
	r, _, runDir, _ := newTestRunner(t, perRepoCfg)
	t.Setenv("FAKE_FAIL_REPO", "repo-b")
	os.MkdirAll(runDir, 0o755)
	res, _ := r.RunAndMonitor(runDir, 0, false, nil)
	if res.Status != "partial" || res.Message != "Completed: 2, Failed: 1" {
		t.Fatalf("%+v", res)
	}
}

func TestPerRepoAuth401RetriesAfterResync(t *testing.T) {
	r, _, runDir, logPath := newTestRunner(t, func(c *config.AppConfig) {
		perRepoCfg(c)
		c.Transfer.IncludeReposInline = []string{"repo-a", "repo-b"}
	})
	t.Setenv("FAKE_TRANSFER", "auth401_once")
	os.MkdirAll(runDir, 0o755)
	res, err := r.RunAndMonitor(runDir, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "completed" {
		t.Fatalf("expected the 401 to be retried successfully: %+v", res)
	}
	if n := strings.Count(readFile(t, logPath), "TRANSFER"); n != 4 { // each repo: failed once, retried once
		t.Fatalf("expected 4 launches (2 repos x 2 attempts), got %d", n)
	}
}

func TestPerRepoPrechecksFailureRebootstrapsOnceThenFails(t *testing.T) {
	r, cfg, runDir, logPath := newTestRunner(t, perRepoCfg)
	t.Setenv("FAKE_PRECHECK_RC", "1")
	os.MkdirAll(runDir, 0o755)
	res, _ := r.RunAndMonitor(runDir, 0, false, nil)
	if res.Status != "prechecks_failed" {
		t.Fatalf("%+v", res)
	}
	log := readFile(t, logPath)
	if n := strings.Count(log, "PRECHECKS"); n != 2 {
		t.Errorf("expected precheck, re-bootstrap, precheck again = 2 runs, got %d", n)
	}
	if n := strings.Count(log, "IMPORT"); n != 4 {
		t.Errorf("expected 2 imports per bootstrap x2 bootstraps = 4, got %d", n)
	}
	if strings.Contains(log, "TRANSFER") {
		t.Error("no transfer may start")
	}
	_ = cfg
}

func TestStatusStopAndUpdateThreadsAcrossHomes(t *testing.T) {
	r, cfg, runDir, logPath := newTestRunner(t, perRepoCfg)
	os.MkdirAll(runDir, 0o755)
	if _, err := r.RunAndMonitor(runDir, 0, false, nil); err != nil {
		t.Fatal(err)
	}
	st := r.StatusAll()
	if len(st) != 3 || st[0].Name != "repo-a" || !strings.Contains(st[0].Text, "Not running") {
		t.Fatalf("%+v", st)
	}
	stop := r.StopAll()
	if len(stop) != 3 || stop[0].Text != "stopped" {
		t.Fatalf("%+v", stop)
	}
	up := r.UpdateThreads(32)
	if len(up) != 3 || up[1].Text != "ok" {
		t.Fatalf("%+v", up)
	}
	if n := strings.Count(readFile(t, logPath), "SETTINGS 32"); n != 3 {
		t.Fatalf("expected 3 thread updates, got %d", n)
	}

	// default strategy => a single "default" entry
	cfg.Transfer.JFrogCLIHomeStrategy = "default"
	if st := r.StatusAll(); len(st) != 1 || st[0].Name != "default" {
		t.Fatalf("%+v", st)
	}
}

func TestUpdateThreadsOverrideSurvivesLaterLaunch(t *testing.T) {
	r, _, runDir, logPath := newTestRunner(t, func(c *config.AppConfig) { c.Transfer.Threads = 8 })
	os.MkdirAll(runDir, 0o755)
	r.UpdateThreads(64)
	if _, err := r.RunAndMonitor(runDir, 0, false, nil); err != nil {
		t.Fatal(err)
	}
	log := readFile(t, logPath)
	if strings.Contains(log, "SETTINGS 8") {
		t.Fatalf("the config value must not overwrite a mid-run override:\n%s", log)
	}
}

func TestDemuxLongLineNotTruncated(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "logs"), 0o755)
	pr, pw, _ := os.Pipe()
	combined, _ := os.Create(filepath.Join(dir, "logs", "transfer.log"))
	long := strings.Repeat("x", 300_000)
	done := make(chan struct{})
	go func() { demux(pr, combined, dir, []string{"r1"}); close(done) }()
	pw.WriteString("for repo 'r1'\n" + long + "\n")
	pw.Close()
	<-done
	b, _ := os.ReadFile(filepath.Join(dir, "logs", "r1.log"))
	if !strings.Contains(string(b), long) {
		t.Fatal("long line was truncated")
	}
}

func TestRepoMarkerRegex(t *testing.T) {
	for line, want := range map[string]string{
		"[Info] ========== Running 'Files Diff Handling Phase' for repo 'my-repo'... ==========": "my-repo",
		"[Info] Updating repository 'a.b-c'...":                                                  "a.b-c",
		"[Debug] Getting repository 'x' details ...":                                             "x",
		"nothing to see here": "",
	} {
		m := repoLogMarkerRE.FindStringSubmatch(line)
		got := ""
		if m != nil {
			got = m[1]
		}
		if got != want {
			t.Errorf("%q => %q want %q", line, got, want)
		}
	}
}

func TestSingleCommandStuckRestartLimitConfigurable(t *testing.T) {
	r, _, runDir, _ := newTestRunner(t, func(c *config.AppConfig) {
		c.Transfer.StuckTimeoutSeconds = 2
		c.Transfer.MaxRestarts = 1
	})
	t.Setenv("FAKE_TRANSFER", "hang")
	os.MkdirAll(runDir, 0o755)
	res, err := r.RunAndMonitor(runDir, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || !strings.Contains(res.Message, "stuck after 1 restart attempts") {
		t.Fatalf("%+v", res)
	}
}

func TestSingleCommandMaxRestartsZeroDisablesRestarts(t *testing.T) {
	r, _, runDir, logPath := newTestRunner(t, func(c *config.AppConfig) {
		c.Transfer.StuckTimeoutSeconds = 2
		c.Transfer.MaxRestarts = 0
	})
	t.Setenv("FAKE_TRANSFER", "hang")
	os.MkdirAll(runDir, 0o755)
	res, err := r.RunAndMonitor(runDir, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "partial" || !strings.Contains(res.Message, "automatic restarts disabled") {
		t.Fatalf("%+v", res)
	}
	if n := strings.Count(readFile(t, logPath), "TRANSFER"); n != 1 {
		t.Fatalf("expected exactly 1 launch, got %d", n)
	}
}

func TestPerRepoAuth401NotRetriedWhenMaxRestartsZero(t *testing.T) {
	r, _, runDir, logPath := newTestRunner(t, func(c *config.AppConfig) {
		perRepoCfg(c)
		c.Transfer.MaxRestarts = 0
	})
	t.Setenv("FAKE_TRANSFER", "auth401_once")
	os.MkdirAll(runDir, 0o755)
	res, _ := r.RunAndMonitor(runDir, 0, false, nil)
	if res.Status == "completed" {
		t.Fatalf("401 must not be retried with max_restarts 0: %+v", res)
	}
	if n := strings.Count(readFile(t, logPath), "TRANSFER"); n != 3 { // one attempt per repo (perRepoCfg has 3), no retries
		t.Fatalf("expected 3 launches, got %d", n)
	}
}
