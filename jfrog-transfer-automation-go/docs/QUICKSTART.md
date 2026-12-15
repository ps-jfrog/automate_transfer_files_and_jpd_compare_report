# Quickstart

`jfrog-transfer-automation` is a single static binary that drives `jf rt transfer-files` between two
Artifactory instances: scheduled or continuous transfer windows, stuck-transfer restarts, a post-transfer
comparison report and optional notifications.

Related documents:

- [INSTALL.md](INSTALL.md): what you need besides the binary (`jf`, server IDs, access tokens, network)
- [MODES.md](MODES.md): details of `single_command` and `per_repo` modes
- [SCHEDULER_GUIDE.md](SCHEDULER_GUIDE.md): daily window, continuous mode, catch-up, services
- [CREATED_VS_DOWNLOADED_AFTER.md](CREATED_VS_DOWNLOADED_AFTER.md): `created_after` / `downloaded_after` filters
- [TROUBLESHOOTING.md](TROUBLESHOOTING.md): common failures and what to collect for support
- [../config.sample.yaml](../config.sample.yaml): every setting with inline comments

## Contents

1. [Prerequisites](#prerequisites)
2. [Five-minute setup](#five-minute-setup)
3. [Configuration](#configuration)
4. [Building the repository list](#building-the-repository-list)
5. [Pre-flight connectivity check](#pre-flight-connectivity-check)
6. [Limiting transfer duration with end_time](#limiting-transfer-duration-with-end_time)
7. [Threads: tuning, caps and adaptive redistribution](#threads)
8. [Commands](#commands)
9. [Running commands alongside a transfer](#running-commands-alongside-a-transfer)
10. [Transfer outcome reference](#transfer-outcome-reference)
11. [Scheduler](#scheduler)
12. [Examples](#examples)

## Prerequisites

- The `jfrog-transfer-automation` binary (see [Installing a release](../README.md#installing-a-release)).
- The JFrog CLI `jf` on `PATH`, with a server ID configured for the source and for the target
  (see [INSTALL.md](INSTALL.md)). `jf c show` lists the configured IDs.

## Five-minute setup

```bash
# 1. Build the repo list (one repo key per line)
jf rt curl -X GET "/api/repositories?type=local" --server-id=<source-server-id> | jq -r '.[] | .key' > repos.txt

# 2. Create the config next to the list
cp config.sample.yaml config.yaml
```

Edit `config.yaml`. The minimum changes are:

```yaml
jfrog:
  source_server_id: "<source-server-id>"
  target_server_id: "<target-server-id>"

transfer:
  include_repos_file: "repos.txt"
  mode: "per_repo"
  jfrog_cli_home_strategy: "per_repo_isolated"

report:
  repos_file_for_comparison: "repos.txt"
```

`repos.txt` must sit next to `config.yaml` (relative paths resolve from the config file's directory).
No `jq`? See [Building the repository list](#building-the-repository-list) for alternatives.

```bash
# 3. Validate, then dry run
jfrog-transfer-automation validate --config config.yaml
jfrog-transfer-automation run-once --config config.yaml --dry-run

# 4. Run (foreground, or detached)
jfrog-transfer-automation run-once --config config.yaml
jfrog-transfer-automation run-once --config config.yaml --background

# 5. From a second terminal while it runs
jfrog-transfer-automation status         --config config.yaml
jfrog-transfer-automation monitor        --config config.yaml --interval 10
jfrog-transfer-automation update-threads --config config.yaml --threads 16
jfrog-transfer-automation stop           --config config.yaml
jfrog-transfer-automation resume         --config config.yaml
jfrog-transfer-automation report         --config config.yaml
```

`validate` resolves both server IDs through `jf` and prints a thread summary:

```
Validating source server: <source-server-id>
  ✓ Source server configured: https://source.example.com/artifactory
Validating target server: <target-server-id>
  ✓ Target server configured: https://target.example.com/artifactory

Thread configuration:
  threads:           256
  batch_size:        4
  max_total_threads: 1024
  adaptive_threads:  False
  effective per-repo: 256 threads
  max total load:    1024 threads

✓ Configuration validation successful!
```

If a server ID is unknown, `validate` lists the IDs that exist and tells you to run `jf c add <id>`.

## Configuration

Copy [../config.sample.yaml](../config.sample.yaml) to `config.yaml`. Settings you leave out take the
defaults in the Go binary. `transfer.filestore` (`false`) and `transfer.skip_prechecks` (`true`) have the same
value in the sample and as defaults; other keys, such as `transfer.threads`, are tuned in the sample and can differ.
Unknown keys produce a warning on stderr and are ignored.

### A typical configuration

Most large migrations use `per_repo` mode with isolated CLI homes:

```yaml
schedule:
  timezone: "America/Los_Angeles"        # IANA timezone
  start_time: "01:00"                    # daily start, 24-hour HH:MM
  end_time: "05:00"                      # optional daily cutoff
  # pause_between_runs_minutes: 60       # continuous mode instead (see Scheduler)

jfrog:
  jfrog_cli_path: "jf"
  source_server_id: "source-server"      # jf config server ID
  target_server_id: "target-server"

transfer:
  include_repos_file: "all_local_repos_in_prod.txt"   # relative to config.yaml
  mode: "per_repo"
  threads: 100                           # worker threads per repo
  batch_size: 4                          # repos transferred in parallel
  max_total_threads: 100                 # global safety cap
  adaptive_threads: true                 # redistribute freed threads
  stuck_timeout_seconds: 600             # restart if no log activity for 10 minutes
  max_restarts: 3                        # automatic restarts of a stuck transfer; 0 disables
  poll_interval_seconds: 60
  jfrog_cli_home_strategy: "per_repo_isolated"
  cli_log_level: "INFO"

report:
  enabled: true
  output_dir: "./runs"
  detailed_comparison: true
  repos_file_for_comparison: "all_local_repos_in_prod.txt"
```

> **Path resolution.** Relative paths in the config are resolved against the directory that contains the
> YAML file, not your shell's working directory. If the config is `/opt/transfer/config.yaml` and
> `output_dir: "./runs"`, output goes to `/opt/transfer/runs/`. This applies to
> `transfer.include_repos_file` (when it is a bare filename or starts with `./`),
> `report.output_dir` and `report.repos_file_for_comparison`. Use absolute paths to bypass it.

### Transfer mode

| Mode | Use it for |
|---|---|
| `single_command` (default) | One `jf rt transfer-files` for all repos; simplest, good for small and medium sets. |
| `per_repo` | One transfer per repo, `batch_size` repos in parallel, per-repo stuck detection and restart. Recommended for large sets. |

```yaml
transfer:
  mode: "per_repo"
  batch_size: 4
  stuck_timeout_seconds: 600
  jfrog_cli_home_strategy: "per_repo_isolated"   # REQUIRED for per_repo
```

> **Important.** Always set `jfrog_cli_home_strategy: "per_repo_isolated"` with `per_repo`. JFrog CLI allows
> only one active transfer session per CLI home, so with the shared `default` home every repo after the first
> in a batch fails with `[Error] Files transfer is already running`.

See [MODES.md](MODES.md) for the full behaviour of each mode.

### Date filters

`transfer.created_after` and `transfer.downloaded_after` (format `YYYY-MM-DDTHH:mm:ss.sssZ`, UTC) limit
what is transferred. If both are set, JFrog CLI uses `created_after`. See
[CREATED_VS_DOWNLOADED_AFTER.md](CREATED_VS_DOWNLOADED_AFTER.md).

### Repository list file format

`include_repos_file` and `repos_file_for_comparison` are plain text files, one repo key per line. Blank
lines are ignored and lines starting with `#` are comments, which is handy for temporarily excluding a repo:

```text
# Production Docker registries
docker-prod-local
docker-staging-local

# Temporarily skip this repo (data migration pending)
# old-maven-local

npm-prod-local
pypi-releases-local
```

Instead of a file you can set `transfer.include_repos_inline` to a YAML list; when it is non-empty the file
is ignored. An empty list or a missing file stops the run with an error.

## Building the repository list

Use `jf` to generate the list from the source Artifactory.

**Local repos, with `jq`:**

```bash
jf rt curl -X GET "/api/repositories?type=local" --server-id=<source-server-id> | \
  jq -r '.[] | .key' >> all_local_repos_in_source.txt
```

**Without `jq`** (any one of these works):

```bash
# grep + cut
jf rt curl -X GET "/api/repositories?type=local" -s --server-id=<source-server-id> | \
  grep '"key"' | cut -d'"' -f4 >> all_local_repos_in_source.txt

# grep + sed
jf rt curl -X GET "/api/repositories?type=local" -s --server-id=<source-server-id> | \
  grep -o '"key" *: *"[^"]*"' | \
  sed -E 's/"key" *: *"([^"]*)"/\1/' >> all_local_repos_in_source.txt

# awk
jf rt curl -X GET "/api/repositories?type=local" -s --server-id=<source-server-id> | \
  awk -F'"key"[[:space:]]*:[[:space:]]*' '{for (i=2; i<=NF; i++) print $i}' | \
  awk -F'"' '{print $2}' >> all_local_repos_in_source.txt
```

**Sort** (recommended for consistency):

```bash
sort -o all_local_repos_in_source.txt all_local_repos_in_source.txt
```

**Exclude specific repos** (for example repos you do not want to move):

```bash
comm -23 <(sort all_local_repos_in_source.txt) \
         <(sort exclude_these_repos.txt) > repos_to_transfer.txt
```

**Federated repos**: use `type=federated`:

```bash
jf rt curl -X GET "/api/repositories?type=federated" --server-id=<source-server-id> | \
  jq -r '.[] | .key' >> all_federated_repos_in_source.txt
sort -o all_federated_repos_in_source.txt all_federated_repos_in_source.txt
```

Then reference the file:

```yaml
transfer:
  include_repos_file: "all_local_repos_in_source.txt"
```

## Pre-flight connectivity check

With `transfer.skip_prechecks: false`, each run starts with `jf rt transfer-files --prechecks`
(in `per_repo` mode it is run once, against the first repo). If it fails, the transfer is **not attempted**:

- no data is transferred and no comparison report is generated;
- `current_run.json` gets `status: "prechecks_failed"` and the command exits with code 1;
- the full `--prechecks` output is logged for diagnosis.

Common causes:

| Cause | Fix |
|---|---|
| Older JFrog CLI that still needs the data-transfer plugin | Upgrade `jf`, or see [INSTALL.md](INSTALL.md#data-transfer-plugin-older-jfrog-cli-versions) |
| Network blocked between source and target | Check firewall and proxy rules, see [INSTALL.md](INSTALL.md#network-requirements) |
| Access token lacks permissions | Use an admin-scoped token |
| Server IDs wrong | `jf c show <server-id>` |
| Stale or incomplete config in an isolated CLI home | Remove `<output_dir>/cli_homes/` and re-run |

Test it by hand with:

```bash
jf rt transfer-files <source-server-id> <target-server-id> --include-repos "<any-repo>" --prechecks
```

**`per_repo_isolated` bootstrap.** With isolated CLI homes the tool bootstraps the **first** repo's home from
your `jf` configuration (`jf c export` / `jf c import`), validates it with `--prechecks`, then copies the
validated `jfrog-cli.conf*` files (and any trusted certificates under `security/certs`) into every other
repo's home, so all repos use identical, known-good credentials. If a repo's transfer fails with a `401`
authentication error, the config is re-synced and that repo is retried (up to `transfer.max_restarts` attempts, default 3). The homes live in
`<output_dir>/cli_homes/<repo>/` and persist between runs, which is what preserves transfer state for delta
sync. You can reset them with `rm -rf runs/cli_homes/` (this also discards their transfer state).

## Limiting transfer duration with end_time

`schedule.end_time` is a daily cutoff. Any run that is still going when the clock passes it, whether started
by `run-once`, `resume` or `scheduler`, is gracefully stopped.

```yaml
schedule:
  start_time: "01:00"
  end_time: "05:00"        # stop transfers at 5:00 AM; null or omitted = no limit
  timezone: "America/Los_Angeles"
```

How it works:

1. When a transfer starts, the tool computes the absolute cutoff from `end_time` in `schedule.timezone`.
2. The monitoring loop checks the clock every iteration (`poll_interval_seconds`).
3. At the cutoff:
   - `per_repo`: active transfer processes in the current batch are killed and remaining batches are skipped.
   - `single_command`: the transfer is a monitored process, so the cutoff is detected mid-transfer;
     `jf rt transfer-files --stop` is sent and the local process is killed.
4. A comparison **report is still generated** (unlike a user-invoked `stop`) and `last_run_time` is updated.
5. The next `run-once`, `resume` or scheduled run continues where this one left off, because JFrog CLI keeps
   per-repo transfer state.

For off-peak-only transfers use `start_time: "01:00"` with `end_time: "05:00"`: the scheduler starts at 1 AM,
stops at 5 AM if unfinished, and resumes the next night.

<a id="threads"></a>
## Threads: tuning, caps and adaptive redistribution

`transfer.threads` is the number of worker threads JFrog CLI uses for each `transfer-files` process (JFrog
CLI's own default is 8; the maximum is 1024). The tool applies it with `jf rt transfer-settings` before each
transfer starts.

> **Watch your source instance.** While transferring, monitor CPU, memory and network on the source
> Artifactory. More threads is faster but heavier. Increase gradually and observe.

**Between runs**: edit `transfer.threads` in `config.yaml`; it takes effect on the next run.

**During a run**: from a new terminal on the same machine, as the same user:

```bash
# Use the value in config.yaml (edit it first)
jfrog-transfer-automation update-threads --config config.yaml

# Or override without editing config.yaml
jfrog-transfer-automation update-threads --config config.yaml --threads 16
```

With `per_repo_isolated` it updates every CLI home under `<output_dir>/cli_homes/*/`:

```
Updating transfer threads to 16 (strategy: per_repo_isolated)
  ✓ libs-release-local: threads set to 16
  ✓ libs-snapshot-local: threads set to 16
  ✓ plugins-release-local: threads set to 16

Successfully updated threads to 16 across 3 CLI home(s).
```

The change takes effect on the next transfer chunk, not on in-flight chunks. A mid-run override is kept for
the rest of that run: later batches and restarts of a stuck repo do not reset threads to the `config.yaml`
value (the config value is applied once per CLI home per run). If no CLI homes exist yet the command prints
`No CLI homes found to update. Have you run a transfer yet?` and exits 1.

### Capping total load: `max_total_threads`

In `per_repo` mode up to `batch_size` processes run in parallel, so the load on the source is
`batch_size` x `threads`. Set a global cap:

```yaml
transfer:
  threads: 256            # desired per-repo threads
  batch_size: 4           # repos in parallel
  max_total_threads: 1024 # safety cap on total concurrent threads
```

```
effective_threads = min(threads, max_total_threads / active_repos_in_batch)
```

| `threads` | `batch_size` | `max_total_threads` | Effective per repo | Total load |
|---|---|---|---|---|
| 256 | 4 | 1024 | 256 | 1024 |
| 512 | 4 | 1024 | 256 (capped) | 1024 |
| 256 | 8 | 1024 | 128 (capped) | 1024 |
| 256 | 4 | *null* | 256 (no cap) | 1024 |
| 8 | 4 | 1024 | 8 (below cap) | 32 |

Set `max_total_threads: null` (or omit it) to disable the cap. `validate` rejects a value below 1 or below
`batch_size`.

### Adaptive redistribution: `adaptive_threads`

When some repos in a batch finish early, the rest would keep their original thread count and leave capacity
unused. With `adaptive_threads: true` the freed threads are handed to the repos still running, keeping the
total near `max_total_threads`. It requires `max_total_threads` (`validate` fails otherwise).

`threads` is the per-repo ceiling and `max_total_threads` the global ceiling; a boost can reach
`min(threads, max_total_threads / active_repos)`. For a boost to have any effect `threads` must be greater than
`max_total_threads / batch_size`.

```yaml
transfer:
  threads: 1024            # per-repo ceiling, high enough to allow boosting
  batch_size: 4
  max_total_threads: 1024  # global ceiling
  adaptive_threads: true
```

| Active repos | Calculation | Per repo | Total | What happened |
|---|---|---|---|---|
| 4 (start) | min(1024, 1024/4) | 256 | 1024 | Batch launched |
| 2 (2 finished) | min(1024, 1024/2) | 512 | 1024 | Threads redistributed |
| 1 (3 finished) | min(1024, 1024/1) | 1024 | 1024 | Full capacity to the last repo |

With `threads: 256` and `max_total_threads: 1024`, `min(256, 1024/2) = 256`: the per-repo ceiling prevents any
boost. Rule of thumb: without adaptive, set `threads` to the desired per-repo count and `max_total_threads` to
the safety cap; with adaptive, set both to the same large value. Redistribution takes effect on the next
chunk.

### Batch behaviour

Repos are split into batches of `batch_size`. **Batches run sequentially**: every repo in a batch must finish
or fail before the next batch starts. There is no backfilling when a repo finishes early; with
`adaptive_threads` the freed capacity goes to the repos still running in that batch.

Example: 12 repos, `batch_size: 8`, `max_total_threads: 80`:

| Phase | Batch | Active repos | Threads/repo | Total | What happens |
|---|---|---|---|---|---|
| 1 | 1 | 8 | 10 | 80 | All 8 launched |
| 2 | 1 | 6 (2 finished) | 13 | 78 | Redistributed to the remaining 6 |
| 3 | 1 | 2 (6 finished) | 40 | 80 | Last 2 get full capacity |
| 4 | 1 | 0 | - | 0 | Batch 1 complete |
| 5 | 2 | 4 | 20 | 80 | Repos 9-12 start |

To start every repo at once set `batch_size` to the number of repos, at the cost of more concurrent processes
on the source.

> **Load multiplier warning.** With `mode: "per_repo"` and `per_repo_isolated`, combined load can reach
> `max_total_threads` (or `batch_size` x `threads` with no cap). Start with a conservative cap and raise it
> only after confirming the source can take it.

## Commands

| Command | What it does |
|---|---|
| `validate` | Check config and resolve both `jf` servers; print the thread summary. |
| `run-once` | One full cycle: lock, transfer, report, notify, state files. |
| `resume` | Like `run-once`, but records `resumed_at`; does not update `last_run_time`. |
| `status` | `jf rt transfer-files --status` for each CLI home, plus `current_run.json`. |
| `monitor` | Print status repeatedly (`--interval` seconds, default 10). Ctrl+C stops monitoring only. |
| `stop` | Stop the transfer and the scheduler loop; mark the run `stopped`. |
| `report` | Generate the comparison report and notify, without transferring. |
| `scheduler` | Daily-window or continuous scheduler. |
| `simulate-missed` | Test helper for `catch_up_if_missed` (`--days-ago`, default 2). |
| `update-threads` | Apply `--threads N` (or `transfer.threads`) to every relevant CLI home. |
| `clear-lock` | Remove a stale lock and reset a stale `running` status. |
| `version` | Print version, commit, build date, Go version, platform (`--version` also works). |

Global flags `--config <path>` (required except for `version`), `--verbose`, `--dry-run` (`run-once`,
`resume`) and `--background` (`run-once`, `resume`, `scheduler`) may go before or after the subcommand:

```bash
jfrog-transfer-automation --config config.yaml run-once --verbose
jfrog-transfer-automation run-once --config config.yaml --verbose
```

Exit code is `0` on success and `1` on errors such as a held lock, failed prechecks or a running scheduler;
`2` for command-line usage mistakes. A `partial` or `stopped` outcome still exits `0` (its status is in
`current_run.json`).

### Dry run

```bash
jfrog-transfer-automation run-once --config config.yaml --dry-run --verbose
```

Prints the `jf` commands, environment and thread settings that would be used, and the cutoff time if
`end_time` is set, without transferring.

### Run in the background

```bash
jfrog-transfer-automation run-once --config config.yaml --background
# Started background process with PID: 12345
# Log: /absolute/path/to/output_dir/background.log
```

The process detaches from the terminal and survives logout. All its stdout/stderr is appended to
`background.log` in `output_dir`, so startup errors are never lost; follow it with `tail -f`.

### Status, stop, resume, monitor

```bash
jfrog-transfer-automation status  --config config.yaml
jfrog-transfer-automation stop    --config config.yaml
jfrog-transfer-automation resume  --config config.yaml
jfrog-transfer-automation monitor --config config.yaml --interval 10
```

`stop` stops the current transfer **and** terminates the scheduler loop (daily and continuous). The scheduler
checks for the stop signal after each transfer and every 5 seconds while sleeping or pausing, then exits
cleanly; no `kill` is needed.

### Report only

```bash
jfrog-transfer-automation report --config config.yaml
```

Writes the comparison report under `<output_dir>/<timestamp>/reports/` (see
[TROUBLESHOOTING.md](TROUBLESHOOTING.md) for the files) and sends the configured notification.

### Clear a stale lock

```bash
jfrog-transfer-automation clear-lock --config config.yaml
```

Use after a crash. If a transfer is genuinely running, the command refuses and exits 1.

### Notifications

Set `notify.method` to `email` or `webhook` (default `none`). The notification is sent after a report is
generated.

```yaml
notify:
  method: "email"
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587                       # STARTTLS
    smtp_user: "automation@example.com"
    smtp_password_env: "SMTP_PASSWORD"   # name of the env var holding the password
    to: ["team@example.com"]
    from: "jfrog-automation@example.com"
```

```yaml
notify:
  method: "webhook"
  webhook:
    url: "https://hooks.example.com/..."
    headers: { Authorization: "Bearer <token>" }
```

A failed notification is logged and does not fail the run. SMTP certificates are verified; for a relay with
a self-signed certificate set `JFROG_TRANSFER_SMTP_INSECURE_SKIP_VERIFY=1`.

## Running commands alongside a transfer

While `run-once` or `scheduler` is transferring, you can use other terminals:

| Command | Works alongside? | Notes |
|---|---|---|
| `monitor` | Yes | Read-only status queries |
| `status` | Yes | One-shot version of `monitor` |
| `update-threads` | Yes | Safe mid-transfer; applies on the next chunk |
| `stop` | Yes | Signals JFrog to stop; the running process stops remaining work and exits |
| `report` | Yes | Generates a comparison report independently |
| `resume` | No | Blocked by the run lock; use after `run-once` finishes |
| `run-once` | No | Blocked by the run lock |

Typical workflow:

```text
Terminal 1 - start the transfer
$ jfrog-transfer-automation run-once --config config.yaml

Terminal 2 - watch progress (Ctrl+C stops monitoring, not the transfer)
$ jfrog-transfer-automation monitor --config config.yaml

Terminal 3 - adjust threads mid-transfer
$ jfrog-transfer-automation update-threads --config config.yaml --threads 6

Terminal 4 - gracefully stop when needed
$ jfrog-transfer-automation stop --config config.yaml
```

### What `stop` does

1. `stop` sends `jf rt transfer-files --stop` to each CLI home and writes `status: stopped` to
   `current_run.json`.
2. The running process sees the signal, kills active transfer processes in the current batch and skips
   remaining batches.
3. Report generation is **skipped**: the interruption was intentional.
4. The process writes `status: stopped`, releases the lock and exits.

When a transfer ends naturally, or is cut by `end_time`, the report **is** generated.

### Stop, then resume

`resume` only works after the first process has fully exited and released its lock:

1. Run `stop` from another terminal.
2. Wait for the original process to exit.
3. Run `resume`:

```bash
jfrog-transfer-automation resume --config config.yaml
```

Resuming while another run is active prints `Run in progress (started at ...). Skipping.` and exits 1. If a
crash left a stale lock and nothing is running:

```bash
jfrog-transfer-automation clear-lock --config config.yaml
jfrog-transfer-automation resume --config config.yaml
```

## Transfer outcome reference

Each run records a status in `current_run.json` and decides whether to generate a report and update
`last_run_time` (used by the scheduler's catch-up logic):

| Scenario | Status | Report generated? | `last_run_time` updated? |
|---|---|---|---|
| Pre-flight check failed | `prechecks_failed` | No | No |
| All repos transferred | `completed` | Yes | Yes (`run-once`/scheduler) |
| Some repos failed (stuck after max restarts, non-zero exit) | `partial` | Yes | Yes (`run-once`/scheduler) |
| Configured `end_time` reached | `completed` | Yes | Yes (`run-once`/scheduler) |
| User ran `stop` | `stopped` | No | No |

A report is generated only if `report.enabled: true`. `resume` never updates `last_run_time`.

**Why `partial` still updates `last_run_time`:** `transfer-files` is a delta sync, so the next run picks up
what was missed, and a fresh timestamp keeps the scheduler from retrying the same window forever. Check the
run log to see which repos failed. A stuck transfer is restarted up to `transfer.max_restarts` times (default 3; `0` disables) before it is counted as failed.

**Why `stopped` skips the report:** the cut was deliberate, so a partial-progress report is not useful. Use
`resume` to continue.

## Scheduler

### Daily window (default)

Runs once per day inside a window:

```yaml
schedule:
  start_time: "01:00"
  end_time: "05:00"      # optional
```

```bash
jfrog-transfer-automation scheduler --config config.yaml

# Detached; survives logout
jfrog-transfer-automation scheduler --config config.yaml --background
# Started background process with PID: 12345
# Log: /absolute/path/to/output_dir/background.log
```

### Continuous mode (`pause_between_runs_minutes`)

For ongoing convergence the scheduler loops: transfer, report, pause N minutes, repeat. Each run only
transfers the delta, so later runs get faster. `start_time` and `end_time` are ignored.

```yaml
schedule:
  pause_between_runs_minutes: 30
```

```bash
jfrog-transfer-automation scheduler --config config.yaml --background
```

Combining it with `per_repo_isolated` and `adaptive_threads: true` gives the best throughput; the pause gives
the source breathing room.

| Scenario | Recommended |
|---|---|
| Migration with a fixed maintenance window | Daily: `start_time` / `end_time` |
| Ongoing replication until data converges | Continuous: `pause_between_runs_minutes` |
| One-time bulk transfer | `run-once` (no scheduler) |

More (catch-up, `run_on_startup`, running as a service) in [SCHEDULER_GUIDE.md](SCHEDULER_GUIDE.md).

### Stopping the scheduler

```bash
jfrog-transfer-automation stop --config config.yaml
```

The scheduler logs `Stop requested` and exits within about 5 seconds when idle, or after the current transfer
is stopped.

### Duplicate protection

A second `scheduler` (or a `scheduler` started while `run-once` is transferring) detects the held lock and
exits immediately:

```
Another scheduler or transfer is already running. Exiting.
```

### Simulate a missed window

```bash
# Pretend the last run was 2 days ago to test catch_up_if_missed
jfrog-transfer-automation simulate-missed --config config.yaml --days-ago 2
```

This overwrites `last_run_time`, lists the missed windows and, if `catch_up_if_missed: true`, runs one
catch-up transfer.

## Examples

### Validate, then a verbose dry run

```bash
jfrog-transfer-automation validate --config config.yaml
jfrog-transfer-automation run-once --config config.yaml --dry-run --verbose
```

### Background transfer with monitoring

```bash
jfrog-transfer-automation run-once --config config.yaml --background
# Started background process with PID: 12345
# Log: /absolute/path/to/output_dir/background.log

tail -f /absolute/path/to/output_dir/background.log          # follow the log
jfrog-transfer-automation monitor --config config.yaml       # in another terminal
```

### Try the continuous scheduler in the background

```bash
# 1. Set schedule.pause_between_runs_minutes (e.g. 1 for a quick test), then start it
jfrog-transfer-automation scheduler --config config.yaml --background

# 2. Check progress
jfrog-transfer-automation status --config config.yaml
ps aux | grep jfrog-transfer-automation
tail -f /absolute/path/to/output_dir/background.log

# 3. Stop the loop and any active transfer (detected within ~5 seconds)
jfrog-transfer-automation stop --config config.yaml

# 4. After a crash or kill, clear stale state
jfrog-transfer-automation clear-lock --config config.yaml
```

### Where output goes

Under `report.output_dir` (default `runs/` next to the config): a timestamped directory per run
(`<YYYYMMDD_HHMMSS>/` with `run.log`, `logs/` and `reports/`), `current_run.json`, `last_run_time.json`,
`next_scheduled_run.json`, the `.lock` file, `background.log` and, for `per_repo_isolated`, `cli_homes/<repo>/`. The
tool rotates its own logs, so no logrotate setup is needed.
