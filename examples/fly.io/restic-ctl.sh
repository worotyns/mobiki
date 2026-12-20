#!/bin/sh
# Runs scripts/backup-restic.sh with the container's runtime defaults.
#
# The entrypoint exports these variables for processes started by supervisor
# (cron), but `fly ssh console -C` starts a fresh process that only sees the
# Fly env/secrets. This wrapper fills in the decoded password file and paths so
# manual commands match scheduled backups.
#
# Usage (same as scripts/backup-restic.sh):
#   restic-ctl.sh init
#   restic-ctl.sh backup
#   restic-ctl.sh snapshots
#   restic-ctl.sh check

set -eu

if [ -z "${RESTIC_PASSWORD_FILE:-}" ] && [ -f /run/mobiki/secrets/restic-password ]; then
	RESTIC_PASSWORD_FILE=/run/mobiki/secrets/restic-password
	export RESTIC_PASSWORD_FILE
fi

MOBIKI_ROOT="${MOBIKI_ROOT:-/}"
MOBIKI_DATA_DIR="${MOBIKI_DATA_DIR:-/data}"
MOBIKI_CONFIG_FILE="${MOBIKI_CONFIG_FILE:-/run/mobiki/config.json}"
export MOBIKI_ROOT MOBIKI_DATA_DIR MOBIKI_CONFIG_FILE

exec /opt/mobiki/scripts/backup-restic.sh "$@"
