# Changelog

All notable changes to the Go version of jfrog-transfer-automation are recorded here.
Format: [Keep a Changelog](https://keepachangelog.com/), versions follow [SemVer](https://semver.org/).

## [Unreleased]

### Added
- Go port of jfrog-transfer-automation: single static binary, no Python runtime (only `jf` is required).
- Release tooling: `scripts/build-release.sh`, `scripts/publish-to-artifactory.sh`, `.goreleaser.yaml`,
  customer installers `scripts/install.sh` / `scripts/install.ps1`, systemd and Windows Task Scheduler examples.
