# `created_after` vs `downloaded_after`

Two optional settings under `transfer` in `config.yaml` limit which files are transferred by time. They are passed to `jf rt transfer-files` as `--created-after` and `--downloaded-after`. See [`config.sample.yaml`](../config.sample.yaml) for the full `transfer` section.

Leave both as `null` (or omit them) to transfer without a time filter. This is the default.

**Format:** `YYYY-MM-DDTHH:mm:ss.sssZ` (UTC). Quote the value in YAML so it stays a string:

```yaml
transfer:
  created_after: "2026-07-01T00:00:00.000Z"
```

If you write an unquoted ISO timestamp or a bare date (`2026-07-01`), the tool still accepts it and converts it to the `YYYY-MM-DDTHH:mm:ss.sssZ` form before calling `jf`, but quoting is the clearest style.

The two settings look at **different clocks** on the artifact:

| Setting | Question it asks | Simple meaning |
|---------|------------------|----------------|
| `created_after` | When was this file **uploaded / created** in the source repo? | Transfer files created at or after this time. |
| `downloaded_after` | When was this file **last downloaded** from Artifactory? | Transfer files last downloaded at or after this time. |

---

## `created_after`

Transfers files whose create/upload time is at or after the timestamp.

```yaml
transfer:
  created_after: "2024-06-01T00:00:00.000Z"
  downloaded_after: null
```

- JAR uploaded on **June 10** is transferred.
- JAR uploaded on **May 20** is skipped.
- JAR uploaded on June 10 that **nobody ever downloaded** is still transferred.

---

## `downloaded_after`

Transfers files whose **last download time** is at or after the timestamp. Files that were **never downloaded** have no download time and are skipped.

```yaml
transfer:
  created_after: null
  downloaded_after: "2024-06-01T00:00:00.000Z"
```

- File last downloaded on **June 10** is transferred.
- File last downloaded on **May 20** is skipped.
- File **never downloaded** is skipped.

To include **every file that was ever downloaded** while still skipping never-downloaded files, use a far-past timestamp:

```yaml
transfer:
  created_after: null
  downloaded_after: "1970-01-01T00:00:00.000Z"
```

---

## Same repo, three files

Assume the filter date is **June 1, 2024**.

| File | Created | Last downloaded | `created_after` June 1 | `downloaded_after` June 1 |
|------|---------|-----------------|------------------------|---------------------------|
| A | May 1 | June 15 | skip | transfer |
| B | June 10 | never | transfer | skip |
| C | June 10 | June 20 | transfer | transfer |

---

## If both are set

The tool passes both flags to `jf`, and JFrog CLI uses **`created_after` only**; `downloaded_after` is ignored. To skip files that were never downloaded, set **only** `downloaded_after` and leave `created_after` as `null`.

## Checking what will be passed

A dry run prints the exact command without contacting any server:

```bash
jfrog-transfer-automation run-once --config config.yaml --dry-run
```

Look for `--created-after` / `--downloaded-after` in the printed `Command:` line.

## Notes

- The filter applies to every run, including scheduled and resumed runs. If you move the date forward, files older than the new date that have not been transferred yet will no longer be picked up.
- `ignore_state` is independent of these filters; see [MODES.md](MODES.md) for the other `transfer` settings and [QUICKSTART.md](QUICKSTART.md) for a first run.
- Problems? See [TROUBLESHOOTING.md](TROUBLESHOOTING.md).
