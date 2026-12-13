# jfrog-transfer-automation (Go)

A single, self-contained binary that automates JFrog `jf rt transfer-files` migrations between two
Artifactory instances: scheduled/continuous transfer windows, stuck-transfer detection and restart,
post-transfer comparison reports and optional email/webhook notifications.

This is the Go port of the Python tool of the same name. The command line, `config.yaml` format and
output directory layout are unchanged. The only runtime requirement is the JFrog CLI (`jf`): there is
no Python, no pip, no virtualenv.

## Building

```sh
cd jfrog-transfer-automation-go
go build -o jfrog-transfer-automation ./cmd/jfrog-transfer-automation
```

The only dependency is `gopkg.in/yaml.v3`. To cross-compile for every platform
(linux/darwin/windows x amd64/arm64) with [GoReleaser](https://goreleaser.com/) (`.goreleaser.yaml`):

```sh
goreleaser release --snapshot --clean   # -> dist/, untagged local build, never published
```

A binary built without a tag reports `dev` (plain `go build`) or `v0.0.0` (snapshot).

## Releasing

Pushing a `v*` tag (e.g. `v1.0.0`, or `v1.0.0-rc.1` for a pre-release) triggers
[`.github/workflows/go-release.yml`](../.github/workflows/go-release.yml): it runs `go vet` and `go test`
on Linux, Windows and macOS, then GoReleaser builds all 6 platform archives and publishes them, with
`checksums.txt`, to a GitHub Release. This is the same flow as `jfps` in `ps-jfrog/jfrog-ps-cli`.

1. Merge the PR to `main`, then make sure your local `main` has it and the tag points at the merge commit:

   ```sh
   git checkout main && git pull github-ps-jfrog main
   git log --oneline -1     # should be the merged PR
   git tag -l v1.0.0        # must print nothing (tag not used yet)
   ```

2. Tag and push (the remote here is `github-ps-jfrog`):

   ```sh
   git tag -a v1.0.0 -m "v1.0.0"
   git push github-ps-jfrog v1.0.0
   ```

3. Watch the run under the repo's **Actions** tab (Go Release). The release at
   `.../releases/tag/v1.0.0` appears when the GoReleaser job finishes, a few minutes after the push.

To undo a bad tag before anyone uses it: `git push github-ps-jfrog :refs/tags/v1.0.0`, `git tag -d v1.0.0`,
and delete the GitHub Release if one was created. Once used, do not move a tag: ship the next patch version.

The tag is baked into the binary (`-X .../internal/version.Version={{.Tag}}`):

```sh
jfrog-transfer-automation --version     # or: version
# jfrog-transfer-automation v1.0.0 (commit abc1234, built 2026-..., go1.2x, darwin/arm64)
```

Notes: the Go module is a sub-folder of a repo that also holds the Python tool, so the workflow runs
GoReleaser with `workdir: jfrog-transfer-automation-go` and the auto-generated release notes list commits for
the whole repo. Moving `go.mod` to the repo root would remove both caveats.

## Installing a release

Archives are on the repo's **Releases** page
(`https://github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/releases`), named
`jfrog-transfer-automation_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows), for `linux`, `darwin`
(macOS) and `windows` on `x86_64` and `arm64`. Each archive contains the binary
`jfrog-transfer-automation-<os>-<arch>`, `config.sample.yaml`, this README and `examples/`.

### macOS

```sh
uname -m    # arm64 = Apple Silicon -> darwin_arm64 ; x86_64 = Intel -> darwin_x86_64
```

```sh
cd ~/Downloads
tar -xzf jfrog-transfer-automation_1.0.0_darwin_arm64.tar.gz
xattr -d com.apple.quarantine jfrog-transfer-automation-darwin-arm64 2>/dev/null   # browser downloads are quarantined; the binary is not signed
chmod +x jfrog-transfer-automation-darwin-arm64
sudo mv jfrog-transfer-automation-darwin-arm64 /usr/local/bin/jfrog-transfer-automation   # or ~/.local/bin without sudo
jfrog-transfer-automation --version
```

If the repo is private, download with the GitHub CLI (after `gh auth login`):

```sh
gh release download v1.0.0 --repo ps-jfrog/automate_transfer_files_and_jpd_compare_report --pattern '*darwin_arm64*'
```

### Linux

```sh
tar -xzf jfrog-transfer-automation_1.0.0_linux_x86_64.tar.gz      # or linux_arm64
sudo install -m 0755 jfrog-transfer-automation-linux-x86_64 /usr/local/bin/jfrog-transfer-automation
jfrog-transfer-automation --version
```

### Windows (PowerShell)

```powershell
Expand-Archive .\jfrog-transfer-automation_1.0.0_windows_x86_64.zip -DestinationPath C:\jta
Rename-Item C:\jta\jfrog-transfer-automation-windows-x86_64.exe jfrog-transfer-automation.exe
# add C:\jta to PATH, then:
jfrog-transfer-automation --version
```

### Verify the download

Compare `shasum -a 256 <archive>` (macOS), `sha256sum <archive>` (Linux) or
`(Get-FileHash <archive> -Algorithm SHA256).Hash` (Windows) with the matching line in `checksums.txt` on
the same release page. Files are not signed yet.

### Upgrading, and the old Python command

Repeat the steps with the new version. The Python version installs a command with the **same name**
(`jfrog-transfer-automation`, e.g. a pyenv shim), which can shadow the Go binary: check with
`which -a jfrog-transfer-automation` and `pip uninstall jfrog-transfer-automation`, or put the Go binary
earlier on `PATH`.

## Where is config.sample.yaml?

- In every release archive, next to the binary.
- In the repo: [`jfrog-transfer-automation-go/config.sample.yaml`](config.sample.yaml) (same keys as the
  Python tool's sample).

```sh
cp config.sample.yaml config.yaml
```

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
- [config.sample.yaml](config.sample.yaml)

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

## Running on a schedule

Set the window in `config.yaml` and start the scheduler. Daily window as below; for continuous mode set
`schedule.pause_between_runs_minutes: 30` instead (run, pause, repeat; start/end time ignored). See
[SCHEDULER_GUIDE.md](../jfrog-transfer-automation/SCHEDULER_GUIDE.md):

```yaml
schedule:
  timezone: "America/Los_Angeles"
  start_time: "01:00"
  end_time: "05:00"
```

```bash
jfrog-transfer-automation scheduler --config config.yaml --background   # detached, until reboot
```

For a permanent schedule use a service (next section). A full lab walk-through, including a scheduler run that
was tested, is in [LAB_TESTING.md](LAB_TESTING.md).

## Testing a migration

Step-by-step test against the two-Artifactory GCP lab (jf server check, migration, every command, how to
verify in both UIs): [LAB_TESTING.md](LAB_TESTING.md).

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
