package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/config"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/jfrog"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/logx"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/notify"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/report"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/schedule"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/state"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/transfer"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/util"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/version"
)

// ---------------------------------------------------------------------------
// shared helpers
// ---------------------------------------------------------------------------

func runBase(cfg *config.AppConfig) string {
	return config.ExpandUser(cfg.Report.OutputDir)
}

// newRunDir creates <output_dir>/<UTC YYYYMMDD_HHMMSS>.
func newRunDir(cfg *config.AppConfig) (string, error) {
	dir := filepath.Join(runBase(cfg), time.Now().UTC().Format("20060102_150405"))
	return dir, os.MkdirAll(dir, 0o755)
}

func printJSON(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}

// resolveClients fills in URL/token from the JFrog CLI config when they are
// not set explicitly, then builds the two REST clients.
func resolveClients(cfg *config.AppConfig) (*jfrog.ArtifactoryClient, *jfrog.ArtifactoryClient, error) {
	cli := jfrog.NewCLI(cfg.JFrog.JFrogCLIPath)
	j := &cfg.JFrog
	for _, side := range []struct {
		label    string
		serverID string
		url      *string
		token    *string
	}{
		{"source", j.SourceServerID, &j.SourceURL, &j.SourceAccessToken},
		{"target", j.TargetServerID, &j.TargetURL, &j.TargetAccessToken},
	} {
		if *side.url == "" || *side.token == "" {
			logx.Debugf("Extracting %s server config for: %s", side.label, side.serverID)
			creds, err := jfrog.ExtractCLIConfig(cli, side.serverID)
			if err != nil {
				return nil, nil, err
			}
			if *side.url == "" {
				*side.url = creds.URL
			}
			if *side.token == "" {
				*side.token = creds.AccessToken
			}
		}
	}
	mk := func(url, token string) *jfrog.ArtifactoryClient {
		return jfrog.NewArtifactoryClient(url, token, j.VerifySSL, j.TimeoutSeconds, cfg.Report.StorageCalculationWaitSeconds)
	}
	return mk(j.SourceURL, j.SourceAccessToken), mk(j.TargetURL, j.TargetAccessToken), nil
}

func notifyReport(cfg *config.AppConfig, reportPath string) {
	var err error
	switch cfg.Notify.Method {
	case "email":
		err = notify.SendEmail(cfg.Notify.Email, "JFrog Transfer Report", "Report available at: "+reportPath)
	case "webhook":
		err = notify.PostWebhook(cfg.Notify.Webhook.URL,
			map[string]any{"text": "JFrog Transfer Report", "path": reportPath}, cfg.Notify.Webhook.Headers)
	}
	if err != nil {
		logx.Errorf("Notification failed: %v", err)
	}
}

func generateReportAndNotify(cfg *config.AppConfig, runDir string) error {
	src, tgt, err := resolveClients(cfg)
	if err != nil {
		return err
	}
	res, err := report.Generate(src, tgt, filepath.Join(runDir, "reports"), []string(cfg.Report.RepoType), report.Options{
		DetailedComparison:     cfg.Report.DetailedComparison,
		ReposFileForComparison: cfg.Report.ReposFileForComparison,
		EnableAQL:              cfg.Report.EnableAQLQueries,
		SourceServerID:         cfg.JFrog.SourceServerID,
		TargetServerID:         cfg.JFrog.TargetServerID,
		CLI:                    jfrog.NewCLI(cfg.JFrog.JFrogCLIPath),
	})
	if err != nil {
		return err
	}
	logx.Infof("Report generated: %s", res.ReportPath)
	notifyReport(cfg, res.ReportPath)
	return nil
}

func printStatusResults(results []transfer.NamedResult) {
	for _, r := range results {
		if len(results) > 1 {
			fmt.Printf("\n  [%s]\n", r.Name)
			for _, line := range strings.Split(r.Text, "\n") {
				fmt.Printf("    %s\n", line)
			}
		} else if r.Text == "" {
			fmt.Println("(no output)")
		} else {
			fmt.Println(r.Text)
		}
	}
}

func clearStaleRunningStatus(base string) {
	cur, _ := state.ReadCurrentRun(base)
	if cur == nil || cur.Status != "running" || cur.StartedAt == 0 {
		return
	}
	ageHours := (state.Now() - cur.StartedAt) / 3600
	clear := func() {
		_ = state.WriteCurrentRun(base, state.CurrentRun{Status: "cleared_stale", ClearedAt: state.Now()})
	}
	if ageHours > 24 {
		logx.Warnf("Found stale 'running' status (started %.1f hours ago). Clearing it.", ageHours)
		clear()
		return
	}
	if _, err := os.Stat(filepath.Join(base, ".lock")); os.IsNotExist(err) {
		logx.Warnf("Found 'running' status but no lock file. Clearing stale status.")
		clear()
	} else {
		logx.Warnf("Found 'running' status (started %.1f hours ago) but lock was acquired. This may indicate a stale status.", ageHours)
	}
}

// runInBackground re-executes this binary detached, with stdout/stderr
// appended to <output_dir>/background.log so startup errors are never lost.
func runInBackground(configPath string, verbose, dryRun bool, command string, cfg *config.AppConfig) (int, error) {
	if dryRun {
		fmt.Println("Would run in background (detached from terminal)")
		return 0, nil
	}
	logDir := runBase(cfg)
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return 1, err
	}
	logPath := filepath.Join(logDir, "background.log")
	fh, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 1, err
	}
	defer fh.Close()
	exe, err := os.Executable()
	if err != nil {
		return 1, err
	}
	args := []string{command, "--config", configPath}
	if verbose {
		args = append(args, "--verbose")
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = fh, fh
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return 1, err
	}
	fmt.Printf("Started background process with PID: %d\n", cmd.Process.Pid)
	fmt.Printf("Log: %s\n", logPath)
	_ = cmd.Process.Release()
	return 0, nil
}

// ---------------------------------------------------------------------------
// transfer execution shared by run-once and resume
// ---------------------------------------------------------------------------

func executeTransfer(cfg *config.AppConfig, verbose, dryRun, background bool, configPath, command string) (int, error) {
	if background {
		return runInBackground(configPath, verbose, dryRun, command, cfg)
	}

	runDir, err := newRunDir(cfg)
	if err != nil {
		return 1, err
	}
	if err := logx.Setup(runDir, verbose); err != nil {
		return 1, err
	}
	logx.Debugf("%s", version.String())

	base := runBase(cfg)
	lock := transfer.NewRunLock(filepath.Join(base, ".lock"))
	if !lock.Acquire() {
		cur, _ := state.ReadCurrentRun(base)
		switch {
		case cur != nil && cur.StartedAt != 0:
			logx.Infof("Run in progress (started at %s). Skipping.", state.FromEpoch(cur.StartedAt).Format("2006-01-02 15:04:05"))
		case cur != nil:
			status := cur.Status
			if status == "" {
				status = "unknown"
			}
			logx.Infof("Run in progress (status: %s). Skipping.", status)
		default:
			logx.Infof("Run in progress (lock held by another process). Skipping.")
		}
		return 1, nil
	}
	defer lock.Release()
	// Ctrl-C / SIGTERM: release (and remove) the lock before exiting.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		if _, ok := <-sigCh; ok {
			lock.Release()
			os.Exit(130)
		}
	}()

	if command == "run-once" {
		clearStaleRunningStatus(base)
	}
	logx.Debugf("Lock acquired successfully")

	cli := jfrog.NewCLI(cfg.JFrog.JFrogCLIPath)
	if !dryRun {
		if res, err := cli.Run([]string{"--version"}, jfrog.RunOptions{}); err == nil {
			logx.Debugf("JFrog CLI: %s", res.Stdout)
		}
	}

	payload := state.CurrentRun{Status: "running", RunDir: runDir}
	if command == "resume" {
		payload.ResumedAt = state.Now()
	} else {
		payload.StartedAt = state.Now()
	}
	if !dryRun { // a dry run must not leave a "running" marker behind
		if err := state.WriteCurrentRun(base, payload); err != nil {
			return 1, err
		}
	}

	runner := transfer.NewRunner(cfg, cli)
	endTime, _, err := schedule.EndTimestamp(cfg.Schedule.EndTime, cfg.Schedule.Timezone, time.Now())
	if err != nil {
		return 1, err
	}
	res, err := runner.RunAndMonitor(runDir, endTime, dryRun, func() bool { return state.StopRequested(base) })
	if err != nil {
		return 1, err
	}

	if dryRun {
		logx.Infof("Dry run completed - no actual transfer executed")
		return 0, nil
	}

	logx.Infof("Transfer %s in %.1fs", res.Status, res.EndedAt-res.StartedAt)

	switch {
	case res.Status == "prechecks_failed":
		logx.Errorf("Transfer aborted — pre-flight connectivity check failed. "+
			"No transfer was attempted and no report will be generated.\n"+
			"Fix the connectivity issue and re-run: jfrog-transfer-automation %s --config %s", command, configPath)
		_ = state.WriteCurrentRun(base, state.CurrentRun{Status: "prechecks_failed", EndedAt: state.Now(), RunDir: runDir})
		return 1, nil
	case res.Status == "stopped":
		logx.Infof("Transfer was stopped by user — skipping report generation")
	case cfg.Report.Enabled:
		if err := generateReportAndNotify(cfg, runDir); err != nil {
			logx.Errorf("Report generation failed: %v", err)
			logx.Errorf("The transfer itself completed (status: %s). %s", res.Status, util.HintGeneral)
			logx.Errorf("You can retry report generation independently with: jfrog-transfer-automation report --config config.yaml")
		}
	}

	final := "completed"
	if res.Status == "stopped" || res.Status == "partial" {
		final = res.Status
	}
	_ = state.WriteCurrentRun(base, state.CurrentRun{Status: final, EndedAt: state.Now(), RunDir: runDir})
	if command == "run-once" && final != "stopped" {
		_ = state.WriteLastRunTime(base, state.Now())
	}
	return 0, nil
}

// ---------------------------------------------------------------------------
// command handlers
// ---------------------------------------------------------------------------

func cmdValidate(cfg *config.AppConfig) (int, error) {
	cli := jfrog.NewCLI(cfg.JFrog.JFrogCLIPath)
	s := cfg.Schedule
	if s.StartTime == "" && s.PauseBetweenRunsMinutes == nil {
		return 1, fmt.Errorf("schedule.start_time is required (or set schedule.pause_between_runs_minutes for continuous mode)")
	}
	if s.PauseBetweenRunsMinutes != nil && *s.PauseBetweenRunsMinutes < 1 {
		return 1, fmt.Errorf("schedule.pause_between_runs_minutes must be a positive integer (or null to disable)")
	}
	if cfg.JFrog.SourceServerID == "" {
		return 1, fmt.Errorf("jfrog.source_server_id is required in config")
	}
	if cfg.JFrog.TargetServerID == "" {
		return 1, fmt.Errorf("jfrog.target_server_id is required in config")
	}

	t := cfg.Transfer
	capped := t.MaxTotalThreads != nil && *t.MaxTotalThreads != 0
	if t.MaxTotalThreads != nil {
		if *t.MaxTotalThreads < 1 {
			return 1, fmt.Errorf("transfer.max_total_threads must be a positive integer (or null to disable)")
		}
		if *t.MaxTotalThreads < t.BatchSize {
			return 1, fmt.Errorf("transfer.max_total_threads (%d) must be >= transfer.batch_size (%d) so each repo gets at least 1 thread",
				*t.MaxTotalThreads, t.BatchSize)
		}
	}
	if t.AdaptiveThreads && !capped {
		return 1, fmt.Errorf("transfer.adaptive_threads requires transfer.max_total_threads to be set")
	}

	for _, side := range []struct{ label, id string }{{"source", cfg.JFrog.SourceServerID}, {"target", cfg.JFrog.TargetServerID}} {
		fmt.Printf("Validating %s server: %s\n", side.label, side.id)
		creds, err := jfrog.ExtractCLIConfig(cli, side.id)
		if err != nil {
			fmt.Printf("  ✗ %s server validation failed\n", title(side.label))
			return 1, fmt.Errorf("%s server validation failed: %v", title(side.label), err)
		}
		fmt.Printf("  ✓ %s server configured: %s\n", title(side.label), creds.URL)
	}

	eff := transfer.EffectiveThreads(t.Threads, t.BatchSize, t.MaxTotalThreads, 0)
	capText := "unlimited"
	if capped {
		capText = fmt.Sprintf("%d", *t.MaxTotalThreads)
	}
	fmt.Println("\nThread configuration:")
	fmt.Printf("  threads:           %d\n", t.Threads)
	fmt.Printf("  batch_size:        %d\n", t.BatchSize)
	fmt.Printf("  max_total_threads: %s\n", capText)
	fmt.Printf("  adaptive_threads:  %s\n", boolText(t.AdaptiveThreads))
	fmt.Printf("  effective per-repo: %d threads\n", eff)
	fmt.Printf("  max total load:    %d threads\n", eff*t.BatchSize)
	if t.Mode == "per_repo" && t.JFrogCLIHomeStrategy != "per_repo_isolated" {
		fmt.Println("\nWARNING: transfer.mode 'per_repo' requires jfrog_cli_home_strategy 'per_repo_isolated'.")
		fmt.Println("  With the 'default' strategy, concurrent transfers fail with: Files transfer is already running")
	}
	fmt.Println("\n✓ Configuration validation successful!")
	return 0, nil
}

// logTimeLayout renders window times like 2026-01-27 21:42:00-08:00.
const logTimeLayout = "2006-01-02 15:04:05-07:00"

func title(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func boolText(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func cmdStatus(cfg *config.AppConfig) (int, error) {
	runner := transfer.NewRunner(cfg, jfrog.NewCLI(cfg.JFrog.JFrogCLIPath))
	fmt.Println("JFrog Transfer Status:")
	printStatusResults(runner.StatusAll())
	if cur, _ := state.ReadCurrentRun(runBase(cfg)); cur != nil {
		fmt.Println("\nCurrent Run Info:")
		printJSON(cur)
	} else {
		fmt.Println("\nNo current run information found.")
	}
	return 0, nil
}

func cmdStop(cfg *config.AppConfig) (int, error) {
	runner := transfer.NewRunner(cfg, jfrog.NewCLI(cfg.JFrog.JFrogCLIPath))
	fmt.Println("Stopping transfer...")
	results := runner.StopAll()
	for _, r := range results {
		if len(results) > 1 {
			fmt.Printf("  [%s] %s\n", r.Name, r.Text)
		} else {
			fmt.Println(r.Text)
		}
	}
	base := runBase(cfg)
	if cur, _ := state.ReadCurrentRun(base); cur != nil {
		cur.Status = "stopped"
		cur.StoppedAt = state.Now()
		if err := state.WriteCurrentRun(base, *cur); err != nil {
			return 1, err
		}
		fmt.Println("Run status updated to 'stopped'")
	}
	return 0, nil
}

func cmdClearLock(cfg *config.AppConfig) (int, error) {
	base := runBase(cfg)
	lockPath := filepath.Join(base, ".lock")
	lock := transfer.NewRunLock(lockPath)
	if !lock.Acquire() {
		fmt.Println("WARNING: The lock is currently held by another process.")
		fmt.Println("A transfer may still be running. Use 'stop' first if you want to stop it.")
		return 1, nil
	}
	lock.Release()

	removed := false
	if _, err := os.Stat(lockPath); err == nil {
		_ = os.Remove(lockPath)
		fmt.Printf("  ✓ Removed stale lock file: %s\n", lockPath)
		removed = true
	}
	currentPath := filepath.Join(base, "current_run.json")
	if _, err := os.Stat(currentPath); err == nil {
		cur, _ := state.ReadCurrentRun(base)
		if cur != nil && cur.Status == "running" {
			prev := *cur
			_ = state.WriteCurrentRun(base, state.CurrentRun{Status: "cleared_stale", ClearedAt: state.Now(), PreviousStatus: &prev})
			fmt.Printf("  ✓ Reset stale 'running' status in: %s\n", currentPath)
			removed = true
		} else {
			status := "N/A"
			if cur != nil {
				status = cur.Status
			}
			fmt.Printf("  - current_run.json status is '%s' (not stale)\n", status)
		}
	}
	if !removed {
		fmt.Println("No stale lock or run state found. Nothing to clear.")
	} else {
		fmt.Println("\nStale state cleared. You can now run 'run-once' or 'scheduler' again.")
	}
	return 0, nil
}

func cmdUpdateThreads(cfg *config.AppConfig, override *int) (int, error) {
	count := cfg.Transfer.Threads
	if override != nil {
		count = *override
	}
	strategy := cfg.Transfer.JFrogCLIHomeStrategy
	fmt.Printf("Updating transfer threads to %d (strategy: %s)\n", count, strategy)
	runner := transfer.NewRunner(cfg, jfrog.NewCLI(cfg.JFrog.JFrogCLIPath))
	results := runner.UpdateThreads(count)
	if len(results) == 0 {
		fmt.Println("No CLI homes found to update. Have you run a transfer yet?")
		return 1, nil
	}
	errs := 0
	for _, r := range results {
		if r.Text == "ok" {
			fmt.Printf("  ✓ %s: threads set to %d\n", r.Name, count)
		} else {
			fmt.Printf("  ✗ %s: %s\n", r.Name, r.Text)
			errs++
		}
	}
	if errs > 0 {
		fmt.Printf("\n%d CLI home(s) failed to update.\n", errs)
		return 1, nil
	}
	fmt.Printf("\nSuccessfully updated threads to %d across %d CLI home(s).\n", count, len(results))
	return 0, nil
}

func cmdMonitor(cfg *config.AppConfig, interval int) (int, error) {
	runner := transfer.NewRunner(cfg, jfrog.NewCLI(cfg.JFrog.JFrogCLIPath))
	base := runBase(cfg)
	fmt.Printf("Monitoring transfer (interval: %ds). Press Ctrl+C to stop monitoring...\n", interval)
	fmt.Print("(Note: Transfer will continue running even if monitoring stops)\n\n")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	for {
		fmt.Printf("[%s] Transfer Status:\n", time.Now().Format("2006-01-02 15:04:05"))
		printStatusResults(runner.StatusAll())
		if cur, _ := state.ReadCurrentRun(base); cur != nil {
			fmt.Println("\nCurrent Run Info:")
			printJSON(cur)
		}
		fmt.Println("\n" + strings.Repeat("=", 60) + "\n")
		select {
		case <-sig:
			fmt.Println("\nMonitoring stopped. Transfer continues in background.")
			return 0, nil
		case <-time.After(time.Duration(interval) * time.Second):
		}
	}
}

func cmdReport(cfg *config.AppConfig, verbose bool) (int, error) {
	runDir, err := newRunDir(cfg)
	if err != nil {
		return 1, err
	}
	if err := logx.Setup(runDir, verbose); err != nil {
		return 1, err
	}
	logx.Debugf("%s", version.String())
	return 0, generateReportAndNotify(cfg, runDir)
}

func cmdSimulateMissed(cfg *config.AppConfig, configPath string, verbose bool, daysAgo int) (int, error) {
	base := runBase(cfg)
	if err := logx.Setup(base, verbose); err != nil {
		return 1, err
	}
	fakeLast := time.Now().UTC().Add(-time.Duration(daysAgo) * 24 * time.Hour)
	logx.Infof("Simulating last run time: %s (%d days ago)", fakeLast.Format("2006-01-02 15:04:05.999999-07:00"), daysAgo)
	if err := state.WriteLastRunTime(base, float64(fakeLast.UnixNano())/1e9); err != nil {
		return 1, err
	}
	missed, err := schedule.MissedWindows(fakeLast, time.Now().UTC(), cfg.Schedule.StartTime, cfg.Schedule.EndTime, cfg.Schedule.Timezone)
	if err != nil {
		return 1, err
	}
	if len(missed) == 0 {
		logx.Infof("No missed windows found with current simulation.")
		logx.Debugf("This could mean:")
		logx.Debugf("  - The fake last run time is too recent")
		logx.Debugf("  - The schedule time hasn't occurred yet today")
		logx.Debugf("  - There's an issue with the missed windows calculation")
		return 0, nil
	}
	logx.Infof("Found %d missed schedule window(s):", len(missed))
	for _, w := range missed {
		logx.Infof("  - %s", w.Start.Format(logTimeLayout))
	}
	if !cfg.Schedule.CatchUpIfMissed {
		logx.Infof("catch_up_if_missed is disabled. Skipping missed runs.")
		return 0, nil
	}
	logx.Infof("catch_up_if_missed is enabled. Running a single catch-up transfer to cover all %d missed window(s)...", len(missed))
	rc, err := executeTransfer(cfg, verbose, false, false, configPath, "run-once")
	if err != nil {
		return 1, err
	}
	if rc == 0 {
		logx.Infof("Catch-up transfer completed successfully (covered %d missed window(s))", len(missed))
	} else {
		logx.Warnf("Catch-up transfer returned non-zero exit code: %d", rc)
		logx.Warnf("This may be because the lock was held by another process (e.g., scheduler)")
	}
	return 0, nil
}

// ---------------------------------------------------------------------------
// scheduler
// ---------------------------------------------------------------------------

// interruptibleSleep sleeps in <=5s slices and returns true if a stop was
// requested meanwhile.
func interruptibleSleep(seconds float64, base string) bool {
	remaining := seconds
	const poll = 5.0
	for remaining > 0 {
		chunk := remaining
		if chunk > poll {
			chunk = poll
		}
		time.Sleep(time.Duration(chunk * float64(time.Second)))
		remaining -= chunk
		if state.StopRequested(base) {
			return true
		}
	}
	return false
}

// runAndRestoreLogger runs a transfer, then restores the scheduler-level
// logger (executeTransfer points logging at the per-run directory).
func runAndRestoreLogger(cfg *config.AppConfig, configPath string, verbose bool, base string) (int, error) {
	rc, err := executeTransfer(cfg, verbose, false, false, configPath, "run-once")
	if serr := logx.Setup(base, verbose); serr != nil && err == nil {
		err = serr
	}
	return rc, err
}

func schedulerContinuous(cfg *config.AppConfig, configPath string, verbose bool, pause int) (int, error) {
	base := runBase(cfg)
	if err := logx.Setup(base, verbose); err != nil {
		return 1, err
	}
	logx.Infof("Starting continuous transfer loop (pause: %d minutes between runs)", pause)
	if cfg.Schedule.RunOnStartup {
		logx.Infof("run_on_startup=true — running first transfer immediately")
	}
	for n := 1; ; n++ {
		logx.Infof("=== Continuous run #%d starting ===", n)
		if _, err := runAndRestoreLogger(cfg, configPath, verbose, base); err != nil {
			return 1, err
		}
		if state.StopRequested(base) {
			logx.Infof("Stop requested — exiting continuous scheduler loop")
			return 0, nil
		}
		logx.Infof("=== Continuous run #%d finished — pausing %d minutes before next run ===", n, pause)
		if interruptibleSleep(float64(pause)*60, base) {
			_ = logx.Setup(base, verbose)
			logx.Infof("Stop requested during pause — exiting continuous scheduler loop")
			return 0, nil
		}
	}
}

func schedulerDaily(cfg *config.AppConfig, configPath string, verbose bool) (int, error) {
	base := runBase(cfg)
	if err := logx.Setup(base, verbose); err != nil {
		return 1, err
	}
	s := cfg.Schedule

	if s.CatchUpIfMissed {
		if last, ok := state.LastSuccessfulRunTime(base); ok {
			missed, err := schedule.MissedWindows(last, time.Now().UTC(), s.StartTime, s.EndTime, s.Timezone)
			if err != nil {
				return 1, err
			}
			if len(missed) > 0 {
				logx.Infof("Found %d missed schedule window(s):", len(missed))
				for _, w := range missed {
					logx.Infof("  - %s", w.Start.Format(logTimeLayout))
				}
				logx.Infof("Running a single catch-up transfer to cover all missed windows...")
				if _, err := runAndRestoreLogger(cfg, configPath, verbose, base); err != nil {
					return 1, err
				}
				if state.StopRequested(base) {
					logx.Infof("Stop requested — exiting daily scheduler")
					return 0, nil
				}
			}
		}
	}

	if s.RunOnStartup {
		if _, err := runAndRestoreLogger(cfg, configPath, verbose, base); err != nil {
			return 1, err
		}
		if state.StopRequested(base) {
			logx.Infof("Stop requested — exiting daily scheduler")
			return 0, nil
		}
	}

	for {
		w, err := schedule.NextWindow(time.Now().UTC(), s.StartTime, s.EndTime, s.Timezone)
		if err != nil {
			return 1, err
		}
		sleepFor := schedule.SleepSecondsUntil(w.Start)
		logx.Infof("Next scheduled run at %s (in %d seconds)", w.Start.Format(logTimeLayout), sleepFor)
		_ = state.WriteNextScheduledRun(base, w.Start, w.End)

		if interruptibleSleep(float64(sleepFor), base) {
			_ = logx.Setup(base, verbose)
			logx.Infof("Stop requested during wait — exiting daily scheduler")
			return 0, nil
		}
		logx.Infof("Starting scheduled transfer at %s", w.Start.Format(logTimeLayout))
		rc, err := runAndRestoreLogger(cfg, configPath, verbose, base)
		if err != nil {
			return 1, err
		}
		if state.StopRequested(base) {
			logx.Infof("Stop requested — exiting daily scheduler")
			return 0, nil
		}
		if rc != 0 {
			time.Sleep(time.Second)
		}
	}
}

func cmdScheduler(cfg *config.AppConfig, configPath string, verbose, background bool) (int, error) {
	if background {
		return runInBackground(configPath, verbose, false, "scheduler", cfg)
	}
	base := runBase(cfg)
	probe := transfer.NewRunLock(filepath.Join(base, ".lock"))
	if !probe.Acquire() {
		fmt.Println("Another scheduler or transfer is already running. Exiting.")
		return 1, nil
	}
	probe.Release()

	if p := cfg.Schedule.PauseBetweenRunsMinutes; p != nil && *p != 0 {
		return schedulerContinuous(cfg, configPath, verbose, *p)
	}
	return schedulerDaily(cfg, configPath, verbose)
}

// ---------------------------------------------------------------------------
// entry point
// ---------------------------------------------------------------------------

// Run executes the CLI and returns the process exit code.
func Run(args []string) int {
	opts, err := ParseArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jfrog-transfer-automation: error: %v\n\n%s", err, usageText)
		return 2
	}
	if opts.Help {
		fmt.Print(usageText)
		return 0
	}
	if opts.Version || opts.Command == "version" {
		fmt.Println(version.String())
		return 0
	}

	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	config.ApplyEnvOverrides(cfg)
	logx.SetRotation(int64(cfg.Logging.MaxSizeMB)*1024*1024, cfg.Logging.BackupCount)
	for _, w := range cfg.Warnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	defer logx.Close()

	var rc int
	switch opts.Command {
	case "validate":
		rc, err = cmdValidate(cfg)
	case "run-once":
		rc, err = executeTransfer(cfg, opts.Verbose, opts.DryRun, opts.Background, opts.ConfigPath, "run-once")
	case "resume":
		rc, err = executeTransfer(cfg, opts.Verbose, opts.DryRun, opts.Background, opts.ConfigPath, "resume")
	case "status":
		rc, err = cmdStatus(cfg)
	case "stop":
		rc, err = cmdStop(cfg)
	case "monitor":
		rc, err = cmdMonitor(cfg, opts.Interval)
	case "report":
		rc, err = cmdReport(cfg, opts.Verbose)
	case "scheduler":
		rc, err = cmdScheduler(cfg, opts.ConfigPath, opts.Verbose, opts.Background)
	case "simulate-missed":
		rc, err = cmdSimulateMissed(cfg, opts.ConfigPath, opts.Verbose, opts.DaysAgo)
	case "update-threads":
		rc, err = cmdUpdateThreads(cfg, opts.Threads)
	case "clear-lock":
		rc, err = cmdClearLock(cfg)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		if rc == 0 {
			rc = 1
		}
	}
	return rc
}
