# jfrog-transfer-automation (Go)

A single, self-contained binary that automates JFrog `jf rt transfer-files` migrations between two
Artifactory instances: scheduled/continuous transfer windows, stuck-transfer detection and restart,
post-transfer comparison reports and optional email/webhook notifications.

This is the Go port of the Python tool of the same name. The command line, `config.yaml` format and
output directory layout are unchanged. The only runtime requirement is the JFrog CLI (`jf`): there is
no Python, no pip, no virtualenv.

## Install in 60 seconds

Linux / macOS:

```bash
export JTA_BASE_URL=<download location you were given>
curl -fsSL "$JTA_BASE_URL/latest/install.sh" | sh   # or run the install.sh shipped with the release
# per-user, no sudo:   sh install.sh --user
# pin a version:       sh install.sh --version v1.0.0
jfrog-transfer-automation version
```

Windows (PowerShell):

```powershell
.\install.ps1                       # installs to %LOCALAPPDATA%\jfrog-transfer-automation
jfrog-transfer-automation.exe version
```

`JTA_BASE_URL` (the download location handed to you with the release) is required by the install
scripts until a default location is published. Air-gapped host? Copy the archive and `checksums.txt`
over and run `sh install.sh --from-file <archive>` (see "Install without internet access").

Or just download the archive for your platform, extract it and put the binary on your `PATH`.
Archives are named `jfrog-transfer-automation_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows) for
`linux`, `darwin` (macOS) and `windows`, on `amd64` and `arm64`. Each contains the binary,
`config.sample.yaml`, this README and `examples/`.

macOS: a browser-downloaded binary is quarantined by Gatekeeper (the binary is not yet notarized).
Run `xattr -d com.apple.quarantine /usr/local/bin/jfrog-transfer-automation` once. Files fetched with
`curl` (including the installer) are not quarantined.

## Requirements

- The JFrog CLI `jf` on `PATH`, with the source and target servers configured (`jf config add`).
  Get it from https://jfrog.com/getcli/.
- Network access from this host to both Artifactory instances.

## Quick start

```bash
cp config.sample.yaml config.yaml          # edit: server IDs, schedule, transfer mode
jfrog-transfer-automation validate --config config.yaml
jfrog-transfer-automation run-once --config config.yaml --dry-run
jfrog-transfer-automation run-once --config config.yaml
```

The configuration format is documented in `config.sample.yaml` (inline comments) and in the existing
guides, which apply unchanged:

- [QUICKSTART.md](../jfrog-transfer-automation/QUICKSTART.md)
- [SCHEDULER_GUIDE.md](../jfrog-transfer-automation/SCHEDULER_GUIDE.md)
- [TROUBLESHOOTING.md](../jfrog-transfer-automation/TROUBLESHOOTING.md)
- [config.sample.yaml](../jfrog-transfer-automation/config.sample.yaml)

Those guides still show `python -m ...` / `pip` examples in places; with the Go binary, replace those
with `jfrog-transfer-automation <command>`. Everything else (config keys, output files, log names) is the same.

## Commands

| Command | What it does |
|---|---|
| `validate` | Checks the configuration and resolves both `jf` servers; prints the thread configuration summary. |
| `run-once` | One full cycle: lock, transfer, report, notify, state files. |
| `status` | Shows `jf rt transfer-files --status` for the relevant CLI homes plus `current_run.json`. |
| `stop` | Stops the transfer (`jf rt transfer-files --stop`) and marks `current_run.json` as `stopped`. |
| `resume` | Like `run-once` but records `resumed_at` and keeps existing run state. |
| `monitor` | Repeatedly prints status (`--interval` seconds, default 10). Ctrl+C exits; the transfer keeps running. |
| `report` | Generates the comparison report and sends notifications only, without transferring. |
| `scheduler` | Runs the daily-window or continuous scheduler (see SCHEDULER_GUIDE.md). |
| `simulate-missed` | Test helper for catch-up behavior (`--days-ago`, default 2). |
| `update-threads` | Applies `--threads N` via `jf rt transfer-settings` to every relevant CLI home. |
| `clear-lock` | Removes a stale lock and resets a stale `running` status; refuses if the lock is genuinely held. |
| `version` | Prints version, commit, build date, Go version and platform (`--version` also works). |

### Global flags

| Flag | Meaning |
|---|---|
| `--config <path>` | Path to `config.yaml`. Required for all commands except `version`. May be placed **before or after** the subcommand. |
| `--verbose` | More detailed logging. |
| `--dry-run` | Show what would be done without transferring (for `run-once` and `resume`). |
| `--background` | Detach and keep running after the terminal closes (for `run-once`, `resume`, `scheduler`). |

Both forms are equivalent:

```bash
jfrog-transfer-automation --config config.yaml run-once --verbose
jfrog-transfer-automation run-once --config config.yaml --verbose
```

Exit code is `0` on success and `1` for errors such as a held lock, failed prechecks, an already running
scheduler or a failed `update-threads`. A `partial` or `stopped` transfer still exits `0`; its status is
recorded in `current_run.json`.

## Running as a service

Pick one. In every case the account that runs the tool must have the `jf` servers configured.

- **systemd (Linux)**: [examples/jfrog-transfer-automation.service](examples/jfrog-transfer-automation.service)
  runs `jfrog-transfer-automation scheduler --config ...` directly; the file's header has the install steps
  and a per-user (`systemctl --user`) variant. Do not add `--background` under systemd.
- **Windows Task Scheduler**: from an elevated PowerShell run
  `examples\windows-task-scheduler.ps1 -ConfigPath C:\transfer\config.yaml`. It registers a task that runs
  `jfrog-transfer-automation.exe scheduler --config ...` at startup as the chosen user.
- **`--background`**: `jfrog-transfer-automation scheduler --config config.yaml --background` detaches the
  process on Linux, macOS and Windows. It is not restarted after a reboot; use a service for that.

The tool rotates its own logs (`run.log`, `run.log.1` ...), so no logrotate configuration is needed.

## Upgrading in place from the Python version

The state, lock and log files are compatible in both directions, so point the Go binary at the same
`config.yaml` and `output_dir`:

1. Stop the Python scheduler (its service or process). A `jf` transfer already in progress can be left
   running; check it with `status` and continue with `resume` if needed.
2. `jfrog-transfer-automation validate --config config.yaml`
3. `jfrog-transfer-automation status --config config.yaml`, then start the Go scheduler (or service).
4. Update your service definition: replace the Python `ExecStart`/task action with the examples above.

Do not run the Python and Go schedulers against the same `output_dir` at the same time.

## Verify a download

Each release has a `checksums.txt` (SHA-256, `<hash>  <file>`). The install scripts check it
automatically; to check by hand:

```bash
grep ' jfrog-transfer-automation_v1.0.0_linux_amd64.tar.gz$' checksums.txt | sha256sum -c      # Linux
grep ' jfrog-transfer-automation_v1.0.0_darwin_arm64.tar.gz$' checksums.txt | shasum -a 256 -c # macOS
```

```powershell
(Get-FileHash .\jfrog-transfer-automation_v1.0.0_windows_amd64.zip -Algorithm SHA256).Hash.ToLower()
# compare with the matching line in checksums.txt
```

Checksums protect against corrupt or tampered downloads from a mirror; the files are not yet signed.

## Install without internet access

On a connected machine download the archive for the target platform and `checksums.txt`, copy both to
the air-gapped host (keep them in the same folder) and run:

```bash
sh install.sh --from-file ./jfrog-transfer-automation_v1.0.0_linux_amd64.tar.gz --user
```

```powershell
.\install.ps1 -FromFile .\jfrog-transfer-automation_v1.0.0_windows_amd64.zip
```

The installer verifies the archive against `checksums.txt` in the same folder. If it is missing,
the installer stops unless you pass `--skip-verify` / `-SkipVerify`.

## Building from source

```bash
make build        # ./jfrog-transfer-automation, built with the current git version
make test
```

Maintainers: see [RELEASING.md](RELEASING.md).
