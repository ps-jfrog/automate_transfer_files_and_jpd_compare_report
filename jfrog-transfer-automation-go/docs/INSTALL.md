# Installation and prerequisites

`jfrog-transfer-automation` is a single static binary with no runtime dependencies of its own. This page
covers what you need around it: the JFrog CLI, server IDs, access tokens, network access and, optionally,
SMTP for email notifications.

1. [Install the binary](#1-install-the-binary)
2. [Install the JFrog CLI](#2-install-the-jfrog-cli-jf)
3. [Create access tokens](#3-create-access-tokens)
4. [Configure the server IDs](#4-configure-the-server-ids-with-jf-c-add)
5. [Data-transfer plugin (older JFrog CLI versions)](#data-transfer-plugin-older-jfrog-cli-versions)
6. [Network requirements](#network-requirements)
7. [Optional: SMTP for email notifications](#optional-smtp-for-email-notifications)
8. [Create the config and verify](#create-the-config-and-verify)
9. [Running unattended](#running-unattended)

## 1. Install the binary

Download the archive for your platform and put the binary on `PATH`: see
[Installing a release](../README.md#installing-a-release) (macOS, Linux, Windows, checksum verification and
upgrading). Confirm it works:

```bash
jfrog-transfer-automation version
```

## 2. Install the JFrog CLI (`jf`)

The tool drives `jf rt transfer-files`, so `jf` must be installed on the machine that runs the transfer and be
on `PATH` for the account that runs the tool (or set `jfrog.jfrog_cli_path` to its full path). Get it from
[jfrog.com/getcli](https://jfrog.com/getcli/) and check:

```bash
jf --version
```

Use a current JFrog CLI release; `transfer-files`, `transfer-settings` and `--created-after` /
`--downloaded-after` are only available in recent versions.

## 3. Create access tokens

The tool needs an access token for the source and one for the target. Transfers require **admin** rights on
both instances.

In the JFrog Platform UI, as an admin:

1. Go to **Administration > User Management > Access Tokens** (on older versions: **Administration >
   Identity and Access > Access Tokens**).
2. Click **Generate Token**, choose **Scoped Token**, set the scope to **Admin**, and give it an expiry that
   covers the whole migration (transfers can run for days or weeks).
3. Copy the token once; it is not shown again. Do not put it in `config.yaml` or share it.

Or with the CLI, using an existing admin login (see `jf atc --help` for the scope options of your CLI version):

```bash
jf atc --server-id=<server-id> --grant-admin --expiry=<seconds>
```

Use a finite expiry that covers the migration if your policy requires one.

## 4. Configure the server IDs with `jf c add`

Register each instance once in the `jf` configuration; the automation reads the URL and token from there.

```bash
jf c add source-server \
  --url=https://source.example.com \
  --access-token=<SOURCE_ADMIN_TOKEN> \
  --interactive=false

jf c add target-server \
  --url=https://target.example.com \
  --access-token=<TARGET_ADMIN_TOKEN> \
  --interactive=false

jf c show          # list configured server IDs
jf c show source-server
```

Use `--url` for the platform base URL. Then put the IDs in `config.yaml`:

```yaml
jfrog:
  jfrog_cli_path: "jf"
  source_server_id: "source-server"
  target_server_id: "target-server"
```

Verify connectivity and credentials:

```bash
jf rt ping --server-id=source-server
jf rt ping --server-id=target-server
jfrog-transfer-automation validate --config config.yaml
```

`validate` fails with a list of the available IDs if an ID is not configured.

Notes:

- The `jf` configuration belongs to the OS account. If the tool runs as a different user (a service account,
  `sudo`, a scheduled task), run `jf c add` as that user.
- In restricted environments where tokens must not be stored in the `jf` configuration, the tokens can be
  provided as `JFROG_SOURCE_ACCESS_TOKEN` and `JFROG_TARGET_ACCESS_TOKEN` environment variables, or as
  `jfrog.source_access_token` / `jfrog.target_access_token` (and `source_url` / `target_url`) in
  `config.yaml`. The server IDs must still exist for `jf rt transfer-files` itself.
- If an instance uses a private CA or self-signed certificate, add the certificate to the `jf` configuration
  (`~/.jfrog/security/certs/`); with `per_repo_isolated` the tool copies those certificates into every isolated
  CLI home. `jfrog.verify_ssl: false` only affects the tool's own HTTP calls (reports), not `jf`.

## Data-transfer plugin (older JFrog CLI versions)

Current JFrog CLI versions (for example 2.137) do not need any plugin on the source Artifactory: `jf rt transfer-files`
works directly, and `jf rt transfer-plugin-install` is deprecated and only prints a notice. Older CLI/Artifactory
combinations still required the data-transfer user plugin on the source. If `--prechecks` fails on an old setup, either
upgrade the JFrog CLI (`jf --version`) or install the plugin as described in the JFrog documentation on
[migrating with the JFrog CLI](https://docs.jfrog.com/integrations/docs/cli-for-jfrog-cloud-transfer).

## Network requirements

| From | To | Port | Why |
|---|---|---|---|
| Host running the tool (`jf`) | Source Artifactory | 443 (or your HTTPS port) | CLI calls, status, reports |
| Host running the tool (`jf`) | Target Artifactory | 443 | CLI calls, reports |
| Source Artifactory | Target Artifactory | 443 | The file transfer itself |
| Host running the tool | SMTP server (optional) | 587 (STARTTLS) | Email notification |
| Host running the tool | Webhook URL (optional) | 443 | Webhook notification |

- HTTP proxies are honoured through the usual `HTTPS_PROXY` / `NO_PROXY` environment variables.
- Allow-list the target's hostname on the source's outbound firewall; the pre-flight check tells you if the
  source cannot reach the target.
- The host needs enough disk for `report.output_dir` (logs, per-run reports and, with `per_repo_isolated`, one
  CLI home per repo).

## Optional: SMTP for email notifications

Email is only needed if you set `notify.method: "email"`. The tool connects with STARTTLS (port 587 by
default) and verifies the server certificate. The password is never stored in the config; the config names an
environment variable:

```yaml
notify:
  method: "email"
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    smtp_user: "automation@example.com"
    smtp_password_env: "SMTP_PASSWORD"
    to: ["team@example.com"]
    from: "jfrog-automation@example.com"
```

```bash
export SMTP_PASSWORD='<password>'      # in the environment of whatever runs the tool
```

For a relay with a self-signed or mismatched certificate set
`JFROG_TRANSFER_SMTP_INSECURE_SKIP_VERIFY=1`. Webhook notifications need no extra setup
(`notify.method: "webhook"`, `webhook.url`, optional `webhook.headers`). Details: [QUICKSTART.md](QUICKSTART.md#notifications).

## Create the config and verify

```bash
cp config.sample.yaml config.yaml        # also: ../config.sample.yaml in this repo
# edit: server IDs, repo list file, schedule, transfer mode
jfrog-transfer-automation validate --config config.yaml
jfrog-transfer-automation run-once --config config.yaml --dry-run
```

Relative paths in `config.yaml` resolve against the config file's directory. Continue with
[QUICKSTART.md](QUICKSTART.md).

## Running unattended

For a schedule that survives logout and reboot, run the scheduler as a service (systemd on Linux, Task
Scheduler on Windows) or detach it with `--background`; see
[Running as a service](../README.md#running-as-a-service) and [SCHEDULER_GUIDE.md](SCHEDULER_GUIDE.md).
Whatever runs the tool must have the `jf` server IDs configured and write access to `output_dir`.

To verify a running service:

```bash
jfrog-transfer-automation status  --config config.yaml
jfrog-transfer-automation monitor --config config.yaml
ls runs/                      # one timestamped directory per run
tail -f runs/*/run.log
```

## Quick troubleshooting

| Symptom | Check |
|---|---|
| `jf: command not found` | Install `jf` or set `jfrog.jfrog_cli_path`; check `PATH` for the account running the tool |
| `Server ID '...' not found in JFrog CLI configuration` | `jf c show`; run `jf c add` as the same user that runs the tool |
| `--prechecks` fails | Admin token on both sides, source can reach target |
| Service starts then stops | Use absolute paths for `--config`; confirm the service user can read it and write `output_dir` |
| Another run holds the lock | `jfrog-transfer-automation clear-lock --config config.yaml` if nothing is running |

More in [TROUBLESHOOTING.md](TROUBLESHOOTING.md).
