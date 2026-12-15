# Changelog

All notable changes are recorded here.
Format: [Keep a Changelog](https://keepachangelog.com/), versions follow [SemVer](https://semver.org/).

## [Unreleased]

### Changed
- The built-in default for `transfer.filestore` is now `false`, matching `config.sample.yaml`; `--filestore` is passed only when it is set to `true`.
- The built-in default for `transfer.skip_prechecks` is now `true`, matching `config.sample.yaml`; set it to `false` to run `--prechecks` before each transfer.

### Added
- Single static binary for Linux, macOS and Windows (amd64, arm64); the only runtime requirement is the JFrog CLI (`jf`).
- Commands: `validate`, `run-once`, `status`, `stop`, `resume`, `monitor`, `report`, `scheduler`, `simulate-missed`,
  `update-threads`, `clear-lock`, `version`.
- Transfer modes `single_command` and `per_repo` (batches, isolated CLI homes, stuck detection and restart, 401 retry,
  adaptive threads); per-repository logs in both modes.
- Daily-window and continuous scheduler with missed-window catch-up and DST-safe time math.
- Comparison report (basic and detailed, optional AQL exclusions); email and webhook notifications.
- `transfer.max_restarts` (default 3, minimum 0; 0 disables automatic restarts and 401 retries) controls how often a stuck or 401-failed transfer is restarted.
- Isolated CLI homes inherit the trusted certificates (`~/.jfrog/security/certs`) of the default CLI home.
- Release tooling: `.goreleaser.yaml` and a `v*` tag workflow that publishes a GitHub Release with six archives and
  `checksums.txt`; systemd and Windows Task Scheduler examples; `config.sample.yaml` shipped in every archive.
