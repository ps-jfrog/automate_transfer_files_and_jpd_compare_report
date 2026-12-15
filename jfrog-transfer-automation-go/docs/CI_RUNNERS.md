# CI runners

The GitHub Actions workflows run on GitHub-hosted runners by default. Each job can instead run on your own
(self-hosted) runners by setting repository variables. No workflow edit is needed.

## Repository variables

Set them under **Settings → Secrets and variables → Actions → Variables**. Each value is a single runner label (for example
`my-linux-runner`).

| Variable | Used by | Default when unset |
|---|---|---|
| `PREFERRED_RUNNER` | Every job: the `block-frozen-branch-pr` check, all three test legs (unless overridden below), and the GoReleaser release job | `ubuntu-latest` (`windows-latest` / `macos-latest` for those legs) |
| `PREFERRED_RUNNER_WINDOWS` | The Windows test leg | `PREFERRED_RUNNER`, else `windows-latest` |
| `PREFERRED_RUNNER_MACOS` | The macOS test leg of `go-ci.yml` | `PREFERRED_RUNNER`, else `macos-latest` |

## What runs where

- **Release (`go-release.yml`, on a `v*` tag):** the GoReleaser job runs on `PREFERRED_RUNNER` and cross-compiles all
  six binaries (Linux, macOS and Windows, each amd64 and arm64) with `CGO_ENABLED=0`. It needs only a Linux runner, so
  the release does not depend on macOS or Windows runners. The Build & Test jobs that gate it use the three OS legs
  described below.
- **Release gate:** `go-release.yml` tests on Linux and Windows only; macOS is tested by `go-ci.yml` and the macOS
  binaries are cross-compiled, so a slow or unavailable macOS runner never blocks a release.
- **CI (`go-ci.yml`):** the tests run as three legs (Linux, macOS, Windows) so OS-specific problems
  (file locking, line endings, binary signing) are caught. Setting only `PREFERRED_RUNNER` moves all three legs onto
  that runner. **If it is a Linux runner, the macOS and Windows legs then run on Linux and no longer test those OSes**,
  although the release still builds all six binaries (it cross-compiles). To keep real coverage, set
  `PREFERRED_RUNNER_MACOS` and `PREFERRED_RUNNER_WINDOWS` to self-hosted runners of those OSes; they override
  `PREFERRED_RUNNER` for their leg.
- **`block-python-branch-pr.yml`:** runs on `PREFERRED_RUNNER`. Keep its job name `block-frozen-branch-pr`, because the
  `protect-main` ruleset requires that check.

## Self-hosted runner requirements

- `git`, outbound access to github.com and the Go module proxy, and permission to run `actions/setup-go` (Go is
  installed per job; no preinstalled Go is needed).
- The runner must be available to this repository (repository runner, or an organization runner group that includes it).
- Self-hosted runners that persist state between jobs should be reasonably clean; the jobs use a temp directory for
  tests and do not need Docker.
