# Scheduler Guide

The `scheduler` command keeps running and starts a transfer (and the comparison report) automatically, either once a day inside a time window or continuously with a pause between runs. This guide covers configuration, operation, monitoring, testing, and running it as a system service.

Related: [QUICKSTART.md](QUICKSTART.md), [INSTALL.md](INSTALL.md), [MODES.md](MODES.md), [TROUBLESHOOTING.md](TROUBLESHOOTING.md), [config.sample.yaml](../config.sample.yaml).

## Overview

The scheduler:

- starts a transfer at the configured daily start time (or loops continuously);
- optionally catches up windows that were missed while it was not running;
- prevents overlapping runs with a file lock (`<output_dir>/.lock`);
- generates the comparison report after each transfer and then schedules the next run;
- records the next run time and run status as JSON files in `output_dir`.

## Configuration

```yaml
schedule:
  timezone: "America/Los_Angeles"   # IANA timezone for start_time/end_time
  start_time: "01:00"               # daily window start, HH:MM (24h)
  end_time: "05:00"                 # optional daily cutoff, null = no limit
  run_on_startup: false             # run once immediately when the scheduler starts
  catch_up_if_missed: false         # catch up missed windows on startup
  pause_between_runs_minutes: null  # set a number for continuous mode
```

- **`timezone`**: IANA name such as `UTC`, `Europe/London`, `America/Los_Angeles`. Timezone data is built into the binary.
- **`start_time`**: daily start in 24-hour `HH:MM`. Required unless `pause_between_runs_minutes` is set.
- **`end_time`**: optional daily cutoff (`HH:MM`). When the clock passes it, the running transfer is stopped, the report is still generated, and the next run continues from where this one stopped. `null` lets transfers run to completion. An `end_time` earlier than `start_time` is treated as the next day.
- **`run_on_startup`**: run one transfer immediately at scheduler start, then continue on schedule.
- **`catch_up_if_missed`**: on startup, look for daily windows that passed since the last successful run and run a **single** transfer to cover all of them (one delta sync brings everything up to date).
- **`pause_between_runs_minutes`**: **continuous mode**. The scheduler ignores `start_time`/`end_time` and loops: run transfer, pause N minutes, repeat. Each run transfers only the delta. `catch_up_if_missed` has no effect in this mode.

Check your settings first:

```bash
jfrog-transfer-automation validate --config config.yaml
```

## Running the scheduler

```bash
jfrog-transfer-automation scheduler --config config.yaml --verbose
```

- `--config` is required. Global flags (`--config`, `--verbose`, `--dry-run`, `--background`) may be placed before or after the subcommand.
- `--verbose` prints DEBUG logging to the console.
- `--background` detaches the scheduler from the terminal:

  ```bash
  jfrog-transfer-automation scheduler --config config.yaml --background
  # Started background process with PID: 12345
  # Log: <output_dir>/background.log
  ```

  Note the PID: it is how you stop the scheduler later (see below). Startup errors also land in `background.log`.

If another scheduler or transfer already holds the lock, the command prints `Another scheduler or transfer is already running. Exiting.` and exits with code 1.

### What happens when it starts

1. **Catch-up** (daily mode, `catch_up_if_missed: true`): the missed windows since the last successful run are logged and one catch-up transfer is run.
2. **Startup run** (`run_on_startup: true`): one transfer runs immediately.
3. **Schedule loop**, repeated indefinitely:
   1. compute the next window start and log `Next scheduled run at <time> (in N seconds)`;
   2. write `next_scheduled_run.json`;
   3. sleep until the window start;
   4. run the transfer (a pre-flight `--prechecks` connectivity check runs first unless `transfer.skip_prechecks: true`; if it fails, no transfer is attempted and `current_run.json` shows `prechecks_failed`, see [TROUBLESHOOTING.md](TROUBLESHOOTING.md));
   5. generate the report (when `report.enabled: true`), update state files, and go back to step 3.

### Example output

```
2026-01-26 22:16:03 INFO Next scheduled run at 2026-01-27 01:00:00-08:00 (in 10436 seconds)
2026-01-27 01:00:00 INFO Starting scheduled transfer at 2026-01-27 01:00:00-08:00
...
```

## Monitoring

State files in `<output_dir>` (default `./runs`, resolved relative to the config file's directory):

| File | Meaning |
|---|---|
| `next_scheduled_run.json` | `next_run_start` and `next_run_end` of the next window |
| `current_run.json` | status of the current or last run (`running`, `completed`, `partial`, `stopped`, `prechecks_failed`, `cleared_stale`) with timestamps and `run_dir` |
| `last_run_time.json` | time of the last successful run, used for catch-up |
| `.lock` | held while a transfer or scheduler is active |
| `run.log` | scheduler-level log |
| `<YYYYMMDD_HHMMSS>/run.log`, `logs/`, report | per-run output |

```bash
cat runs/next_scheduled_run.json
jfrog-transfer-automation status --config config.yaml
jfrog-transfer-automation monitor --config config.yaml --interval 30
tail -f runs/<YYYYMMDD_HHMMSS>/run.log
```

`status` prints the JFrog CLI transfer status plus the contents of `current_run.json`. `monitor` repeats that every `--interval` seconds (default 10); Ctrl+C stops only the monitoring.

## Stopping

- **Stop the scheduler process**: kill the PID printed by `--background` (for example `kill <pid>`), or use your service manager (`systemctl stop ...`).
- **`stop`** stops only the transfer (`jf rt transfer-files --stop`) and marks `current_run.json` as `stopped`; it does not kill the scheduler process. Because the scheduler also reads that marker, it can leave its loop at its next check after a `stop`, so restart the scheduler after using `stop` and do not rely on `stop` to manage the scheduler itself.
- To continue a stopped transfer later: `jfrog-transfer-automation resume --config config.yaml`.
- After a crash or kill that left stale state: `jfrog-transfer-automation clear-lock --config config.yaml` (refuses to act while the lock is held by a live process).

## Running as a service

For production, let the operating system supervise the scheduler. Do **not** pass `--background` under a service manager; it supervises the foreground process itself. The service account needs its own JFrog CLI configuration (`jf config add ...` for the source and target server IDs from `config.yaml`) and write access to `output_dir`.

### Linux (systemd)

[`../examples/jfrog-transfer-automation.service`](../examples/jfrog-transfer-automation.service) is a ready-to-edit unit. In short:

```bash
sudo useradd --system --create-home --home-dir /var/lib/jfrog-transfer jfrog-transfer
sudo install -d -o jfrog-transfer -g jfrog-transfer /etc/jfrog-transfer-automation
sudo cp config.yaml /etc/jfrog-transfer-automation/config.yaml
sudo -u jfrog-transfer jf config add <source-id> ...   # and <target-id>
sudo cp examples/jfrog-transfer-automation.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now jfrog-transfer-automation
journalctl -u jfrog-transfer-automation -f
```

The unit runs `/usr/local/bin/jfrog-transfer-automation scheduler --config /etc/jfrog-transfer-automation/config.yaml`, restarts on failure after 30 seconds, and gives the scheduler 60 seconds to stop on SIGTERM. Relative paths in `config.yaml` resolve against the config file's directory, so either make that directory writable for the service user or set `report.output_dir` to an absolute path such as `/var/lib/jfrog-transfer/runs`. The file's header also describes a no-root user-service variant (`systemctl --user` with `loginctl enable-linger`).

### Windows (Task Scheduler)

[`../examples/windows-task-scheduler.ps1`](../examples/windows-task-scheduler.ps1) registers a task that starts the scheduler at boot. From an elevated PowerShell:

```powershell
.\windows-task-scheduler.ps1 -ConfigPath C:\transfer\config.yaml
Start-ScheduledTask -TaskName JfrogTransferAutomation
```

Parameters: `-ConfigPath` (required), `-ExePath` (default `%LOCALAPPDATA%\jfrog-transfer-automation\jfrog-transfer-automation.exe`), `-TaskName` (default `JfrogTransferAutomation`), `-RunAsUser`. The task runs as that user (not SYSTEM) because `jf` server configuration is per user; it has no execution time limit and retries up to 3 times at 5-minute intervals. Remove it with `Unregister-ScheduledTask -TaskName JfrogTransferAutomation -Confirm:$false`.

### macOS

Run the scheduler under `launchd` with `ProgramArguments` of the binary path, `scheduler`, `--config`, and the config path, and `KeepAlive` enabled. As with the other platforms, do not use `--background`.

See [INSTALL.md](INSTALL.md) for installing the binary and `jf`.

## Testing the scheduler

### Test 1: scheduled run

1. Set `start_time` about 10 minutes from now (for example `"10:10"`) and `end_time: null`.
2. Start the scheduler: `jfrog-transfer-automation scheduler --config config.yaml --verbose`.
3. Upload a new artifact to a source repository listed in `repos.txt`.
4. Wait for `Next scheduled run at ...`, then for the transfer to start at that time.
5. Confirm with `status`, the per-run `run.log`, and the artifact appearing on the target. The report is generated afterwards and the next run is scheduled.

### Test 2: catch-up

Enable catch-up and simulate a last run two days ago:

```bash
jfrog-transfer-automation simulate-missed --config config.yaml --days-ago 2 --verbose
```

This overwrites `last_run_time.json` with the fake time, lists the missed windows, and (only if `catch_up_if_missed: true`) runs one catch-up transfer. Expected log lines:

```
INFO Found 2 missed schedule window(s):
INFO   - 2026-01-25 01:00:00-08:00
INFO   - 2026-01-26 01:00:00-08:00
INFO catch_up_if_missed is enabled. Running a single catch-up transfer to cover all 2 missed window(s)...
```

With `catch_up_if_missed: false` it prints `catch_up_if_missed is disabled. Skipping missed runs.` and does nothing else. `--days-ago` defaults to 2. This is a real transfer when catch-up is enabled; use a test config.

### Test 3: run on startup

Set `run_on_startup: true`, start the scheduler, and confirm a transfer begins immediately and the scheduler then logs the next scheduled run.

### Dry run

`jfrog-transfer-automation run-once --config config.yaml --dry-run` prints the `jf` command that would run without executing it.

## Troubleshooting

**Scheduler not running transfers**
- Is the process alive? `ps aux | grep "jfrog-transfer-automation scheduler"` (Linux/macOS) or `Get-Process jfrog-transfer-automation` (Windows).
- A held lock skips runs: look for `Run in progress ... Skipping.` in the log. If no process is running, `clear-lock` removes the stale lock.
- Check `start_time` is `HH:MM`, the timezone is a valid IANA name, and `end_time` is what you intend.

**Missed runs not caught up**
- Ensure `catch_up_if_missed: true` and not in continuous mode.
- Check `last_run_time.json`; there must be a window between it and now.
- A `current_run.json` stuck at `running` older than 24 hours is cleared automatically at the next `run-once`; otherwise use `clear-lock`.

**Scheduler exits unexpectedly**
- Read `<output_dir>/run.log` and `background.log`; run `validate`; confirm `jf c show <server-id>` works for the service account.
- Remember a prior `stop` leaves a `stopped` marker that can make the scheduler leave its loop.

**`next_scheduled_run.json` not updating**
- It is rewritten each time the scheduler computes the next window; check the scheduler log for errors.

More: [TROUBLESHOOTING.md](TROUBLESHOOTING.md).

## Best practices

1. Run under systemd, Task Scheduler, or launchd in production.
2. Pick a low-load window; use `end_time` to bound it and let the next run resume.
3. Enable `catch_up_if_missed` so downtime does not leave gaps.
4. Use `--verbose` while setting up.
5. Test catch-up with `simulate-missed` before relying on it.

## Related commands

- `run-once`: one transfer plus report now
- `resume`: continue a stopped transfer
- `simulate-missed`: test catch-up
- `status` / `monitor`: view transfer progress
- `stop`: stop the running transfer
- `clear-lock`: clear stale lock and run state
- `validate`: check configuration

See also [MODES.md](MODES.md) for transfer modes and thread tuning, and [../README.md](../README.md) for an overview.
