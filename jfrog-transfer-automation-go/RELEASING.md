# Releasing jfrog-transfer-automation (Go)

Maintainer checklist. The source of truth for a release is an **annotated git tag** `vX.Y.Z`;
nothing is built by hand from a laptop for customers.

## Tag rules

1. Tag only from `main`, only after CI (`go-ci.yml`) is green on that commit.
2. Annotated tags only: `git tag -a vX.Y.Z -m "..."` (records author, date and message).
3. Never move, re-push or delete a published tag. See "A bad release" below.
4. A hyphen means pre-release: `v1.0.0-rc.1`, `-rc.2`, `-beta.1`. Pre-releases are flagged as such on
   GitHub and never update `latest/` in Artifactory.
5. `go.mod` is in a sub-folder, so tags are plain `vX.Y.Z` (customers download binaries; `go install` is
   not a supported channel).
6. The git remote in this repo is **`github-ps-jfrog`**, not `origin`.

## Build locally (optional, before tagging)

```bash
cd jfrog-transfer-automation-go
make test
make snapshot                       # all 6 platforms into dist/, any tree state, never publish
scripts/build-release.sh --snapshot --only linux/amd64     # fastest check
```

`scripts/build-release.sh` needs only bash, go, git, tar, zip and sha256sum/shasum. Platform names in the
Artifactory tree are fixed: `linux-amd64 linux-arm64 mac-amd64 mac-arm64 windows-amd64 windows-arm64`
(`mac-*`, not `macos-*`; the ps-utils README used `macos-arm64` while its script used `mac-arm64`).

## Cut a release candidate

```bash
git checkout main && git pull github-ps-jfrog main
# update CHANGELOG.md: rename "Unreleased" to the version and date, add a fresh empty "Unreleased"
git commit -am "Release v1.0.0-rc.1" && git push github-ps-jfrog main
git tag -a v1.0.0-rc.1 -m "v1.0.0-rc.1: first release candidate"
git push github-ps-jfrog v1.0.0-rc.1
```

The `Go Release` workflow then tests on 3 OSes, runs `scripts/build-release.sh --version <tag>`, verifies
checksums, smoke-tests the Linux binary and creates the GitHub release (marked pre-release because of the
hyphen) with 6 archives, `checksums.txt`, `BUILD_INFO.txt`, `install.sh`, `install.ps1`.

## Verify the release

1. The release page lists 6 archives (linux, darwin and windows, each for amd64 and arm64; Windows as
   `.zip`) plus `checksums.txt`.
2. Download from the **customer-facing** location (not your build directory) on a clean Linux VM and a clean
   Windows VM:
   ```bash
   sh install.sh --version v1.0.0-rc.1 --user    # or --from-file <archive>
   jfrog-transfer-automation version             # must print the tag and the commit
   jfrog-transfer-automation validate --config config.yaml
   ```
3. Run the acceptance gate from the PRD (section 8) against a lab Artifactory before promoting to GA.
   Fix problems with a new `-rc.N`; do not reuse a tag.

## Promote to GA

Same steps on the same, already validated commit: add the final CHANGELOG entry (with the
"upgrade from Python" note at the top for 1.0.0), tag `v1.0.0` on `main`, push the tag, verify as above.
Announce with the upgrade note.

## Publish to Artifactory (ps-utils layout)

`build-release.sh` produces `dist/artifactory/jfrog-transfer-automation/<version>/<platform>/...`.
The release workflow can publish automatically when the repo variables `ARTIFACTORY_URL`,
`ARTIFACTORY_REPO` and the secret `ARTIFACTORY_TOKEN` are set; otherwise do it by hand:

```bash
scripts/build-release.sh --version v1.0.0         # from the tag, clean tree
scripts/publish-to-artifactory.sh --server-id <id> --repo <generic-repo> --version v1.0.0 --latest --dry-run
scripts/publish-to-artifactory.sh --server-id <id> --repo <generic-repo> --version v1.0.0 --latest
```

`--latest` refreshes `latest/` only for non-pre-release versions (an rc is uploaded to its own folder only).
The script refuses to overwrite an existing version folder. Customers then use
`JTA_BASE_URL=<artifactory>/artifactory/<repo>/jfrog-transfer-automation` with `install.sh`/`install.ps1`.
The customer download location is still an open decision (PRD section 11); until it is decided the
installers' default URL is a placeholder.

## Hand a build to a single customer

Use the read-only upload flow from ps-utils (`jf_ps_upload_to_cust_ro`, see its README):

```bash
cd ../../ps-utils/jf_ps_upload_to_cust_ro && go build -o jf-ps-upload-to-cust-ro .
./jf-ps-upload-to-cust-ro -server-id <id> -repo customer-drops -path <customer>/jta-v1.0.0 \
    -file <archive> -scope path -user <customer>
./jf-ps-upload-to-cust-ro -server-id <id> -repo customer-drops -path <customer>/jta-v1.0.0 \
    -file checksums.txt -scope path -user <customer>
```

Send the printed download commands (the token is time-limited, default 30 days). The customer verifies
with `checksums.txt` or `sh install.sh --from-file <archive>` (checksums.txt in the same folder).

## macOS quarantine

Binaries are not notarized yet. A file downloaded in a browser gets quarantined by Gatekeeper; tell the
customer to run `xattr -d com.apple.quarantine /usr/local/bin/jfrog-transfer-automation`. Files downloaded
with `curl` or the installer are not affected. Windows SmartScreen may warn for the same reason (no
Authenticode signing yet); "More info" then "Run anyway".

## A bad release

Never delete or move the tag, and do not edit published assets. Mark the GitHub release's notes with
"superseded by vX.Y.(Z+1)" (editing release notes is fine), fix forward, and release the next patch.
Do not point `latest/` back; publishing the fixed GA version moves it. For a bad pre-release just cut the next `-rc.N`.

## Changelog convention

`CHANGELOG.md` follows Keep a Changelog: sections Added / Changed / Fixed / Removed / Security under
`## [Unreleased]`; every user-visible PR adds a line. At release time the section becomes
`## [X.Y.Z] - YYYY-MM-DD`. GitHub's generated notes supplement but do not replace it.

## Files involved

| File | Purpose |
|---|---|
| `scripts/build-release.sh` | Offline cross-compile + archives + checksums + Artifactory tree (used by CI) |
| `scripts/publish-to-artifactory.sh` | Upload `dist/artifactory/**` with `jf rt u` |
| `.goreleaser.yaml` | Equivalent GoReleaser config (not used by CI; keep in sync) |
| `../.github/workflows/go-ci.yml`, `go-release.yml` | CI and tag-triggered release |
| `scripts/install.sh`, `scripts/install.ps1` | Customer installers, published next to the archives |
