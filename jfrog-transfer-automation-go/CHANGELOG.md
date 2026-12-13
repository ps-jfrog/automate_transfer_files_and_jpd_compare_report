# Changelog

All notable changes to the Go version of jfrog-transfer-automation are recorded here.
Format: [Keep a Changelog](https://keepachangelog.com/), versions follow [SemVer](https://semver.org/).

## [Unreleased]

### Added
- Go port of jfrog-transfer-automation: single static binary, no Python runtime (only `jf` is required).
- Release tooling like `jfps`: `.goreleaser.yaml`, `.github/workflows/go-release.yml` (`v*` tag -> GitHub Release with 6 archives + `checksums.txt`), systemd and Windows Task Scheduler examples, `config.sample.yaml` shipped in every archive.
