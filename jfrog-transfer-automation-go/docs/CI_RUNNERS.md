# CI runners

The GitHub Actions workflows run on GitHub-hosted runners by default. Each job can instead run on your own
(self-hosted) runners by setting repository variables. No workflow edit is needed.

## Repository variables

Set them under **Settings → Secrets and variables → Actions → Variables**. Each value is a single runner label (for example
`my-linux-runner`).

| Variable | Used by | Default when unset |
|---|---|---|
| `PREFERRED_RUNNER` | Linux jobs: the `block-frozen-branch-pr` check, the Linux test leg, and the GoReleaser release job | `ubuntu-latest` |
| `PREFERRED_RUNNER_WINDOWS` | The Windows test leg | `windows-latest` |
| `PREFERRED_RUNNER_MACOS` | The macOS test leg | `macos-latest` |

## What runs where

- **Release (`go-release.yml`, on a `v*` tag):** the GoReleaser job runs on `PREFERRED_RUNNER` and cross-compiles all
  six binaries (Linux, macOS and Windows, each amd64 and arm64) with `CGO_ENABLED=0`. It needs only a Linux runner, so
  the release does not depend on macOS or Windows runners. The Build & Test jobs that gate it use the three OS legs
  described below.
- **CI (`go-ci.yml`) and the release gate:** the tests run on Linux, macOS and Windows so OS-specific problems (file
  locking, line endings, binary signing) are caught. If you set only `PREFERRED_RUNNER`, the macOS and Windows legs
  stay on GitHub-hosted runners. If those are unavailable (for example billing is blocked), set the two other variables
  to self-hosted runners of those OSes. Pointing them at a Linux runner would make the legs pass without testing that OS.
- **`block-python-branch-pr.yml`:** runs on `PREFERRED_RUNNER`. Keep its job name `block-frozen-branch-pr`, because the
  `protect-main` ruleset requires that check.

## Self-hosted runner requirements

- `git`, outbound access to github.com and the Go module proxy, and permission to run `actions/setup-go` (Go is
  installed per job; no preinstalled Go is needed).
- The runner must be available to this repository (repository runner, or an organization runner group that includes it).
- Self-hosted runners that persist state between jobs should be reasonably clean; the jobs use a temp directory for
  tests and do not need Docker.
