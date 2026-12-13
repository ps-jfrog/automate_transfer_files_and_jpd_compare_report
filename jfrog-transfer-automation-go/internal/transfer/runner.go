package transfer

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/config"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/jfrog"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/logx"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/repolist"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/state"
	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/util"
)

// repoLogMarkerRE matches the JFrog CLI's per-repo phase-boundary markers in
// raw transfer-files output, e.g.
//
//	[Info] ========== Running 'Files Diff Handling Phase' for repo 'X'... ==========
//	[Info] Updating repository 'X'...
//	[Debug] Getting repository 'X' details ...
//
// The single_command demultiplexer uses them to know which repo the following
// lines belong to (the CLI processes --include-repos one repo at a time).
var repoLogMarkerRE = regexp.MustCompile(`(?:for repo|repository) '([^']+)'`)

// Result is the outcome of one transfer run.
type Result struct {
	Status    string // completed | partial | stopped | prechecks_failed | dry_run
	StartedAt float64
	EndedAt   float64
	Repos     []string
	RunDir    string
	Message   string
}

// NamedResult is one per-CLI-home entry of status/stop/update-threads.
type NamedResult struct {
	Name string
	Text string
}

// EffectiveThreads computes the per-repo thread count honouring a global cap:
// min(threads, max(1, maxTotal // concurrent)), where concurrent falls back to
// batchSize when activeCount is 0.
func EffectiveThreads(threads, batchSize int, maxTotal *int, activeCount int) int {
	if maxTotal == nil || *maxTotal == 0 {
		return threads
	}
	concurrent := activeCount
	if concurrent <= 0 {
		concurrent = batchSize
	}
	capped := *maxTotal / concurrent
	if capped < 1 {
		capped = 1
	}
	if threads < capped {
		return threads
	}
	return capped
}

// Runner orchestrates transfers.
type Runner struct {
	cfg *config.AppConfig
	cli *jfrog.CLI

	mu              sync.Mutex
	threadsAdjusted map[string]bool

	// seams for tests
	sleep func(time.Duration)
	now   func() float64
}

// NewRunner builds a Runner.
func NewRunner(cfg *config.AppConfig, cli *jfrog.CLI) *Runner {
	return &Runner{
		cfg:             cfg,
		cli:             cli,
		threadsAdjusted: map[string]bool{},
		sleep:           time.Sleep,
		now:             state.Now,
	}
}

func (r *Runner) isIsolated() bool {
	return r.cfg.Transfer.JFrogCLIHomeStrategy == "per_repo_isolated"
}

// makeEnv returns env overrides, or nil when none are needed (inherit).
func makeEnv(cliHome string, extras map[string]string) map[string]string {
	if cliHome == "" && len(extras) == 0 {
		return nil
	}
	env := map[string]string{}
	if cliHome != "" {
		env["JFROG_CLI_HOME_DIR"] = cliHome
	}
	for k, v := range extras {
		env[k] = v
	}
	return env
}

func (r *Runner) transferEnv(cliHome string) map[string]string {
	return makeEnv(cliHome, map[string]string{"JFROG_CLI_LOG_LEVEL": r.cfg.Transfer.CLILogLevel})
}

func (r *Runner) homeKey(cliHome string) string {
	if cliHome == "" {
		return "_default_"
	}
	return cliHome
}

// ---------------------------------------------------------------------------
// arguments
// ---------------------------------------------------------------------------

// BuildTransferArgs builds `jf rt transfer-files [options] <src> <tgt>`.
// Server IDs must come after all options; --ignore-state is always passed with
// an explicit value; --filestore only when enabled.
func (r *Runner) BuildTransferArgs(repos []string) []string {
	t := r.cfg.Transfer
	args := []string{
		"rt", "transfer-files",
		"--include-repos", strings.Join(repos, ";"),
		"--ignore-state=" + strconv.FormatBool(t.IgnoreState),
	}
	logx.Debugf("Adding ignore-state argument: --ignore-state=%t", t.IgnoreState)
	if t.Filestore {
		args = append(args, "--filestore")
	}
	if t.CreatedAfter != "" {
		args = append(args, "--created-after", string(t.CreatedAfter))
		logx.Debugf("Adding created-after argument: %s", t.CreatedAfter)
	}
	if t.DownloadedAfter != "" {
		args = append(args, "--downloaded-after", string(t.DownloadedAfter))
		logx.Debugf("Adding downloaded-after argument: %s", t.DownloadedAfter)
	}
	args = append(args, r.cfg.JFrog.SourceServerID, r.cfg.JFrog.TargetServerID)
	return args
}

func (r *Runner) effectiveThreads(active int) int {
	t := r.cfg.Transfer
	res := EffectiveThreads(t.Threads, t.BatchSize, t.MaxTotalThreads, active)
	if res < t.Threads {
		concurrent := active
		if concurrent <= 0 {
			concurrent = t.BatchSize
		}
		logx.Infof("Thread cap active: %d per repo (max_total_threads=%d, active_repos=%d)",
			res, *t.MaxTotalThreads, concurrent)
	}
	return res
}

// adjustThreads sets the transfer thread count non-interactively through
// `jf rt transfer-settings` (the count is fed on stdin). Failures are logged
// but never fatal.
func (r *Runner) adjustThreads(count int, dryRun bool, cliHome string) {
	logx.Debugf("=== adjustThreads: Setting threads to %d (cli_home_dir=%s) ===", count, cliHome)
	if dryRun {
		fmt.Printf("  Would set transfer threads to %d using: echo %d | %s rt transfer-settings\n", count, count, r.cli.Path)
		if cliHome != "" {
			fmt.Printf("  With JFROG_CLI_HOME_DIR=%s\n", cliHome)
		}
		return
	}
	res, err := r.cli.Run([]string{"rt", "transfer-settings"}, jfrog.RunOptions{
		Env:   makeEnv(cliHome, nil),
		Stdin: strconv.Itoa(count) + "\n",
	})
	if err != nil {
		logx.Warnf("Failed to set transfer threads to %d: %v", count, err)
		return
	}
	if res.ReturnCode != 0 {
		logx.Warnf("Failed to set transfer threads to %d: exit status %d: %s", count, res.ReturnCode, res.Stderr)
		return
	}
	logx.Debugf("transfer-settings output: %s", res.Stdout)
	logx.Infof("Set transfer threads to %d (cli_home_dir=%s)", count, cliHomeOrNone(cliHome))
}

func cliHomeOrNone(h string) string {
	if h == "" {
		return "None"
	}
	return h
}

// ---------------------------------------------------------------------------
// pre-flight
// ---------------------------------------------------------------------------

// RunPrechecks runs `jf rt transfer-files --prechecks`. It returns
// (ok, output): output is the combined CLI text, useful for diagnosing.
func (r *Runner) RunPrechecks(repos []string, cliHome string) (bool, string, error) {
	if r.cfg.Transfer.SkipPrechecks {
		logx.Infof("Skipping pre-flight connectivity check (transfer.skip_prechecks=true)")
		return true, "skipped", nil
	}
	args := append(r.BuildTransferArgs(repos), "--prechecks")
	logx.Infof("Running pre-flight connectivity check (--prechecks)...")
	res, err := r.cli.Run(args, jfrog.RunOptions{Env: r.transferEnv(cliHome), Dir: cliHome})
	if err != nil {
		return false, "", err
	}
	output := strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
	if res.ReturnCode != 0 {
		logx.Errorf("Pre-flight check FAILED (exit code %d). "+
			"The source and target Artifactory servers could not establish "+
			"a connection for file transfer. Common causes:\n"+
			"  - An older JFrog CLI/Artifactory that still needs the data-transfer plugin on the source\n"+
			"  - Network connectivity between source and target is blocked\n"+
			"  - The access token lacks the required permissions\n"+
			"  - The server IDs are misconfigured\n"+
			"Full --prechecks output:\n%s", res.ReturnCode, output)
		return false, output, nil
	}
	logx.Infof("Pre-flight connectivity check passed")
	logx.Debugf("--prechecks output: %s", output)
	return true, output, nil
}

// ---------------------------------------------------------------------------
// isolated CLI homes
// ---------------------------------------------------------------------------

func (r *Runner) cliHomesBase() string {
	return filepath.Join(config.ExpandUser(r.cfg.Report.OutputDir), "cli_homes")
}

// cliHomeDir returns (and creates) the isolated home for repo, or "" when the
// strategy is "default".
func (r *Runner) cliHomeDir(repo string) (string, error) {
	if !r.isIsolated() {
		return "", nil
	}
	dir := filepath.Join(r.cliHomesBase(), repo)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func (r *Runner) allCLIHomes() []string {
	entries, err := os.ReadDir(r.cliHomesBase())
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, filepath.Join(r.cliHomesBase(), e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// syncCLIConfigToAllHomes copies jfrog-cli.conf* from sourceHome into every
// other repo's CLI home. Only the config is copied; per-repo transfer state is
// left untouched.
func (r *Runner) syncCLIConfigToAllHomes(sourceHome string, repos []string) {
	files, _ := filepath.Glob(filepath.Join(sourceHome, "jfrog-cli.conf*"))
	if len(files) == 0 {
		logx.Warnf("No jfrog-cli.conf* files found in %s — skipping sync", sourceHome)
		return
	}
	base := r.cliHomesBase()
	synced := 0
	for _, repo := range repos {
		dest := filepath.Join(base, repo)
		if dest == sourceHome {
			continue
		}
		if err := os.MkdirAll(dest, 0o755); err != nil {
			logx.Warnf("Could not create %s: %v", dest, err)
			continue
		}
		for _, f := range files {
			if err := copyFile(f, filepath.Join(dest, filepath.Base(f))); err != nil {
				logx.Warnf("Could not copy %s to %s: %v", f, dest, err)
			}
		}
		copyTrustedCerts(dest)
		synced++
		logx.Debugf("Synced CLI config to %s", dest)
	}
	logx.Infof("Synced CLI config from %s to %d other CLI home(s)", filepath.Base(sourceHome), synced)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, st.ModTime(), st.ModTime())
}

// copyTrustedCerts copies the certificates the default JFrog CLI home trusts
// (<home>/security/certs, e.g. a private CA or a self-signed lab certificate)
// into an isolated CLI home, so `jf` there can reach the same servers. Existing
// files are never overwritten. Without this, isolated homes would not trust a private CA
// or self-signed certificate that the default home trusts. Failures are logged, not fatal.
func copyTrustedCerts(cliHome string) {
	base := os.Getenv("JFROG_CLI_HOME_DIR")
	if base == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return
		}
		base = filepath.Join(h, ".jfrog")
	}
	srcDir := filepath.Join(base, "security", "certs")
	dstDir := filepath.Join(cliHome, "security", "certs")
	if filepath.Clean(srcDir) == filepath.Clean(dstDir) {
		return
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return
	}
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		logx.Warnf("Could not create %s: %v", dstDir, err)
		return
	}
	copied := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		dst := filepath.Join(dstDir, e.Name())
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if err := copyFile(filepath.Join(srcDir, e.Name()), dst); err != nil {
			logx.Warnf("Could not copy certificate %s: %v", e.Name(), err)
			continue
		}
		copied++
	}
	if copied > 0 {
		logx.Infof("Copied %d trusted certificate(s) into CLI home %s", copied, cliHome)
	}
}

// isServerConfigured checks a server ID has a complete entry (URL + token):
// `jf c show` can exit 0 for a corrupt/empty entry.
func (r *Runner) isServerConfigured(serverID string, env map[string]string) (bool, error) {
	res, err := r.cli.Run([]string{"c", "show", serverID}, jfrog.RunOptions{Env: env})
	if err != nil {
		return false, err
	}
	if res.ReturnCode != 0 {
		return false, nil
	}
	lower := strings.ToLower(res.Stdout)
	hasURL := strings.Contains(lower, "url")
	hasToken := strings.Contains(lower, "access token")
	if hasURL && !hasToken {
		logx.Warnf("Server '%s' has a URL but no access token — config may be incomplete", serverID)
	}
	return hasURL && hasToken, nil
}

func (r *Runner) serverIDs() []string {
	return []string{r.cfg.JFrog.SourceServerID, r.cfg.JFrog.TargetServerID}
}

// bootstrapCLIHome imports the source/target server configs into an isolated
// CLI home (from the default home via `jf c export`/`jf c import`).
func (r *Runner) bootstrapCLIHome(cliHome string) error {
	copyTrustedCerts(cliHome)
	env := makeEnv(cliHome, nil)
	need := false
	for _, id := range r.serverIDs() {
		ok, err := r.isServerConfigured(id, env)
		if err != nil {
			return err
		}
		if !ok {
			need = true
			break
		}
	}
	if !need {
		logx.Debugf("CLI home %s already bootstrapped, skipping", cliHome)
		return nil
	}
	logx.Infof("Bootstrapping CLI home: %s", cliHome)
	for _, id := range r.serverIDs() {
		exp, err := r.cli.Run([]string{"c", "export", id}, jfrog.RunOptions{})
		if err != nil {
			return err
		}
		if exp.ReturnCode != 0 || exp.Stdout == "" {
			return fmt.Errorf("Failed to export server config for '%s' from default CLI home. "+
				"Ensure 'jf c show %s' works. Error: %s", id, id, exp.Stderr)
		}
		imp, err := r.cli.Run([]string{"c", "import", strings.TrimSpace(exp.Stdout)}, jfrog.RunOptions{Env: env})
		if err != nil {
			return err
		}
		if imp.ReturnCode != 0 {
			return fmt.Errorf("Failed to import server config for '%s' into %s. Error: %s", id, cliHome, imp.Stderr)
		}
		logx.Infof("Imported server config '%s' into %s", id, cliHome)
	}
	for _, id := range r.serverIDs() {
		ok, err := r.isServerConfigured(id, env)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("Server '%s' was imported into %s but appears incomplete "+
				"(missing URL or access token). Delete %s and retry.", id, cliHome, cliHome)
		}
	}
	return nil
}

// forAllCLIHomes runs action on every relevant CLI home ("default" or each
// isolated home) and collects text results; per-home failures become
// "error: ..." entries instead of aborting.
func (r *Runner) forAllCLIHomes(action func(cliHome string) (string, error)) []NamedResult {
	var results []NamedResult
	if r.isIsolated() {
		homes := r.allCLIHomes()
		if len(homes) == 0 {
			logx.Warnf("No cli_homes directories found")
		}
		for _, h := range homes {
			text, err := action(h)
			if err != nil {
				text = "error: " + err.Error()
			}
			results = append(results, NamedResult{filepath.Base(h), text})
		}
		return results
	}
	text, err := action("")
	if err != nil {
		text = "error: " + err.Error()
	}
	return append(results, NamedResult{"default", text})
}

// UpdateThreads applies count to every CLI home. It marks each home as
// adjusted so later batch launches don't overwrite the override.
func (r *Runner) UpdateThreads(count int) []NamedResult {
	return r.forAllCLIHomes(func(h string) (string, error) {
		r.adjustThreads(count, false, h)
		r.mu.Lock()
		r.threadsAdjusted[r.homeKey(h)] = true
		r.mu.Unlock()
		return "ok", nil
	})
}

// ---------------------------------------------------------------------------
// status / stop
// ---------------------------------------------------------------------------

// Status returns `jf rt transfer-files --status` text for one CLI home.
func (r *Runner) Status(cliHome string) (string, error) {
	args := []string{"rt", "transfer-files", "--status", r.cfg.JFrog.SourceServerID, r.cfg.JFrog.TargetServerID}
	res, err := r.cli.Run(args, jfrog.RunOptions{Env: makeEnv(cliHome, nil)})
	if err != nil {
		return "", err
	}
	if res.ReturnCode != 0 {
		logx.Warnf("Status check failed: %s", res.Stderr)
		if res.Stderr != "" {
			return res.Stderr, nil
		}
		return "Status failed", nil
	}
	return res.Stdout, nil
}

// StatusAll returns the status for every relevant CLI home.
func (r *Runner) StatusAll() []NamedResult {
	return r.forAllCLIHomes(r.Status)
}

// Stop asks the platform to stop a running transfer for one CLI home.
func (r *Runner) Stop(cliHome string) (string, error) {
	res, err := r.cli.Run([]string{"rt", "transfer-files", "--stop"}, jfrog.RunOptions{Env: makeEnv(cliHome, nil)})
	if err != nil {
		return "", err
	}
	if res.ReturnCode != 0 {
		if res.Stderr != "" {
			return "", fmt.Errorf("%s", res.Stderr)
		}
		return "", fmt.Errorf("Failed to stop transfer-files")
	}
	return res.Stdout, nil
}

// StopAll stops transfers in every relevant CLI home.
func (r *Runner) StopAll() []NamedResult {
	return r.forAllCLIHomes(func(h string) (string, error) {
		out, err := r.Stop(h)
		if err != nil {
			return "", err
		}
		if out == "" {
			out = "stopped"
		}
		return out, nil
	})
}

// ---------------------------------------------------------------------------
// launching transfers
// ---------------------------------------------------------------------------

func (r *Runner) prepareTransfer(repos []string, cliHome string, dryRun bool, active int) ([]string, map[string]string) {
	key := r.homeKey(cliHome)
	r.mu.Lock()
	done := r.threadsAdjusted[key]
	r.mu.Unlock()
	if !done {
		r.adjustThreads(r.effectiveThreads(active), dryRun, cliHome)
		if !dryRun {
			r.mu.Lock()
			r.threadsAdjusted[key] = true
			r.mu.Unlock()
		}
	} else {
		logx.Debugf("Threads already set for %s, skipping (preserves mid-run override)", key)
	}
	args := r.BuildTransferArgs(repos)
	env := r.transferEnv(cliHome)
	logx.Debugf("Transfer args: %v", args)
	logx.Debugf("Environment: JFROG_CLI_LOG_LEVEL=%s, JFROG_CLI_HOME_DIR=%s", r.cfg.Transfer.CLILogLevel, orNA(cliHome))
	return args, env
}

func orNA(s string) string {
	if s == "" {
		return "N/A"
	}
	return s
}

// printDryRun shows what a blocking start would execute (--dry-run).
func (r *Runner) printDryRun(repos []string, cliHome string) {
	args, _ := r.prepareTransfer(repos, cliHome, true, 0)
	fmt.Println("Would execute:")
	fmt.Printf("  Command: %s\n", strings.Join(append([]string{r.cli.Path}, args...), " "))
	fmt.Printf("  Environment: JFROG_CLI_LOG_LEVEL=%s\n", r.cfg.Transfer.CLILogLevel)
	if cliHome != "" {
		fmt.Printf("  Environment: JFROG_CLI_HOME_DIR=%s\n", cliHome)
	}
	fmt.Printf("  Repositories: %s\n", strings.Join(repos, ", "))
}

func (r *Runner) startBackground(repos []string, cliHome string, out io.Writer, active int) (*jfrog.Proc, error) {
	args, env := r.prepareTransfer(repos, cliHome, false, active)
	proc, err := r.cli.Start(args, jfrog.StartOptions{Env: env, Dir: cliHome, Stdout: out, Stderr: out})
	if err != nil {
		return nil, err
	}
	logx.Infof("Background transfer launched: PID=%d, repos=%v", proc.Pid, repos)
	return proc, nil
}

// perRepoProc is one running per_repo transfer.
type perRepoProc struct {
	logFile string
	proc    *jfrog.Proc
	fh      *os.File
}

func (r *Runner) startPerRepo(repo, runDir string, active int) (*perRepoProc, error) {
	cliHome, err := r.cliHomeDir(repo)
	if err != nil {
		return nil, err
	}
	logFile := filepath.Join(runDir, "logs", repo+".log")
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		return nil, err
	}
	fh, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	touch(logFile)
	proc, err := r.startBackground([]string{repo}, cliHome, fh, active)
	if err != nil {
		fh.Close()
		return nil, err
	}
	return &perRepoProc{logFile: logFile, proc: proc, fh: fh}, nil
}

func (p *perRepoProc) kill() {
	p.proc.Kill()
	if p.fh != nil {
		p.fh.Close()
		p.fh = nil
	}
}

func (p *perRepoProc) closeLog() {
	if p.fh != nil {
		p.fh.Close()
		p.fh = nil
	}
}

// singleProc is the running combined single_command transfer.
type singleProc struct {
	logFile string
	proc    *jfrog.Proc
	done    chan struct{} // closed when the demux goroutine has drained & closed all files
}

// startSingleCommand launches ONE transfer for all repos as a monitored
// background process; its merged stdout+stderr goes through a demultiplexer
// that writes logs/transfer.log and logs/<repo>.log.
func (r *Runner) startSingleCommand(repos []string, runDir string) (*singleProc, error) {
	logFile := filepath.Join(runDir, "logs", "transfer.log")
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		return nil, err
	}
	combined, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	touch(logFile)
	pr, pw, err := os.Pipe()
	if err != nil {
		combined.Close()
		return nil, err
	}
	proc, err := r.startBackground(repos, "", pw, 0)
	pw.Close() // the child holds its own copy
	if err != nil {
		pr.Close()
		combined.Close()
		return nil, err
	}
	logx.Infof("Single-command transfer launched: PID=%d, repos=%d", proc.Pid, len(repos))
	done := make(chan struct{})
	go func() {
		defer close(done)
		demux(pr, combined, runDir, repos)
	}()
	return &singleProc{logFile: logFile, proc: proc, done: done}, nil
}

// demux tees the CLI's raw output into the combined log and, best-effort, into
// the log of whichever repo is currently active (found via repoLogMarkerRE).
// Lines before the first marker (connectivity checks, version banners) are
// job-wide and only go to the combined log. Owns and closes combined and every
// per-repo file once in reaches EOF.
func demux(in *os.File, combined *os.File, runDir string, repos []string) {
	defer in.Close()
	defer combined.Close()
	repoSet := make(map[string]bool, len(repos))
	for _, r := range repos {
		repoSet[r] = true
	}
	handles := map[string]*os.File{}
	defer func() {
		for _, f := range handles {
			f.Close()
		}
	}()
	current := ""
	br := newLineReader(in)
	for {
		line, err := br.ReadLine()
		if line != "" {
			combined.WriteString(line)
			if m := repoLogMarkerRE.FindStringSubmatch(line); m != nil && repoSet[m[1]] {
				current = m[1]
			}
			if current != "" {
				fh := handles[current]
				if fh == nil {
					f, oerr := os.OpenFile(filepath.Join(runDir, "logs", current+".log"),
						os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
					if oerr != nil {
						logx.Errorf("single_command log demultiplexer cannot open log for %s: %v", current, oerr)
					} else {
						fh = f
						handles[current] = f
					}
				}
				if fh != nil {
					fh.WriteString(line)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *singleProc) joinDemux(timeout time.Duration) {
	select {
	case <-s.done:
	case <-time.After(timeout):
	}
}

func (s *singleProc) killAndJoin() {
	s.proc.Kill()
	s.joinDemux(10 * time.Second)
}

// touch resets a log's mtime to "now". Logs are opened in append mode, so after
// a restart the file keeps the previous (stale) mtime and the stuck detector
// would immediately declare the brand-new process stuck.
func touch(path string) {
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

// checkStuck is true when the log's mtime is older than stuck_timeout_seconds.
func (r *Runner) checkStuck(logFile string) bool {
	st, err := os.Stat(logFile)
	if err != nil {
		return false
	}
	return time.Since(st.ModTime()).Seconds() > float64(r.cfg.Transfer.StuckTimeoutSeconds)
}

// isAuthFailure reports whether a per-repo log shows a 401 on the access token
// (stale/expired token in an isolated CLI home).
func isAuthFailure(logFile string) bool {
	b, err := os.ReadFile(logFile)
	if err != nil {
		return false
	}
	s := strings.ToLower(string(b))
	return strings.Contains(s, "401") && strings.Contains(s, "authentication token")
}

// ---------------------------------------------------------------------------
// per_repo mode
// ---------------------------------------------------------------------------

func (r *Runner) runPerRepo(repos []string, runDir string, endTime float64, dryRun bool, stopRequested func() bool) (*Result, error) {
	logx.Debugf("=== runPerRepo: Starting (repos=%d, end_time=%v, dry_run=%t)", len(repos), endTime, dryRun)
	if dryRun {
		logx.Infof("Would run %d repos in per-repo mode with batch_size=%d", len(repos), r.cfg.Transfer.BatchSize)
		now := r.now()
		return &Result{Status: "dry_run", StartedAt: now, EndedAt: now, Repos: repos, RunDir: runDir,
			Message: "Dry run - per-repo mode"}, nil
	}
	startedAt := r.now()

	// Bootstrap + pre-check the first repo's CLI home.
	firstHome, err := r.cliHomeDir(repos[0])
	if err != nil {
		return nil, err
	}
	if firstHome != "" {
		if err := r.bootstrapCLIHome(firstHome); err != nil {
			return nil, err
		}
	}
	ok, out, err := r.RunPrechecks(repos[:1], firstHome)
	if err != nil {
		return nil, err
	}
	if !ok && firstHome != "" {
		logx.Warnf("Pre-flight check failed from isolated CLI home %s — deleting and re-bootstrapping with fresh server configs", firstHome)
		_ = os.RemoveAll(firstHome)
		if firstHome, err = r.cliHomeDir(repos[0]); err != nil {
			return nil, err
		}
		if err := r.bootstrapCLIHome(firstHome); err != nil {
			return nil, err
		}
		if ok, out, err = r.RunPrechecks(repos[:1], firstHome); err != nil {
			return nil, err
		}
	}
	if !ok {
		return &Result{Status: "prechecks_failed", StartedAt: startedAt, EndedAt: r.now(), Repos: repos, RunDir: runDir,
			Message: "Pre-flight connectivity check failed. Output:\n" + out}, nil
	}
	if firstHome != "" {
		r.syncCLIConfigToAllHomes(firstHome, repos)
	}

	var completed, failed []string
	procs := map[string]*perRepoProc{}
	maxRestarts := r.cfg.Transfer.MaxRestarts
	restartCounts := map[string]int{}
	for _, repo := range repos {
		restartCounts[repo] = 0
	}

	batchSize := r.cfg.Transfer.BatchSize
	if batchSize < 1 {
		batchSize = 1
	}
	var batches [][]string
	for i := 0; i < len(repos); i += batchSize {
		end := i + batchSize
		if end > len(repos) {
			end = len(repos)
		}
		batches = append(batches, repos[i:end])
	}
	effective := r.effectiveThreads(batchSize)
	capText := "unlimited"
	if mt := r.cfg.Transfer.MaxTotalThreads; mt != nil && *mt != 0 {
		capText = strconv.Itoa(*mt)
	}
	logx.Infof("Running %d repos in %d batches (batch_size=%d, threads=%d/repo, max_total=%s, adaptive=%s)",
		len(repos), len(batches), batchSize, effective, capText, boolText(r.cfg.Transfer.AdaptiveThreads))

	stopped := false
	poll := time.Duration(r.cfg.Transfer.PollIntervalSeconds) * time.Second
	isFailed := func(repo string) bool {
		for _, f := range failed {
			if f == repo {
				return true
			}
		}
		return false
	}

	for bi, batch := range batches {
		batchIdx := bi + 1
		if stopRequested != nil && stopRequested() {
			logx.Infof("Stop requested, skipping remaining batches")
			stopped = true
			break
		}
		logx.Infof("Processing batch %d/%d: %v", batchIdx, len(batches), batch)

		for _, repo := range batch {
			p, err := r.startPerRepo(repo, runDir, len(batch))
			if err != nil {
				logx.Errorf("Failed to start transfer for %s: %v", repo, err)
				failed = append(failed, repo)
				continue
			}
			procs[repo] = p
			logx.Infof("Launched transfer for %s (PID=%d)", repo, p.proc.Pid)
		}

		var active []string
		for _, repo := range batch {
			if !isFailed(repo) {
				active = append(active, repo)
			}
		}
		iteration := 0
		for len(active) > 0 {
			iteration++
			logx.Debugf("Batch %d monitor iteration %d: %d active (%v)", batchIdx, iteration, len(active), active)

			if stopRequested != nil && stopRequested() {
				logx.Infof("Stop requested, killing active transfers in batch")
				for _, repo := range active {
					r.cleanupRepo(repo, procs)
				}
				stopped = true
				break
			}
			if endTime != 0 && r.now() >= endTime {
				logx.Infof("End time reached, killing remaining transfers")
				for _, repo := range active {
					r.cleanupRepo(repo, procs)
				}
				break
			}

			var still []string
			for _, repo := range active {
				p := procs[repo]
				if p == nil {
					continue
				}
				if rc, done := p.proc.Poll(); done {
					p.closeLog()
					if rc == 0 {
						completed = append(completed, repo)
						logx.Infof("Transfer completed for %s (exit code 0)", repo)
						continue
					}
					cliHome, _ := r.cliHomeDir(repo)
					if cliHome != "" && isAuthFailure(p.logFile) && restartCounts[repo] < maxRestarts {
						restartCounts[repo]++
						logx.Warnf("Transfer for %s failed with auth error (401) — re-syncing CLI config and retrying (attempt %d/%d)",
							repo, restartCounts[repo], maxRestarts)
						r.syncCLIConfigToAllHomes(firstHome, []string{repo})
						r.mu.Lock()
						delete(r.threadsAdjusted, cliHome)
						r.mu.Unlock()
						np, err := r.startPerRepo(repo, runDir, len(active))
						if err != nil {
							logx.Errorf("Auth-retry restart failed for %s: %v", repo, err)
							failed = append(failed, repo)
						} else {
							procs[repo] = np
							still = append(still, repo)
						}
					} else {
						logx.Errorf("Transfer failed for %s (exit code %d). Check the per-repo log at runs/<timestamp>/logs/%s.log for details.",
							repo, rc, repo)
						failed = append(failed, repo)
					}
					continue
				}

				// still running: stuck?
				if r.checkStuck(p.logFile) {
					if restartCounts[repo] < maxRestarts {
						restartCounts[repo]++
						logx.Warnf("Transfer for %s appears stuck, restarting (attempt %d/%d)", repo, restartCounts[repo], maxRestarts)
						r.cleanupRepo(repo, procs)
						np, err := r.startPerRepo(repo, runDir, len(active))
						if err != nil {
							logx.Errorf("Restart failed for %s: %v", repo, err)
							failed = append(failed, repo)
						} else {
							procs[repo] = np
							still = append(still, repo)
						}
					} else {
						if maxRestarts == 0 {
							logx.Errorf("Transfer for %s appears stuck; automatic restarts are disabled (transfer.max_restarts: 0)", repo)
						} else {
							logx.Errorf("Transfer for %s stuck, max restarts reached", repo)
						}
						r.cleanupRepo(repo, procs)
						failed = append(failed, repo)
					}
					continue
				}
				still = append(still, repo)
			}

			// Adaptive redistribution: boost threads for the remaining repos.
			if len(still) > 0 && len(still) < len(active) && r.cfg.Transfer.AdaptiveThreads &&
				r.cfg.Transfer.MaxTotalThreads != nil && *r.cfg.Transfer.MaxTotalThreads != 0 {
				newThreads := r.effectiveThreads(len(still))
				logx.Infof("Adaptive threads: %d repos finished, boosting remaining %d repos to %d threads each",
					len(active)-len(still), len(still), newThreads)
				for _, repo := range still {
					home, _ := r.cliHomeDir(repo)
					r.adjustThreads(newThreads, false, home)
				}
			}

			active = still
			if len(active) > 0 {
				logx.Debugf("Batch %d: %d repos still running, sleeping %ds", batchIdx, len(active), r.cfg.Transfer.PollIntervalSeconds)
				r.sleep(poll)
			}
		}
		logx.Infof("Batch %d/%d finished", batchIdx, len(batches))
		if stopped {
			break
		}
	}

	for repo := range procs {
		r.cleanupRepo(repo, procs)
	}

	endedAt := r.now()
	status := "partial"
	switch {
	case stopped:
		status = "stopped"
	case len(failed) == 0:
		status = "completed"
	}
	msg := fmt.Sprintf("Completed: %d, Failed: %d", len(completed), len(failed))
	if len(failed) > 0 {
		logx.Errorf("The following repositories failed: %s. %s", strings.Join(failed, ", "), util.HintScenarioA)
	}
	logx.Debugf("Total time: %.1fs, Status: %s, %s", endedAt-startedAt, status, msg)
	return &Result{Status: status, StartedAt: startedAt, EndedAt: endedAt, Repos: repos, RunDir: runDir, Message: msg}, nil
}

func boolText(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func (r *Runner) cleanupRepo(repo string, procs map[string]*perRepoProc) {
	if p, ok := procs[repo]; ok {
		p.kill()
		delete(procs, repo)
	}
}

// ---------------------------------------------------------------------------
// entry point: both modes
// ---------------------------------------------------------------------------

// RunAndMonitor runs the configured mode to completion. endTime is epoch
// seconds (0 = none). stopRequested is polled to honour `stop`.
func (r *Runner) RunAndMonitor(runDir string, endTime float64, dryRun bool, stopRequested func() bool) (*Result, error) {
	logx.Debugf("=== RunAndMonitor: Starting (run_dir=%s, end_time=%v, dry_run=%t)", runDir, endTime, dryRun)
	repos, err := repolist.Load(r.cfg.Transfer.IncludeReposFile, r.cfg.Transfer.IncludeReposInline)
	if err != nil {
		return nil, err
	}
	preview := repos
	if len(preview) > 5 {
		preview = preview[:5]
	}
	logx.Debugf("Loaded %d repositories: %v", len(repos), preview)

	if r.cfg.Transfer.Mode == "per_repo" {
		return r.runPerRepo(repos, runDir, endTime, dryRun, stopRequested)
	}

	if dryRun {
		fmt.Printf("Would run transfer in directory: %s\n", runDir)
		fmt.Printf("Would monitor with poll interval: %ds\n", r.cfg.Transfer.PollIntervalSeconds)
		if endTime != 0 {
			sec := int64(endTime)
			fmt.Printf("Would stop at: %s\n", time.Unix(sec, 0).Format("2006-01-02 15:04:05"))
		}
		r.printDryRun(repos, "")
		return &Result{Status: "dry_run", StartedAt: r.now(), EndedAt: r.now(), Repos: repos, RunDir: runDir,
			Message: "Dry run - no actual transfer executed"}, nil
	}

	startedAt := r.now()
	ok, out, err := r.RunPrechecks(repos, "")
	if err != nil {
		return nil, err
	}
	if !ok {
		return &Result{Status: "prechecks_failed", StartedAt: startedAt, EndedAt: r.now(), Repos: repos, RunDir: runDir,
			Message: "Pre-flight connectivity check failed. Output:\n" + out}, nil
	}

	poll := time.Duration(r.cfg.Transfer.PollIntervalSeconds) * time.Second
	maxRestarts := r.cfg.Transfer.MaxRestarts
	restartCount := 0
	status := "completed"
	message := "Transfer completed"

	sp, err := r.startSingleCommand(repos, runDir)
	if err != nil {
		return nil, err
	}

loop:
	for {
		if stopRequested != nil && stopRequested() {
			logx.Infof("Stop requested, killing single-command transfer")
			sp.killAndJoin()
			status, message = "stopped", "Transfer stopped by user"
			break loop
		}
		if endTime != 0 && r.now() >= endTime {
			logx.Infof("End time reached (%s), stopping transfer...", time.Unix(int64(endTime), 0).Format("2006-01-02 15:04:05"))
			if _, err := r.Stop(""); err != nil {
				logx.Warnf("stop() failed while enforcing end_time: %v", err)
			}
			sp.killAndJoin()
			status, message = "completed", "Transfer stopped due to end_time"
			break loop
		}
		if rc, done := sp.proc.Poll(); done {
			sp.joinDemux(10 * time.Second)
			if rc == 0 {
				logx.Infof("Transfer completed (exit code 0)")
			} else {
				status = "partial"
				message = fmt.Sprintf("Transfer failed (exit code %d). Check the log at %s for details.", rc, sp.logFile)
				logx.Errorf("%s %s", message, util.HintScenarioA)
			}
			break loop
		}
		if r.checkStuck(sp.logFile) {
			if restartCount < maxRestarts {
				restartCount++
				logx.Warnf("Transfer appears stuck (no log activity for over %ds), restarting (attempt %d/%d)",
					r.cfg.Transfer.StuckTimeoutSeconds, restartCount, maxRestarts)
				sp.killAndJoin()
				if sp, err = r.startSingleCommand(repos, runDir); err != nil {
					return nil, err
				}
				continue
			}
			sp.killAndJoin()
			status = "partial"
			if maxRestarts == 0 {
				logx.Errorf("Transfer appears stuck (no log activity for over %ds); automatic restarts are disabled (transfer.max_restarts: 0)",
					r.cfg.Transfer.StuckTimeoutSeconds)
				message = fmt.Sprintf("Transfer stuck (automatic restarts disabled). Check the log at %s for details.", sp.logFile)
			} else {
				logx.Errorf("Transfer stuck, max restarts (%d) reached", maxRestarts)
				message = fmt.Sprintf("Transfer stuck after %d restart attempts. Check the log at %s for details.", maxRestarts, sp.logFile)
			}
			break loop
		}
		r.sleep(poll)
	}

	endedAt := r.now()
	logx.Debugf("Total time: %.1fs, Status: %s, %s", endedAt-startedAt, status, message)
	res := &Result{Status: status, StartedAt: startedAt, EndedAt: endedAt, Repos: repos, RunDir: runDir, Message: message}
	if err := state.WriteSummary(runDir, state.Summary{
		Status: res.Status, StartedAt: res.StartedAt, EndedAt: res.EndedAt, Repos: res.Repos, Message: res.Message,
	}); err != nil {
		logx.Warnf("Could not write summary.json: %v", err)
	}
	return res, nil
}
