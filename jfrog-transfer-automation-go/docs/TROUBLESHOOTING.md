# Troubleshooting Guide

Common issues and solutions for `jfrog-transfer-automation`, a single static binary that drives the JFrog CLI (`jf`) to run `transfer-files` delta syncs and comparison reports.

Related docs: [QUICKSTART.md](QUICKSTART.md) | [INSTALL.md](INSTALL.md) | [SCHEDULER_GUIDE.md](SCHEDULER_GUIDE.md) | [MODES.md](MODES.md) | [CREATED_VS_DOWNLOADED_AFTER.md](CREATED_VS_DOWNLOADED_AFTER.md) | [../README.md](../README.md) | [../config.sample.yaml](../config.sample.yaml)

In this guide `runs/` stands for your `report.output_dir` (default `./runs`, resolved relative to the directory that contains `config.yaml`) and `<timestamp>` for a run folder named `YYYYMMDD_HHMMSS` (UTC).

## Where to Look First

| What | Location |
|------|----------|
| Orchestration log for a run (DEBUG level, rotates at `logging.max_size_mb` (default 10 MB), keeps `logging.backup_count` copies (default 5): `run.log.1` to `run.log.5`; the oldest copy is deleted once the limit is exceeded) | `runs/<timestamp>/run.log` |
| Raw JFrog CLI output per repo | `runs/<timestamp>/logs/<repo>.log` |
| Combined JFrog CLI output (`single_command` mode only) | `runs/<timestamp>/logs/transfer.log` |
| Per-run result | `runs/<timestamp>/summary.json` |
| Current run state | `runs/current_run.json` |
| Last successful run / next scheduled run | `runs/last_run_time.json`, `runs/next_scheduled_run.json` |
| Cross-process lock | `runs/.lock` |
| Output of `--background` launches | `runs/background.log` |
| Report output | `runs/<timestamp>/reports/` |

Log lines look like `2026-07-01 01:00:03 INFO Running pre-flight connectivity check (--prechecks)...`. Add `--verbose` to any command to print DEBUG lines to the console as well (they are always written to `run.log`).

Every command except `version` needs `--config <file>`. Run `jfrog-transfer-automation --help` for the full command list.

## Installation and Binary Issues

### `command not found` or wrong command runs

**Problem**: The shell cannot find `jfrog-transfer-automation`, or runs a different program of the same name.

**Solution**:
```bash
which -a jfrog-transfer-automation     # lists every match on PATH, in order
jfrog-transfer-automation version      # confirms which build you are running
```
- If nothing is listed, put the binary in a directory on `PATH` or call it by full path (see [INSTALL.md](INSTALL.md)).
- If several are listed, the first one wins. Remove or rename the stale copy, or call the one you want by absolute path.
- On Windows use `where.exe jfrog-transfer-automation`.

### macOS: "cannot be opened because the developer cannot be verified" / process is killed

**Problem**: Gatekeeper quarantines binaries downloaded through a browser.

**Solution**:
```bash
xattr -d com.apple.quarantine ./jfrog-transfer-automation
chmod +x ./jfrog-transfer-automation
```
Binaries fetched with `curl` normally carry no quarantine attribute.

### Windows: SmartScreen warning or the `.exe` disappears

**Problem**: SmartScreen blocks an unsigned executable, or antivirus quarantines it.

**Solution**:
- SmartScreen: choose **More info**, then **Run anyway**, or right-click the file, open **Properties** and tick **Unblock**.
- Antivirus: restore the file from quarantine and add an exclusion for the install folder and for your `runs/` folder. Verify the download against `checksums.txt` from the release before trusting it.

### Error: "JFrog CLI executable "jf" was not found"

**Problem**: The tool shells out to `jf` and cannot find it. The full message reads `JFrog CLI executable "jf" was not found: install it from https://jfrog.com/getcli/ or set jfrog.jfrog_cli_path in config.yaml`.

**Solution**:
- Check `jf --version` in the same shell/service account that runs the tool. Services and cron jobs often have a shorter `PATH` than your login shell.
- Install the JFrog CLI, or set the full path in config:
  ```yaml
  jfrog:
    jfrog_cli_path: "/usr/local/bin/jf"
  ```

## Authentication Issues

### Error: "Server ID '<id>' not found in JFrog CLI configuration."

**Problem**: `jfrog.source_server_id` or `jfrog.target_server_id` does not exist in the JFrog CLI config. The message also lists the available server IDs and ends with `To add this server, run: jf c add <id>`.

**Solution**:
1. List configured servers: `jf c show`
2. Add the missing one: `jf c add <server-id>`
3. Verify: `jf c export <server-id>`
4. Re-run `jfrog-transfer-automation validate --config config.yaml`

### Error: "Failed to export JFrog CLI config for server ID '<id>'" or "Incomplete server config"

**Problem**: `jf c export` failed or returned a config without a URL or access token (the message names what is missing).

**Solution**:
- Check that `jf c export <server-id>` works manually.
- Re-add the server with `jf c add <server-id>` (it needs a URL and an access token).
- As an alternative, set `jfrog.source_url` / `jfrog.target_url` and `jfrog.source_access_token` / `jfrog.target_access_token` in the config (or the `JFROG_SOURCE_ACCESS_TOKEN` / `JFROG_TARGET_ACCESS_TOKEN` environment variables).

### TLS errors / self-signed certificates

**Problem**: `x509: certificate signed by unknown authority` from the tool's own API calls (storage info, repository listing), or certificate errors in the `jf` output of a transfer.

**Solution**:
- The tool's own HTTP calls: set `jfrog.verify_ssl: false` for a lab or self-signed instance, or keep `true` and trust the CA by pointing `SSL_CERT_FILE` at a PEM bundle that contains it (or installing the CA in the OS trust store).
- The `jf` process: `jfrog.verify_ssl` does not change how `jf` behaves. `jf` trusts certificates placed in `~/.jfrog/security/certs/` (the default CLI home). Place your CA or self-signed certificate there (see the JFrog CLI documentation).
- With `transfer.jfrog_cli_home_strategy: "per_repo_isolated"`, the tool automatically copies the files in the default home's `security/certs/` into each isolated CLI home (it never overwrites existing files). You will see `Copied N trusted certificate(s) into CLI home <path>` in `run.log`. If a certificate was added to `~/.jfrog/security/certs/` after the isolated homes were created, the next run copies it.

## Transfer Issues

### Pre-flight connectivity check failed (`prechecks_failed`)

**Problem**: When `transfer.skip_prechecks` is `false` (the default is `true`), the tool runs `jf rt transfer-files --prechecks` before the transfer. If it fails, no transfer is attempted, no report is generated, the run exits with code 1 and `current_run.json` shows `"status": "prechecks_failed"`. The log contains `Pre-flight check FAILED (exit code N)` followed by the full `--prechecks` output, and then `Transfer aborted — pre-flight connectivity check failed.`

**Common causes**:
- An older JFrog CLI/Artifactory that still **needs the data-transfer plugin** on the source (current CLI versions do not; see [INSTALL.md](INSTALL.md#data-transfer-plugin-older-jfrog-cli-versions))
- Network connectivity between source and target is **blocked** (firewall, proxy)
- The access token **lacks the required permissions** (admin) on source or target
- A **server ID is misconfigured** in the JFrog CLI
- (`per_repo_isolated` only) an isolated CLI home has **stale or incomplete server configs**, for example because the token was rotated after the home was bootstrapped

**Auto-healing** (`per_repo_isolated` mode): the tool keeps the isolated CLI homes in sync.

1. **Config-copy bootstrap**: the first repo's CLI home is created by `jf c export` / `jf c import` from `~/.jfrog` and validated with the pre-flight check. Its `jfrog-cli.conf*` files are then copied to every other repo's home (`Synced CLI config from <home> to N other CLI home(s)`).
2. **Pre-flight re-bootstrap**: if the pre-flight check fails from an isolated home, that home is deleted and re-bootstrapped from `~/.jfrog`, and the check is retried (`Pre-flight check failed from isolated CLI home ... deleting and re-bootstrapping`).
3. **Transfer auth-retry**: if a per-repo transfer fails with a `401` authentication error in its log, the validated config is re-copied and the repo is retried (`failed with auth error (401) — re-syncing CLI config and retrying`).

If the retry also fails, the error is reported.

**Diagnosis steps**:

```bash
# 1. Verify the default CLI home works (this is what the tool exports from)
jf c show <source-server-id>
jf c show <target-server-id>

# 2. Run the precheck manually from the default CLI home
jf rt transfer-files <source-server-id> <target-server-id> \
    --include-repos "<any-repo>" --prechecks

# 3. If step 2 passes but the tool still fails, an isolated CLI home may be stale.
#    Delete the isolated homes and re-run (they are re-created automatically;
#    note this also discards per-repo transfer state kept in those homes):
rm -rf runs/cli_homes/
jfrog-transfer-automation run-once --config config.yaml --verbose

# 4. To test from a specific isolated CLI home:
JFROG_CLI_HOME_DIR=runs/cli_homes/<repo> \
    jf rt transfer-files <source-server-id> <target-server-id> \
    --include-repos "<repo>" --prechecks
```

**Solution**: if the default CLI home's precheck passes (step 2), re-run `run-once`; the config-copy bootstrap propagates fresh credentials. If the default home also fails, fix the connectivity or permission problem first.

### Error: "Files transfer is already running"

**Problem**: With `transfer.mode: "per_repo"` and `transfer.jfrog_cli_home_strategy: "default"`, concurrent repo transfers share one CLI home (`~/.jfrog`). The JFrog CLI allows only **one** active `transfer-files` session per CLI home, so the second and later repos of a batch fail immediately with:

```
[Error] Files transfer is already running
```

**Solution**: always pair `per_repo` with `per_repo_isolated`:

```yaml
transfer:
  mode: "per_repo"
  jfrog_cli_home_strategy: "per_repo_isolated"   # required for per_repo mode
```

Each repo then gets its own `JFROG_CLI_HOME_DIR` under `<output_dir>/cli_homes/<repo>/`, so parallel transfers never contend for the same session. If a stale session remains from an earlier failure, stop it:

```bash
jfrog-transfer-automation stop --config config.yaml
# or manually, for the default CLI home:
JFROG_CLI_HOME_DIR=~/.jfrog jf rt transfer-files --stop
```

The same message can also appear if a transfer started by hand (or by another tool) is still running against the same CLI home. Check with `jfrog-transfer-automation status --config config.yaml`. See [MODES.md](MODES.md) for how the two modes differ.

### Transfer fails immediately

**Problem**: `jf rt transfer-files` exits with an error right after launch.

**Solution**:
- Verify the JFrog CLI is on `PATH` (or `jfrog.jfrog_cli_path` is correct): `jf --version`
- Check the server IDs are correct and reachable
- Run the failing repo manually: `jf rt transfer-files <source-server-id> <target-server-id> --include-repos "<repo>"`
- Check permissions for transfer operations
- Review `runs/<timestamp>/run.log` and `runs/<timestamp>/logs/<repo>.log`

### Transfer appears stuck

**Problem**: A transfer does not progress. Stuck detection (`transfer.stuck_timeout_seconds`, default 600) applies to **both** `transfer.mode` values. Progress is measured by the modification time of the raw CLI output log; when it has not changed for `stuck_timeout_seconds`, the tool kills and restarts the transfer, up to `transfer.max_restarts` times (default 3; `0` disables automatic restarts).

| | `per_repo` | `single_command` |
|---|---|---|
| What gets restarted | Only the stuck repo; others in the batch keep running | The **entire** combined transfer (`--include-repos` is re-invoked with **all** repos from the top of the list) |
| What is checked for staleness | That repo's `logs/<repo>.log` | The combined `logs/transfer.log` |
| Detection accuracy | Each repo is isolated | Still accurate: repos in `--include-repos` are transferred one at a time, in list order, so a hang in the active repo goes stale with nothing else running to mask it |
| Diagnosing which repo hung | The repo name is in the file name | `logs/<repo>.log` is also written per repo (split out of the combined stream using the CLI's own per-repo phase markers); cross-check `logs/transfer.log` if a per-repo file looks incomplete |

Log lines to look for: `Transfer for <repo> appears stuck, restarting (attempt N/<max_restarts>)` (`per_repo`), `Transfer appears stuck (no log activity for over Ns), restarting (attempt N/<max_restarts>)` (`single_command`), and finally `... stuck, max restarts reached` (or `automatic restarts are disabled (transfer.max_restarts: 0)` when it is 0), after which the run is marked `"partial"`.

If you want a restart scoped to one repo instead of the whole list, switch to `per_repo` with `per_repo_isolated` (see [MODES.md](MODES.md)).

**Solution**:
- Check the `stuck_timeout_seconds` value. Very large repos can legitimately be quiet for a long time; raise it if the tool restarts healthy transfers.
- Review `logs/<repo>.log` (both modes) or `logs/transfer.log` (`single_command`) for errors.
- `jfrog-transfer-automation status --config config.yaml` shows the JFrog transfer status.
- Manually: `jf rt transfer-files --status`

### "Run in progress ... Skipping."

**Problem**: Another run holds the lock. The log shows one of `Run in progress (started at <time>). Skipping.`, `Run in progress (status: <status>). Skipping.` or `Run in progress (lock held by another process). Skipping.`; the `scheduler` command prints `Another scheduler or transfer is already running. Exiting.`

**Solution**:
- Wait for the current run to finish, or stop it: `jfrog-transfer-automation stop --config config.yaml`
- Check it is really running: `jfrog-transfer-automation status --config config.yaml`
- If the process crashed and left a stale lock, clear it:
  ```bash
  jfrog-transfer-automation clear-lock --config config.yaml
  ```
  `clear-lock` first checks that no live process holds `runs/.lock` (if one does, it prints a warning and changes nothing), then removes the lock file and resets a `"running"` status in `current_run.json` to `"cleared_stale"`. A `running` status older than 24 hours, or with no lock file, is also cleared automatically at the start of the next run.
- As a last resort remove the files by hand:
  ```bash
  rm ./runs/.lock
  rm ./runs/current_run.json   # optional, resets run state
  ```

## Schedule Issues

See [SCHEDULER_GUIDE.md](SCHEDULER_GUIDE.md) for how the daily-window and continuous modes work.

### Scheduler does not run at the expected time

**Problem**: Scheduled runs do not start.

**Solution**:
- Check `schedule.start_time` is `HH:MM` in 24-hour time. Anything else logs `Invalid time format: <value>`.
- Check `schedule.timezone` is a valid IANA name (an unknown name fails with `unknown timezone "<name>"`) and matches the clock you expect.
- Make sure the scheduler process is running (`ps`, Task Manager, or your service manager). A foreground `scheduler` stops when its terminal closes; use `--background` or a service.
- The log prints `Next scheduled run at <time> (in N seconds)`; `runs/next_scheduled_run.json` holds the same information.
- `Another scheduler or transfer is already running. Exiting.` means a lock is held; see "Run in progress" above.

### Missed runs are not caught up

**Problem**: `catch_up_if_missed: true` but missed windows are not executed.

**Solution**:
- Verify the last run time is tracked in `runs/last_run_time.json`.
- Test with the simulator: `jfrog-transfer-automation simulate-missed --config config.yaml --days-ago 2`. It prints `Found N missed schedule window(s)` and whether catch-up is enabled.
- `catch_up_if_missed` needs `schedule.start_time` and has no effect in continuous mode (`pause_between_runs_minutes`).
- A catch-up that returns `Catch-up transfer returned non-zero exit code` is often because the lock was held by another process.

## Report Generation Issues

### "Storage calculation scheduled" but data is not ready

**Problem**: The report shows incomplete data after the storage calculation call.

**Solution**:
- Increase `report.storage_calculation_wait_seconds` (the tool logs `Waiting N seconds for storage calculation to complete...`). Large instances may need 60 to 120 seconds or more.
- Check the Artifactory logs for calculation progress.

### Report generation fails

**Problem**: API calls fail or return errors. A failed report does not undo the transfer; the log says `The transfer itself completed (status: ...)`. Retry on its own with:

```bash
jfrog-transfer-automation report --config config.yaml
```

**Solution**:
- Verify `source_server_id` / `target_server_id` (or the explicit URL and token overrides) have API access.
- Check network connectivity and proxies (`HTTPS_PROXY` / `NO_PROXY` are honoured by the tool's API calls).
- Certificate problems: see "TLS errors / self-signed certificates" above.
- For HTTP 401 errors see [Scenario B](#scenario-b-storage-calculation-fails-with-401-unauthorized) below.

### Detailed comparison fails

**Problem**: `detailed_comparison: true` but report generation fails.

**Solution**:
- Make sure `repos_file_for_comparison` exists and is readable (error: `Repo list not found: <path>`; an empty file gives `Repo list is empty after filtering`). Relative paths resolve against the directory holding `config.yaml`.
- Verify the repos in the file exist on both source and target.
- Check AQL permissions if `enable_aql_queries: true`.
- Review `run.log` for the specific failure.

## Configuration Issues

### Config file not found

**Problem**: The `--config` path does not exist. The tool logs `Config file not found: <path>` and continues with defaults, which then fails validation (for example `schedule.start_time is required`).

**Solution**:
- Use an absolute path, or one relative to the current directory: `ls -l config.yaml`
- Check the YAML syntax is valid.
- Remember that paths *inside* the config (`output_dir`, `include_repos_file`, ...) are relative to the config file's folder, not to your shell's current directory.

### Invalid config values

**Problem**: Config parsing fails or values are rejected.

**Solution**:
- Validate: `jfrog-transfer-automation validate --config config.yaml`
- Check YAML indentation and syntax (parse errors name the file and line).
- Required: `schedule.start_time` (unless `pause_between_runs_minutes` is set), `jfrog.source_server_id`, `jfrog.target_server_id`.
- `transfer.max_total_threads` must be a positive integer and at least `transfer.batch_size`; `transfer.adaptive_threads` requires `max_total_threads`.

### Background process exits immediately

**Problem**: `--background` prints a PID but the process is no longer running.

**Solution**:
- Read the background log. Its path is printed at launch (`Log: <output_dir>/background.log`): `tail -f runs/background.log`
- Run in the foreground with `--verbose` to see startup errors directly:
  ```bash
  jfrog-transfer-automation run-once --config config.yaml --verbose
  ```
- Verify the PID printed at startup is alive: `ps -p <PID>` (Windows: `tasklist /FI "PID eq <PID>"`).

## Windows-Specific Issues

### Background process does not detach

**Problem**: `--background` does not behave as expected.

**Solution**:
- Check `runs\background.log` and Task Manager for the process.
- Prefer Windows Task Scheduler or a service wrapper for long-lived scheduling.
- Run from a terminal with permission to write to the `output_dir` folder.

### Path issues

**Problem**: File paths do not work on Windows.

**Solution**:
- In YAML, use forward slashes (`C:/data/repos.txt`) or single-quoted backslash paths (`'C:\data\repos.txt'`).
- Quote paths containing spaces.
- Relative paths resolve against the config file's folder.

## Performance Issues

### Transfer is slow

**Problem**: Transfers take longer than expected.

**Solution**:
- Increase `transfer.threads` (watch CPU and network on both sides), or use `jfrog-transfer-automation update-threads --config config.yaml --threads N` to change it for the CLI homes.
- In `per_repo` mode adjust `batch_size`, `max_total_threads` and `adaptive_threads`.
- Check network bandwidth between source and target.
- Review the JFrog CLI logs for bottlenecks.

### Report generation is slow

**Problem**: Reports take a long time.

**Solution**:
- Set `enable_aql_queries: false` if you do not need AQL results (AQL queries are slow).
- Reduce the number of repos in `repos_file_for_comparison`.
- Tune `storage_calculation_wait_seconds`.

## Collecting Logs for JFrog Professional Services

Please collect the artifacts described below. Two common scenarios are covered; use whichever applies (or both). The tool's own error output points here: failed repositories print the hint for Scenario A, and storage-calculation / HTTP errors print the hint for Scenario B.

### Understanding the two log levels

| Setting | What it controls | Where logs appear |
|---------|-----------------|-------------------|
| `--verbose` flag | The **automation tool's own** DEBUG logging: config resolution, API URLs, commands it runs, orchestration decisions | `runs/<timestamp>/run.log` (always DEBUG) and the console |
| `transfer.cli_log_level: "DEBUG"` in config | The **JFrog CLI** process logging: detailed transfer-files protocol messages, upload/download progress, retries | `runs/<timestamp>/logs/<repo>.log` (both modes; in `single_command` mode it is split out of `runs/<timestamp>/logs/transfer.log`, which also always has the full combined output) |

For most issues you need **both**: `--verbose` shows what the tool decided to do, and `cli_log_level: "DEBUG"` shows what the JFrog CLI actually did.

---

### Scenario A: Transfer completes partially — repositories failed (exit code 1)

Repositories whose `jf` process finishes with a non-zero exit code are logged as failed (`The following repositories failed: <repo>, <repo>`) and the run is marked `"partial"` in `current_run.json` and `summary.json`.

**Step 1 — Reproduce with full debug logging**

Set `cli_log_level` to `DEBUG` in your config file:

```yaml
transfer:
  cli_log_level: "DEBUG"   # captures detailed JFrog CLI output per repo
```

Then re-run with `--verbose`:

```bash
jfrog-transfer-automation run-once --config config.yaml --verbose
```

**Step 2 — Collect and send the following**

| # | Artifact | Location / command |
|---|----------|--------------------|
| 1 | **Full run directory** (zip) | `zip -r failed-run.zip runs/<timestamp>/` (Windows: `Compress-Archive -Path runs\<timestamp> -DestinationPath failed-run.zip`) |
| 2 | **Orchestration log** | `runs/<timestamp>/run.log` (plus the rotated `run.log.1`, `run.log.2`, ... if present) |
| 3 | **Raw transfer logs** (especially failed repos) | `runs/<timestamp>/logs/<repo>.log` (both modes); in `single_command` mode also `runs/<timestamp>/logs/transfer.log` (the always-complete combined stream) |
| 4 | **Run summary and state** | `runs/<timestamp>/summary.json` and `runs/current_run.json` |
| 5 | **Config file** (redact tokens) | Your `config.yaml` with any `access_token` values replaced by `***` |
| 6 | **Tool and JFrog CLI versions** | `jfrog-transfer-automation version` and `jf --version` |
| 7 | **Server config check** | `jf c show <source-server-id>` and `jf c show <target-server-id>` |
| 8 | **Manual transfer test** for a failed repo | `jf rt transfer-files <source-server-id> <target-server-id> --include-repos "<failed-repo>"` |

> **Tip:** The raw transfer logs at `runs/<timestamp>/logs/<repo>.log` are the most important files for diagnosing exit-code-1 failures. They contain the raw JFrog CLI output, including error messages, retry attempts and transfer protocol details, at full detail when `cli_log_level` is `"DEBUG"`. In `single_command` mode also check `logs/transfer.log` if a per-repo file looks incomplete; it always has the full combined output.

---

### Scenario B: Storage calculation fails with 401 Unauthorized

This error occurs during report generation when the tool calls `POST /api/storageinfo/calculate` on the source or target Artifactory, which requires **admin-level permissions** on the access token. The log shows `<call> failed: 401 Unauthorized for <url>. The access token may lack admin permissions or has expired.` (other HTTP errors print `HTTP <code>` instead). The report then continues with cached storage data where possible.

**Step 1 — Verify credentials manually**

Run these commands and capture the output:

```bash
# Show configured servers (verify URL and server ID)
jf c show <source-server-id>
jf c show <target-server-id>

# Test the exact API that failed — storageinfo/calculate requires admin permissions
jf rt curl -X POST "/api/storageinfo/calculate" --server-id=<source-server-id>
jf rt curl -X POST "/api/storageinfo/calculate" --server-id=<target-server-id>

# Also test the read-only storage info endpoint
jf rt curl -X GET "/api/storageinfo" --server-id=<source-server-id>
jf rt curl -X GET "/api/storageinfo" --server-id=<target-server-id>

# Test repository listing
jf rt curl -X GET "/api/repositories?type=local" --server-id=<target-server-id>
```

**Step 2 — Reproduce with verbose logging**

`--verbose` is sufficient here (`cli_log_level: "DEBUG"` is not needed because this is an API call made by the tool itself, not a JFrog CLI transfer). You can re-run just the report:

```bash
jfrog-transfer-automation report --config config.yaml --verbose
```

**Step 3 — Collect and send the following**

| # | Artifact | Location / command |
|---|----------|--------------------|
| 1 | **Orchestration log** | `runs/<timestamp>/run.log` (from a `--verbose` run) |
| 2 | **Config file** (redact tokens) | Your `config.yaml` with any `access_token` values replaced by `***` |
| 3 | **Output of `jf c show`** | For both source and target server IDs |
| 4 | **Output of the `jf rt curl` commands** | All commands from Step 1 |
| 5 | **Tool and JFrog CLI versions** | `jfrog-transfer-automation version` and `jf --version` |
| 6 | **Token permissions** | Confirm whether the access token has **admin** scope on the target (and source) instance |

> **Common causes:**
> - The access token works for `transfer-files` but lacks the **admin** privilege required by `storageinfo/calculate`.
> - The token has expired or been rotated since it was added to the CLI config.
> - The URL is a platform URL but the token is scoped to a different instance.

---

## Getting Help

1. Check the logs: `runs/<timestamp>/run.log`
2. Re-run with `--verbose` for detailed output
3. Use `--dry-run` to see what would be executed without running it (`run-once`, `resume`)
4. Review `runs/current_run.json` for run state, and `jfrog-transfer-automation status --config config.yaml`
5. For anything else, collect the items in "Collecting Logs for JFrog Professional Services" above
