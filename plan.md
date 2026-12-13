# JFrog Transfer Sync Automator - Plan

This plan describes the `jfrog-transfer-automation` utility as built in Go (`jfrog-transfer-automation-go/`).

## Goal
A single static binary (Linux, macOS, Windows; amd64 and arm64) that **automates daily delta syncs** using
`jf rt transfer-files` (after the initial multi-TB sync) and **generates and delivers a comparison report** after each run.

Key requirements:
- Configurable daily schedule: **start time** required; **end time** optional; or a continuous run-pause-repeat loop.
- If a run is still active when the next scheduled start occurs, **do not start a new run** (file lock).
- Use the **JFrog CLI configuration** (server IDs) to discover the JPD URL and access token (`jf c export`), with
  environment-variable overrides, and to run CLI commands and REST calls.
- No runtime besides `jf`: no interpreter, no package manager, no shell or `jq`.
- Structured logging, clear error messages with troubleshooting hints, testability, simple release process.

---

## Workflow per run
1. Acquire the run lock (`<output_dir>/.lock`); skip if held.
2. Validate prerequisites: `jf` on `PATH`, both server IDs resolvable, repository list readable, output directory writable.
3. Pre-flight: `jf rt transfer-files <src> <tgt> --prechecks` (unless `transfer.skip_prechecks`); abort with guidance on failure.
4. Transfer:
   - `single_command`: one monitored `jf rt transfer-files --include-repos "a;b;c"` process; its combined log is demultiplexed
     into per-repo logs.
   - `per_repo`: batches of repositories in parallel, each with its own isolated `JFROG_CLI_HOME_DIR`.
   - Thread count is applied with `jf rt transfer-settings` before launch.
5. Monitor: poll the process; restart if the log shows no activity for `stuck_timeout_seconds` (max 3 attempts); on a 401 in
   `per_repo` mode re-sync the CLI config and retry; at `end_time` kill the process and send `--stop`.
6. Report: `POST api/storageinfo/calculate`, `GET api/storageinfo`, `GET api/repositories?type=...` on both servers; write the
   comparison text, `comparison-summary.json`, the storage dumps, and the optional detailed per-repo table (with AQL exclusions).
7. Notify: email (SMTP) or webhook.
8. Release the lock; write `summary.json`, `current_run.json`, `last_run_time.json`.

---

## Architecture
```
jfrog-transfer-automation-go/
  cmd/jfrog-transfer-automation/   main.go (embeds tzdata)
  internal/
    cli/        argument parsing (global flags before or after the subcommand), the 11 commands + version, scheduler loop, background detach
    config/     YAML model, loader, path-resolution rules, timestamp type, env overrides
    jfrog/      `jf` wrapper (run/start processes), `jf c export` parsing, Artifactory REST client
    transfer/   runner (both modes), demux, stuck detection, CLI homes, prechecks, file lock (unix flock / windows exclusive open)
    report/     comparison + detailed report, ordered JSON writer
    notify/     email + webhook
    schedule/   window math, missed windows, DST-safe time handling
    state/      current_run.json, last_run_time.json, next_scheduled_run.json, summary.json
    logx/       console + rotating run.log
    repolist/   repository list loading
  docs/         user guides
  examples/     systemd unit, Windows Task Scheduler script
  config.sample.yaml
```

---

## Configuration (YAML)
Sections: `schedule`, `jfrog`, `transfer`, `report`, `notify`. `config.sample.yaml` documents every key. Notable rules:
- Relative `output_dir` and `repos_file_for_comparison` resolve against the config file's directory.
- `include_repos_file` resolves against the config directory only when set explicitly and written as `./name` or a bare file name.
- `jfrog.*_access_token` can come from `JFROG_SOURCE_ACCESS_TOKEN` / `JFROG_TARGET_ACCESS_TOKEN`.
- Unknown keys produce a warning, not an error.

---

## Commands
`validate`, `run-once`, `status`, `stop`, `resume`, `monitor`, `report`, `scheduler`, `simulate-missed`, `update-threads`, `clear-lock`, `version`.
Global flags: `--config`, `--verbose`, `--dry-run`, `--background`.

---

## Task breakdown (as delivered)
**Phase 1 - Foundations:** module skeleton, config loader and path rules, logging with rotation, state files, locking, schedule math
(including DST), repository list, `jf` wrapper and server-config extraction.

**Phase 2 - Transfer runner:** `jf` command construction, prechecks, CLI-home bootstrap and sync (including trusted certificates),
thread handling, `single_command` with log demultiplexer, `per_repo` with batches, stuck detection, 401 retry, adaptive threads,
end-time stop, resume.

**Phase 3 - Report and notifications:** storage calculation and REST client, basic and detailed comparison, AQL exclusions, email and webhook.

**Phase 4 - CLI and scheduler:** all commands, background detach on every OS, daily-window and continuous scheduler, missed-window
catch-up, `simulate-missed`, stop-aware loop.

**Phase 5 - Quality:** unit tests (config, schedule incl. DST, state, locks, CLI, report golden files, notifications), a fake `jf`
test double for the runner (stuck, restart, 401, demux), `go vet`, `-race`; end-to-end run against a two-Artifactory lab
(see `jfrog-transfer-automation-go/docs/LAB_TESTING.md`).

**Phase 6 - Release:** GoReleaser (`.goreleaser.yaml`) and a `v*` tag workflow that publishes a GitHub Release with six archives and
`checksums.txt`; README sections Building, Releasing, Installing a release; systemd and Windows Task Scheduler examples.

---

## Decisions
- Static binary (`CGO_ENABLED=0`), single dependency (`gopkg.in/yaml.v3`), time zone database embedded.
- Thread count is passed to `jf rt transfer-settings` on stdin (no shell pipe), so it works identically on every OS.
- Isolated CLI homes copy the default home's `security/certs` so private CAs keep working.
- SMTP verifies the server certificate by default; `JFROG_TRANSFER_SMTP_INSECURE_SKIP_VERIFY=1` opts out.
- Releases are git tags `vMAJOR.MINOR.PATCH`; a hyphen (`-rc.1`) marks a pre-release.

## Deliverables checklist
- [x] Binary builds for six platforms with the version baked in.
- [x] `validate`, `run-once`, `status`, `stop`, `resume`, `monitor`, `report`, `scheduler`, `simulate-missed`, `update-threads`, `clear-lock`.
- [x] Both transfer modes, scheduler (daily and continuous), reports, notifications.
- [x] Tests, CI, tag-driven release.
- [x] User documentation under `jfrog-transfer-automation-go/docs/`.
