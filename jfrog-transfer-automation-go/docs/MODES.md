# Transfer Modes in Detail

The `transfer` section of `config.yaml` ([`config.sample.yaml`](../config.sample.yaml)) selects how `jf rt transfer-files` is driven. This guide explains the two modes, the JFrog CLI home strategies, and every thread/monitoring knob. For first-time setup see [QUICKSTART.md](QUICKSTART.md); for installation see [INSTALL.md](INSTALL.md).

| Setting | `single_command` | `per_repo` |
|---|---|---|
| `threads` | used (the only tuning knob) | per-repo ceiling |
| `batch_size` | ignored | repos run in parallel |
| `max_total_threads` | ignored | global cap across processes |
| `adaptive_threads` | ignored | redistributes freed threads |
| `jfrog_cli_home_strategy` | `default` (isolated homes are not used) | **must be `per_repo_isolated`** |
| `stuck_timeout_seconds` | restarts the whole combined transfer | restarts only the stuck repo |
| `poll_interval_seconds` | used | used |
| Per-repo logs `logs/<repo>.log` | yes (demultiplexed) | yes (written directly) |

---

## `mode: "single_command"`

One JFrog CLI process is launched and transfers **all repos together**. JFrog CLI processes the repos in `--include-repos` **sequentially**, in list order.

**Uses**
- `threads`: passed to that single process (applied with `jf rt transfer-settings` before the run).
- `stuck_timeout_seconds`: restart the combined transfer if it makes no progress for N seconds. Progress is the modification time of the raw output log `<output_dir>/<timestamp>/logs/transfer.log`.
- `poll_interval_seconds`: how often the monitor checks for completion, staleness, `schedule.end_time`, and a user-invoked `stop`.

**Ignores**: `batch_size`, `max_total_threads`, `adaptive_threads`, and `per_repo_isolated` homes.

The transfer runs as a monitored background process, so `end_time` and `stuck_timeout_seconds` are enforced even in the middle of a transfer.

### Logging

All repos share one process, so the raw output is a single stream. It is always written in full to `logs/transfer.log`. In addition, a demultiplexer splits it into `logs/<repo>.log` by watching the CLI's own per-repo phase markers (for example `for repo 'X'`). Caveats:

1. The split relies on the CLI's log wording, so treat `logs/transfer.log` as the authoritative fallback if a per-repo file looks incomplete.
2. Lines printed before the first repo marker (connectivity checks, banners) appear only in `logs/transfer.log`.

### Stuck detection and restarts

Stuck detection looks only at `logs/transfer.log`. Because repos are processed one at a time, a hang in the active repo always makes that file go stale. On a stall the whole transfer is killed and **re-invoked with the entire repo list from the top** (state is kept by JFrog CLI, so finished work is not repeated). There are at most `transfer.max_restarts` restart attempts (default **3**; **0** disables restarts, so a stall fails the run straight away); after that the run is marked `partial`. Use `per_repo` mode if you need a restart scoped to one repo.

### Tuning

Pick `threads`. Start conservative (for example 32 to 128), watch source Artifactory CPU and network, and raise it if the source copes.

```yaml
transfer:
  mode: "single_command"
  threads: 128
  stuck_timeout_seconds: 600
```

**Best for:** small to medium repo sets (roughly under 20 repos) handled by one process.

---

## `mode: "per_repo"`

One JFrog CLI process **per repo**, run in parallel batches.

**Uses**
- `batch_size`: how many repos run in parallel at once.
- `threads`: the **ceiling** for each repo's process.
- `max_total_threads`: the **global cap** across all processes in a batch.
- `adaptive_threads`: when `true`, threads freed by repos that finish early are handed to the repos still running. When `false`, freed capacity is left idle (predictable load).
- `stuck_timeout_seconds`: restart a repo that makes no progress for N seconds.
- `jfrog_cli_home_strategy`: must be `per_repo_isolated` (see below).

Per-repo thread count in each batch:

```
per_repo_threads = min(threads, max_total_threads / active_repos_in_batch)
```

(integer division, never less than 1; with `max_total_threads: null` the cap is off and the total is `batch_size x threads`).

Batches run one after another: the repo list is cut into groups of `batch_size`, each group is started together, and the next group starts when every repo in the current one has finished (or failed).

### Validation rules

`jfrog-transfer-automation validate` rejects:
- `max_total_threads` smaller than 1, or smaller than `batch_size`;
- `adaptive_threads: true` without `max_total_threads`.

It also prints the effective per-repo threads and maximum total load so you can sanity-check a configuration before starting.

### Pattern 1: simple, predictable load (no adaptive)

```yaml
transfer:
  mode: "per_repo"
  threads: 256              # each repo gets 256 threads
  batch_size: 4             # 4 repos in parallel
  max_total_threads: 1024   # safety cap = 4 x 256
  adaptive_threads: false
  stuck_timeout_seconds: 600
  jfrog_cli_home_strategy: "per_repo_isolated"
```

Constant 1024 total threads while all 4 run; the total drops as repos finish.

### Pattern 2: maximum throughput (adaptive)

Set `threads` equal to `max_total_threads` so freed capacity can be redistributed.

```yaml
transfer:
  mode: "per_repo"
  threads: 1024             # per-repo ceiling = global cap
  batch_size: 4
  max_total_threads: 1024
  adaptive_threads: true
  stuck_timeout_seconds: 600
  jfrog_cli_home_strategy: "per_repo_isolated"
```

Starts at 256 per repo (4 x 256). When 2 repos finish, the remaining 2 are boosted to 512 each; with 1 left, it gets 1024. Total load stays near 1024.

### Stuck detection and 401 retry

- **Stuck:** a repo whose `logs/<repo>.log` has not been modified for `stuck_timeout_seconds` is killed and restarted, up to `transfer.max_restarts` attempts (default **3**; **0** disables). After that it is marked failed and the batch continues without it.
- **401 retry:** if a repo's process exits non-zero and its log shows a 401 on the access token (a stale token in an isolated home), the first home's configuration is re-synced to that repo's home and the repo is restarted, sharing the same `transfer.max_restarts` budget (with `0`, a 401 failure is not retried).
- A repo that fails for any other reason is recorded as failed; the run ends `partial` if any repo failed.

---

## CLI home strategies

JFrog CLI allows only **one active transfer session per CLI home**.

### `default`

All commands use the shared JFrog CLI home (`~/.jfrog`, or `JFROG_CLI_HOME_DIR` if set). Fine for `single_command`.

> Do **not** combine `default` with `mode: "per_repo"`. Concurrent repos in a batch share one home and `jf` fails with `[Error] Files transfer is already running`. The tool does not stop you from configuring this combination, so set `per_repo_isolated` whenever you use `per_repo`.

### `per_repo_isolated`

Each repo gets its own CLI home at `<output_dir>/cli_homes/<repo>/`. These homes are **persistent across runs**, so JFrog CLI's transfer state (needed for delta syncs) is preserved.

How the homes are prepared:
1. The first repo's home is bootstrapped from your default home (the source and target server entries are exported and imported) and validated with `--prechecks`. If the check fails, that home is deleted and bootstrapped once more with fresh configs.
2. That known-good configuration file is copied to every other repo's home so all repos use identical credentials.
3. Certificates trusted by the default home (`<home>/security/certs`) are copied into each isolated home so private-CA or self-signed servers keep working. Existing files are never overwritten.

`update-threads` (see below) operates on every home under `cli_homes/`.

---

## Changing threads on the fly

```bash
jfrog-transfer-automation update-threads --config config.yaml --threads 128
```

This sets the thread count (default: `transfer.threads`) in the default home, or in every isolated home, via `jf rt transfer-settings`. The setting is read by JFrog CLI at transfer start, so it takes effect for transfers started afterwards.

## Per-run log layout

```
<output_dir>/
  run.log                      scheduler-level log
  current_run.json  last_run_time.json  next_scheduled_run.json  .lock
  cli_homes/<repo>/            only with per_repo_isolated
  <YYYYMMDD_HHMMSS>/
    run.log
    summary.json
    logs/transfer.log          single_command: full combined stream
    logs/<repo>.log            both modes
```

---

## Quick decision guide

| Situation | Mode | Key settings |
|---|---|---|
| Few repos (< 20), you just want it to work | `single_command` | `threads` |
| Many repos, want parallelism | `per_repo` + `per_repo_isolated` | `threads`, `batch_size`, `max_total_threads` |
| Same, plus maximum throughput | add `adaptive_threads: true` | `threads = max_total_threads` |
| Recover automatically from stuck transfers | both modes | `stuck_timeout_seconds` |
| Restart only the one stuck repo | `per_repo` only | `stuck_timeout_seconds` |
| Per-repo log files | both modes | none |

## Rule of thumb

1. Pick your mode first.
2. Set `max_total_threads` to the **total** load your source Artifactory can handle (for example 1024).
3. Not adaptive: `threads = max_total_threads / batch_size` (for example 256).
4. Adaptive: `threads = max_total_threads` (for example 1024).
5. Ramp up gradually while watching source CPU and network.

See also: [SCHEDULER_GUIDE.md](SCHEDULER_GUIDE.md), [TROUBLESHOOTING.md](TROUBLESHOOTING.md), [CREATED_VS_DOWNLOADED_AFTER.md](CREATED_VS_DOWNLOADED_AFTER.md).
