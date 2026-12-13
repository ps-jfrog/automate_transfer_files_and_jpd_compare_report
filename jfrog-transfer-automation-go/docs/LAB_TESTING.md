# Testing the Go utility against the two-Artifactory lab

Lab: `sureshv-docker-0` (SOURCE) and `sureshv-docker-1` (TARGET), built with the
`gcp-two-artifactory-migration` skill. Both run Artifactory 7.161.20 with a self-signed certificate.
Everything below was run with the binary installed as `jfrog-transfer-automation`
(`which jfrog-transfer-automation` -> `~/.local/bin/jfrog-transfer-automation`).

## 1. Check that the jf CLI servers reach both JPDs

The JFrog CLI already had two server IDs for the lab: `source` -> `https://sureshv-src.jfrog.farm:8443`
and `target` -> `https://sureshv-tgt.jfrog.farm:8443` (user `migrationuser`, access token).

```sh
jf c show source ; jf c show target          # URL + user (token is masked)
jf rt ping --server-id source                # OK
jf rt ping --server-id target                # OK
jf rt curl --server-id source -k -s api/system/version | grep '"version"'   # 7.161.20
jf rt transfer-files source target --prechecks   # connectivity source -> target: "Connectivity check passed!"
```

(`-k` is only needed because the lab certificate is self-signed. If you have to create the server IDs
yourself: `jf c add source --url=https://172.16.4.4:8443/artifactory --user=admin --password=... --insecure-tls --interactive=false`
and the same for `target` with `https://172.16.4.32:8443/artifactory`.)

## 2. Configuration used

`config.yaml` (copy of `config.sample.yaml`, only the lab-specific keys shown):

```yaml
jfrog:
  source_server_id: "source"
  target_server_id: "target"
  verify_ssl: false                 # self-signed lab certificate
transfer:
  include_repos_file: "repos.txt"   # one repo key per line
  skip_prechecks: false
  mode: "single_command"
  threads: 8
report:
  repo_type: ["local"]
  output_dir: "./runs"
  repos_file_for_comparison: all_repos_to_compare.txt   # needed for the detailed per-repo table
  storage_calculation_wait_seconds: 20
```

Source data: `mvp-billing-npm-local` (6000 npm files, 3.9 MB), `sv-docker-local` (100 files, 40 MB),
`sv-excl-docker-src` (36 files, 9 MB). Before the test the target had `sv-docker-local` already in sync, but
no `mvp-billing-npm-local` or `sv-excl-docker-src`. Transfer needs the repository to exist on the target, so
those two were created empty first (in a real migration `jf rt transfer-config` does this):

```sh
for spec in mvp-billing-npm-local:npm sv-excl-docker-src:docker; do r=${spec%%:*}; t=${spec##*:}
  jf rt curl --server-id target -k -s -XPUT "api/repositories/$r" -H "Content-Type: application/json" \
    -d "{\"key\":\"$r\",\"rclass\":\"local\",\"packageType\":\"$t\"}"
done
```

## 3. The migration

```sh
jfrog-transfer-automation validate  --config config.yaml
jfrog-transfer-automation run-once  --config config.yaml --dry-run      # shows the exact jf command
jfrog-transfer-automation run-once  --config config.yaml --background   # real transfer
jfrog-transfer-automation status    --config config.yaml
```

Result (two repos, `single_command` mode): `Transfer completed in 105.1s`, `summary.json` status
`completed`, comparison report generated. Independent check with AQL on both servers:

| Repo | Files on source | Files on target |
|---|---|---|
| `sv-excl-docker-src` | 28 | 28 |
| `sv-docker-local` | 81 | 81 |
| `mvp-billing-npm-local` | 5326 | 5329 (npm index metadata generated on the target) |

The detailed report (`report` command with `repos_file_for_comparison` set) lists file counts and bytes per
repo: all three repos had equal file counts (36, 100, 6000), identical bytes for the docker repos, and
48 000 bytes more used space on the target for the npm repo.

## 4. Every command, as run

| Command | Result |
|---|---|
| `version` / `--version` | prints version, commit, date, Go version, platform |
| `validate` | resolved both servers and printed the thread summary |
| `run-once --dry-run` | printed the `jf rt transfer-files ...` command, did not transfer |
| `run-once` (`--background`) | transferred; `current_run.json` `completed`; report written |
| `status` | `jf` transfer status + `current_run.json` |
| `monitor --interval 5` | repeated status output |
| `update-threads --threads 4` / `16` | applied through `jf rt transfer-settings`; `status` showed the new thread count |
| `stop` | killed the transfer, `current_run.json` -> `stopped` |
| `resume` | started a new run directory, `resumed_at` recorded, `jf` continued from its saved state |
| `clear-lock` | while a transfer ran: refused (lock held). Afterwards: "Nothing to clear." |
| `report` | detailed comparison report generated without transferring |
| `scheduler` | see section 6 |
| `simulate-missed --days-ago 2` | found 2 missed windows; skipped them because `catch_up_if_missed` was off |
| second `run-once` while one is running | "Run in progress ... Skipping." |
| unknown command | usage text, exit code 2 |

Other behaviour seen on the real servers:

- **Stuck detection:** `jf rt transfer-files` hung in the "Files Diff Handling Phase" of `sv-docker-local` (already
  identical on both sides). After 600 s without log output the tool logged
  `Transfer appears stuck (no log activity for over 600s), restarting (attempt 1/3)` and relaunched.
  The hang is inside `jf`; the workaround was to leave that already-synced repo out of `repos.txt`.
- **`per_repo` mode:** needs `jfrog_cli_home_strategy: "per_repo_isolated"` (with `default`, `jf` reports
  `Files transfer is already running` for the second repo, as the sample config warns). With a self-signed or
  private-CA server the isolated homes also need the trusted certificates, so the Go tool copies
  `~/.jfrog/security/certs/*` into every isolated home. After that, `sv-excl-docker-src`
  completed in its own home with its own log. The npm repo in `per_repo` mode was not run to completion: it
  starts from empty transfer state, and walking the 6000 folders took more than the time I allowed.
- The first full walk of the npm repo took about 13 minutes at 8-16 threads; later runs are deltas and quick.

## 5. Look at the result in the UIs

Both UIs use the VMs' internal IPs (JFrog network/VPN needed) with a self-signed certificate: accept the
browser warning.

| | URL |
|---|---|
| SOURCE (`sureshv-docker-0`) | https://172.16.4.4:8443/ui/ |
| TARGET (`sureshv-docker-1`) | https://172.16.4.32:8443/ui/ |

Login is `admin`; each instance has its own password in
`~/jpd-compose/cfg/sureshv-{src|tgt}/artifactory/bootstrap.creds` on its VM:

```sh
gcloud compute ssh sureshv-docker-0 --zone us-east1-b --tunnel-through-iap --command 'cat ~/jpd-compose/cfg/sureshv-src/artifactory/bootstrap.creds'
gcloud compute ssh sureshv-docker-1 --zone us-east1-b --tunnel-through-iap --command 'cat ~/jpd-compose/cfg/sureshv-tgt/artifactory/bootstrap.creds'
```

Off the VPN, use IAP tunnels instead (one terminal each) and browse `https://localhost:8443/ui/` (source) and
`https://localhost:8543/ui/` (target):

```sh
gcloud compute start-iap-tunnel sureshv-docker-0 8443 --local-host-port=localhost:8443 --zone=us-east1-b
gcloud compute start-iap-tunnel sureshv-docker-1 8443 --local-host-port=localhost:8543 --zone=us-east1-b
```

What to compare in the UI, source against target:

1. **Application -> Artifactory -> Artifacts**: open `mvp-billing-npm-local` and `sv-excl-docker-src`; the trees should match
   (select a repo, the folder/file counts show in the tree; Docker repos show the same images and tags).
2. **Administration -> Monitoring -> Storage** (or **Repositories**): per-repo file counts and used space; press
   *Recalculate* on both first. The numbers match the report in `runs/<timestamp>/reports/comparison-*.txt`.
3. **Application -> Artifactory -> Search -> Quick Search** for a known file name, on both.

Command-line equivalent, no UI needed:

```sh
for s in source target; do
  jf rt curl --server-id $s -k -s -XPOST api/search/aql -H 'Content-Type: text/plain' \
    -d 'items.find({"repo":"mvp-billing-npm-local","type":"file"}).include("name")' | grep '"total"'
done
```

## 6. Running with a schedule

```yaml
schedule:
  timezone: "America/Los_Angeles"
  start_time: "23:00"        # the daily window opens
  end_time: "23:10"          # the transfer is stopped when the window closes
```

```sh
jfrog-transfer-automation scheduler --config config.yaml --background
```

Run at 22:58 with that window: the log showed `Next scheduled run at ... 23:00:00-08:00 (in 79 seconds)`;
at 23:00:06 the transfer started, completed in 45.7 s, the report was generated, and the scheduler logged the next run for
the following day at 23:00. `next_scheduled_run.json`, `last_run_time.json` and `current_run.json` are in the output directory.
`stop` stops the running transfer and writes a `stopped` marker that makes the scheduler leave its loop; to stop an idle
scheduler (waiting for its next window) use `kill <pid>` (the PID is printed by `--background`) or your service manager.
For a service that survives reboots see `examples/` and the README section "Running as a service".
