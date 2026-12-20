#!/bin/sh
# Starts the backup scheduler (supercronic) as the mobiki user.
# Set BACKUP_SCHEDULER=off in fly.toml [env] or via fly secrets to disable it.

set -eu

log() {
	printf '[scheduler] %s\n' "$*"
}

case "${BACKUP_SCHEDULER:-on}" in
0 | false | FALSE | no | NO | off | OFF | disabled)
	log "backup scheduler disabled (BACKUP_SCHEDULER=${BACKUP_SCHEDULER})"
	exit 0
	;;
esac

command -v supercronic >/dev/null 2>&1 || {
	log "ERROR: supercronic not found"
	exit 1
}

log "starting supercronic with /etc/mobiki/crontab"
# -no-reap: supervisord is PID 1 and reaps children; supercronic is not PID 1.
exec /usr/bin/supercronic -no-reap /etc/mobiki/crontab
