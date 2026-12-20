# Optional Git backup

English | [Polski](../pl/GIT_BACKUP.md) | [Español](../es/GIT_BACKUP.md)

Git backup is optional and independent of Mobiki's built-in page revisions.
[`scripts/git-backup.sh`](../../scripts/git-backup.sh) commits selected files
from the data directory and pushes them to a remote repository. It is not a
replacement for [restic](BACKUP.md): Git does not encrypt data and can retain
large binary assets forever.

## Requirements and options

The script requires `git`, `bash`, a Mobiki data directory, a remote repository,
and credentials. It accepts environment variables and equivalent command-line
flags:

| Variable | Flag | Default / purpose |
|---|---|---|
| `MOBIKI_DATA_DIR` | `--data-dir PATH` | `./data` |
| `GIT_REMOTE_URL` | `--remote-url URL` | Remote `origin`; required if not configured already |
| `GIT_BRANCH` | `--branch NAME` | `main` |
| `GIT_USER_NAME` | `--user-name NAME` | `Mobiki Backup` |
| `GIT_USER_EMAIL` | `--user-email EMAIL` | `mobiki-backup@localhost` |
| `GIT_SSH_KEY_FILE` | `--ssh-key-file PATH` | Optional private key |
| `GIT_BACKUP_INCLUDE_DRAFTS` | `--include-drafts` / `--no-drafts` | `0` |
| `GIT_BACKUP_INCLUDE_ASSETS` | `--include-assets` / `--no-assets` | `1` |

Boolean values accept `0/1`, `true/false`, `yes/no`, and `on/off`. By default,
the backup includes `pages/`, `authors/`, `.gitignore`, and `assets/`; drafts
are excluded. Indexes, sessions, secrets, environment files, logs, caches,
temporary files and upload jobs are excluded. The generated `.gitignore` and
the script's managed `.git/info/exclude` rules provide additional safeguards.

## Configure and run

Use an empty **private** remote repository. SSH deploy keys with write access
to that repository are recommended; verify the host key and keep the private
key outside `data_dir`. For HTTPS, use a credential helper or askpass, not a
token embedded in the remote URL.

```sh
export MOBIKI_DATA_DIR=/var/lib/mobiki/data
export GIT_REMOTE_URL=git@github.com:your-account/mobiki-backup.git
export GIT_BRANCH=main
export GIT_USER_NAME="Mobiki Backup"
export GIT_USER_EMAIL=backup@example.com
export GIT_SSH_KEY_FILE="$HOME/.ssh/mobiki-backup"
scripts/git-backup.sh
```

The first run initializes the repository, sets local Git identity, configures
`origin`, commits changes and pushes the selected branch. Later runs do not
create empty commits. A rejected push returns an error; the script never uses
force push, reset, clean, or automatic rebase.

Schedule the script with a systemd timer or cron. Keep credentials in a
permission-restricted environment file outside the repository. The optional
[Compose sidecar](../../docker-compose.git-backup.yml) shares the
`mobiki-data` volume and can be run with:

```sh
docker compose -f docker-compose.yml -f docker-compose.git-backup.yml \
  --profile git-backup run --rm git-backup
```

## Restore and security

Inspect history with `git -C <data-dir> log --oneline`. Restore individual
files carefully, preferably while Mobiki is stopped; write to a temporary file
and rename it atomically, then restart Mobiki or call authenticated
`POST /api/reindex`. Do not replace only one revision file without checking
the corresponding manifest.

Keep the remote private: Git does not encrypt pages, author records or assets.
Use least-privilege credentials, exclude drafts unless needed, and consider
`GIT_BACKUP_INCLUDE_ASSETS=0` for large assets. Never store tokens or private
keys in the data directory. For complete recovery, encrypted backups and
restore drills, use [restic](BACKUP.md).
