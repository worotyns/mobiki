# Backup and restore

English | [Polski](../pl/BACKUP.md) | [Español](../es/BACKUP.md)

The recommended standard is [restic](https://restic.net/): encrypted,
deduplicated snapshots of Mobiki's data directory and configuration. Git is an
optional supplement, not a replacement for restic; see [Git backup](GIT_BACKUP.md).
For S3-hosted assets, the bucket requires its own protection; see
[Object storage](OBJECT_STORAGE.md).

## What to back up

Back up `data_dir` and the configuration file (normally `config.json`):

- `pages/`: published page manifests and immutable Markdown/JSON revisions.
- `authors/`: author records and public WebAuthn credentials. Without these,
  users cannot sign in after a restore.
- `assets/`: uploaded files when using the filesystem backend.
- `drafts/`: unpublished work; include it only if desired.
- `config.json`: especially important because WebAuthn RP ID/origin comes from
  `base_url`.

Do not back up rebuildable `indexes/`, transient `upload-jobs/`, temporary
files, logs, `.env`, or secret directories. With `asset_storage.backend: "s3"`,
asset objects are stored in the bucket rather than `data/assets/`; protect
that bucket with versioning, replication, or a separate backup. Never lose
the restic password: without it, encrypted snapshots cannot be recovered.

Publishing is atomic per page, but a live backup is not a transaction across
all pages. Stop Mobiki for the most consistent snapshot, or schedule backups
when no edits or publishing are in progress. Drafts are best-effort if copied
while the server is running.

## Restic with Docker Compose

The provided `docker-compose.backup.yml` is for one-shot `run --rm` commands,
not `up -d`. It mounts `./data` and `./config.json` read-only, a password file,
a repository at `/repository`, and a restore staging directory at `/restore`.
Prepare the password and repository outside source control:

```sh
cp .env.example .env
cp config.example.json config.json
mkdir -p secrets && chmod 700 secrets
umask 077
openssl rand -base64 48 > secrets/restic-password
chmod 600 secrets/restic-password
docker compose -f docker-compose.backup.yml run --rm restic init
```

Create a snapshot:

```sh
docker compose -f docker-compose.backup.yml run --rm restic backup \
  --host mobiki --tag mobiki \
  --exclude '*.tmp' --exclude '.tmp-*' \
  --exclude /data/indexes --exclude /data/tmp --exclude /data/temp \
  --exclude /data/cache --exclude /data/sessions --exclude /data/secrets \
  --exclude /data/upload-jobs \
  --exclude /data/.env --exclude '/data/.env.*' \
  /data /config.json
```

Drafts are included by default. To omit them, add `--exclude /data/drafts`.
For remote repositories, set `RESTIC_REPOSITORY` and provider credentials in
the untracked `.env`; do not put credentials in compose files.

Review and verify snapshots regularly:

```sh
docker compose -f docker-compose.backup.yml run --rm restic snapshots --host mobiki
docker compose -f docker-compose.backup.yml run --rm restic check --host mobiki --tag mobiki
docker compose -f docker-compose.backup.yml run --rm restic forget \
  --host mobiki --tag mobiki --keep-daily 7 --keep-weekly 4 --keep-monthly 6 --prune
```

For deeper verification, use `check --read-data-subset=10%` periodically.
The host script [`scripts/backup-restic.sh`](../../scripts/backup-restic.sh)
offers `init`, `backup`, `snapshots`, and `check` operations and is documented
in the [Polish guide](../pl/BACKUP.md); its variables include
`RESTIC_REPOSITORY`, `RESTIC_PASSWORD_FILE`, `MOBIKI_DATA_DIR`,
`MOBIKI_CONFIG_FILE`, `MOBIKI_BACKUP_DRAFTS`, and retention/check controls.

## Restore safely

Always restore to a new staging directory first. Never restore directly over
production data without retaining a fallback copy. For the Compose example:

```sh
export RESTIC_RESTORE_PATH="$(pwd)/../mobiki-restore"
mkdir -p "$RESTIC_RESTORE_PATH"
docker compose -f docker-compose.backup.yml run --rm restic \
  restore latest --host mobiki --target /restore
```

Inspect the restored `data/` and `config.json`, then stop Mobiki. Move the
current data directory aside, copy the staged files into place, remove
`data/indexes/` to force a rebuild, and make sure the runtime user owns the
files. For a container, the default UID/GID is `10001:10001`. Restore the
matching configuration as well: changing `base_url` breaks existing passkeys.
Restart Mobiki, check `/healthz`, open pages and assets, and sign in. Sessions
are in memory, so a restart always requires signing in again.

To restore one page, use `restic restore <snapshot-id> --target /restore
--include '/data/pages/<path>'`. To extract one file, use `restic dump
<snapshot-id> /data/pages/<path>/revisions/NNNNNN/page.md`. Validate the
manifest and revision files together before replacing a live page. After
external edits, restart the server or call authenticated `POST /api/reindex`.

Test restores regularly on a separate directory and port. See the
[Polish guide](../pl/BACKUP.md) for a detailed restore drill and the
[deployment guide](DEPLOYMENT.md) for container operations.
