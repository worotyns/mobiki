# Mobiki on Fly.io

English | [Polski](README.pl.md) | [Español](README.es.md)

Complete example for deploying Mobiki to [Fly.io](https://fly.io/): one
Machine, one persistent `/data` volume, HTTPS/passkeys, configuration through
the image plus environment variables, and an in-container backup scheduler
for **restic** and optional **Git**.

## What this example runs

`fly.toml` configures HTTP on port `8080`, forced HTTPS, `/healthz`, one
`mobiki_data` volume mounted at `/data`, and no scale-to-zero. The wrapper
`Dockerfile` uses `ghcr.io/worotyns/mobiki:1.0.0` by default (override
`BASE_IMAGE`) and adds Git/SSH, restic `0.20.0`, supervisord, supercronic,
su-exec and jq. The entrypoint prepares the volume/config/secrets, then
drops to UID/GID `10001`. Supervisord runs Mobiki and the scheduler;
supercronic invokes `backup-cron.sh` hourly at minute 17 UTC. The scheduler
can be disabled with `BACKUP_SCHEDULER=off`.

Fly does not share one mounted volume across multiple Machines. Mobiki sessions
and edit locks are in memory, so **run exactly one Machine and one Mobiki
process**. Do not enable horizontal scaling or scale-to-zero.

See the general [deployment guide](../../docs/en/DEPLOYMENT.md),
[backup and restore](../../docs/en/BACKUP.md), and
[Git backup](../../docs/en/GIT_BACKUP.md).

## Requirements and app setup

You need a Fly.io account, `flyctl`, a cloned Mobiki repository, and (for
backups) an off-site restic repository and/or a private Git remote. Run build
and deploy commands from the repository root.

Edit `examples/fly.io/fly.toml`: set a unique `app` name and `primary_region`.
Choose the final public HTTPS URL before registering authors. Either edit
`examples/fly.io/config.fly.example.json` or set the overrides in `[env]`:

```toml
[env]
BACKUP_SCHEDULER = "on"
MOBIKI_BASE_URL = "https://mobiki-example.fly.dev"
MOBIKI_SITE_NAME = "My Wiki"
```

`MOBIKI_BASE_URL` must be a real `https://` origin; a `REPLACE_ME` placeholder
stops startup. WebAuthn passkeys are tied to the domain in `base_url`; changing
it after author registration requires registering passkeys again. Add a
certificate for a custom domain with `fly certs add <domain> -a <app>`.

Create one app and one volume in the configured region:

```sh
fly apps create mobiki-example
fly volumes create mobiki_data --region fra --size 1 --snapshot-retention 7 -a mobiki-example
```

The volume name must match `[mounts].source` in `fly.toml`. Keep one volume
and one Machine. If using `fly launch`, review that it did not overwrite
`fly.toml` and create the volume if needed.

## Secrets and backups

Use `fly secrets set`; do not commit secrets, put them in `fly.toml`, or bake
them into the image. `fly secrets list -a mobiki-example` shows names/digests.
Setting a secret restarts the Machine.

### Restic (recommended)

Generate and safely retain a strong password. Keep a copy in a password
manager; losing it makes the repository unrecoverable:

```sh
umask 077
openssl rand -base64 48 | tr -d '\n' > restic-password.txt
```

Example using S3 (the bucket must already exist):

```sh
fly secrets set -a mobiki-example \
  RESTIC_REPOSITORY="s3:s3.eu-central-1.amazonaws.com/mobiki-backups" \
  AWS_ACCESS_KEY_ID="REPLACE_ME" \
  AWS_SECRET_ACCESS_KEY="REPLACE_ME" \
  AWS_DEFAULT_REGION="eu-central-1" \
  RESTIC_PASSWORD_B64="$(base64 < restic-password.txt | tr -d '\n')"
```

For Backblaze B2, use `RESTIC_REPOSITORY="b2:mobiki-backups"`,
`B2_ACCOUNT_ID`, and `B2_ACCOUNT_KEY`. The entrypoint decodes
`RESTIC_PASSWORD_B64` into a mode-`0600` file and sets `RESTIC_PASSWORD_FILE`.
`RESTIC_PASSWORD` is also supported. Optional settings include
`MOBIKI_BACKUP_DRAFTS=0`, `RESTIC_CHECK_AFTER_BACKUP=0`, `RESTIC_HOST`,
`RESTIC_TAG`, and `RESTIC_KEEP_DAILY`/`WEEKLY`/`MONTHLY`.

Initialize once after deployment:

```sh
fly ssh console -C "/usr/local/bin/restic-ctl.sh init" -a mobiki-example
```

### Optional Git text backup

Create a **private, empty** remote. For SSH, create a deploy key, grant it
write access to that repository, verify GitHub's published host-key
fingerprint, then send the key and known-hosts file as base64 secrets:

```sh
ssh-keygen -t ed25519 -N '' -C mobiki-backup-fly -f ./mobiki-backup-key
ssh-keyscan -t ed25519 github.com > ./mobiki-known-hosts
fly secrets set -a mobiki-example \
  GIT_REMOTE_URL="git@github.com:REPLACE_ME/mobiki-backup.git" \
  GIT_SSH_PRIVATE_KEY_B64="$(base64 < ./mobiki-backup-key | tr -d '\n')" \
  GIT_KNOWN_HOSTS_B64="$(base64 < ./mobiki-known-hosts | tr -d '\n')"
rm -f ./mobiki-backup-key ./mobiki-known-hosts
```

For HTTPS, configure `GIT_REMOTE_URL`, `GIT_HTTPS_TOKEN`, and
`GIT_HTTPS_USER` (usually `x-access-token` for GitHub or `oauth2` for GitLab).
The token is passed via environment/askpass, not embedded in the URL. The
script never force-pushes. Git does not encrypt data; large assets remain in
history, so consider `GIT_BACKUP_INCLUDE_ASSETS=0` and rely on restic.
`GIT_BACKUP_INCLUDE_DRAFTS` defaults to `0`; `GIT_BRANCH` defaults to `main`.

## Deploy and verify

From the repository root:

```sh
fly deploy -c examples/fly.io/fly.toml
```

The wrapper image defaults to `ghcr.io/worotyns/mobiki:1.0.0`; override it
with `--build-arg BASE_IMAGE=ghcr.io/worotyns/mobiki:<tag>` if needed. Check:

```sh
fly logs -a mobiki-example
curl -fsS https://mobiki-example.fly.dev/healthz
```

Register the first author at `https://mobiki-example.fly.dev/register`. Create
a test page using `/create`. Check the processes and volume:

```sh
fly ssh console -C "supervisorctl -c /etc/mobiki/supervisord.conf status" -a mobiki-example
fly ssh console -C "ls -la /data && df -h /data" -a mobiki-example
```

Run a manual backup and inspect snapshots/logs:

```sh
fly ssh console -C "/usr/local/bin/backup-cron.sh" -a mobiki-example
fly ssh console -C "/usr/local/bin/restic-ctl.sh snapshots" -a mobiki-example
fly logs -a mobiki-example
```

The scheduler runs hourly at minute 17 UTC. A backup failure is logged and
does not stop Mobiki. Change `examples/fly.io/crontab` and redeploy to change
the schedule.

## Restore

Fly volume snapshots are a convenient additional layer (seven-day retention
in this example), not an off-site backup. Create/list snapshots with
`fly volumes snapshots create <volume-id>` and
`fly volumes snapshots list <volume-id>`. Restore to a new volume for
rollback.

For restic, stop the supervised processes and restore to staging first:

```sh
fly ssh console -C "supervisorctl -c /etc/mobiki/supervisord.conf stop all" -a mobiki-example
fly ssh console -C "/usr/local/bin/restic-raw.sh restore latest --host mobiki --target /tmp/mobiki-restore" -a mobiki-example
```

Inspect `/tmp/mobiki-restore/data`, then retain a fallback and copy recovered
files into `/data`; restore ownership with `chown -R 10001:10001 /data` and
remove `/data/indexes` to rebuild indexes. The effective config is generated
from the image and environment, so adjust `base_url`/`site_name` there rather
than replacing `/run/mobiki/config.json`. Restart `mobiki` and `scheduler`
with `supervisorctl`; verify HTTPS, `/healthz`, pages, assets, and passkey
login. Consult the full [restic restore guide](../../docs/en/BACKUP.md).

For one file from Git, use `git -C /data show <commit>:pages/.../page.md`.
Write to a temporary file and rename atomically, or stop Mobiki; afterwards
restart it or call authenticated `POST /api/reindex`.

## Upgrades and troubleshooting

To upgrade Mobiki, change `BASE_IMAGE` or deploy with
`--build-arg BASE_IMAGE=ghcr.io/worotyns/mobiki:<tag>`. The volume and secrets
persist. Check logs and `/healthz` after deployment, and avoid upgrading during
a backup. To change restic, update the pinned `RESTIC_VERSION` build argument
and perform a restore test.

If startup fails, check logs for a placeholder/invalid HTTPS `base_url`, app
name/region and volume mount. Use `supervisorctl status` to check process
health and `df -h /data` for capacity. Disable the scheduler with
`BACKUP_SCHEDULER=off` and redeploy if necessary; manual
`backup-cron.sh` runs still work.

## Security and limitations

The entrypoint starts as root briefly to own the Fly volume and create
mode-`0600` secrets, then runs Mobiki, scheduler and supervisord as UID/GID
`10001`. The recursive `chown` can delay startup on very large volumes.
`supervisorctl` uses a local `0700` socket, not exposed publicly; SSH access
to the Machine is privileged.

This example keeps one Machine running 24/7 and incurs Machine, volume and
snapshot costs. Fly snapshots are not an off-site 3-2-1 backup; use restic to
an external repository and test restores. Git is optional, unencrypted, and
large binaries remain in history. See the [security audit](../../docs/en/SECURITY_AUDIT.md).
