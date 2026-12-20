#!/bin/sh
# Runs configured Mobiki backups from the container's cron scheduler.
#
# Configuration comes only from environment variables / Fly secrets (see
# examples/fly.io/README.md). Secrets are never logged. A failing backup logs
# an error and exits non-zero for the cron job, but never stops Mobiki: Mobiki
# is a separate supervisord program, and failures here are isolated.
#
# Backends (both can be enabled at once):
#   restic — when RESTIC_REPOSITORY (or RESTIC_REPOSITORY_FILE) is set
#   git    — when GIT_REMOTE_URL is set, or /data/.git already has an origin

set -eu

log() {
	printf '[backup-cron] %s\n' "$*"
}

DATA_DIR="${MOBIKI_DATA_DIR:-/data}"
LOCK_DIR="/run/mobiki/backup.lock"

acquire_lock() {
	if mkdir "$LOCK_DIR" 2>/dev/null; then
		return 0
	fi
	# Recover a stale lock left by a killed job (e.g. SIGKILL on shutdown).
	old_pid="$(cat "$LOCK_DIR/pid" 2>/dev/null || true)"
	if [ -n "$old_pid" ] && kill -0 "$old_pid" 2>/dev/null; then
		return 1
	fi
	rm -rf "$LOCK_DIR"
	mkdir "$LOCK_DIR" 2>/dev/null
}

if ! acquire_lock; then
	log "another backup is already running; skipping this run"
	exit 0
fi
printf '%s\n' "$$" >"$LOCK_DIR/pid"

cleanup() {
	rm -rf "$LOCK_DIR"
}
trap cleanup EXIT INT TERM

status=0
ran=0

# --- restic (recommended standard backup, encrypted off-site) ---------------
if [ -n "${RESTIC_REPOSITORY:-}" ] || [ -n "${RESTIC_REPOSITORY_FILE:-}" ]; then
	ran=1
	log "starting restic backup"
	if /usr/local/bin/restic-ctl.sh backup; then
		log "restic backup finished"
	else
		rc=$?
		log "ERROR: restic backup failed (exit $rc); Mobiki is unaffected"
		status=1
	fi
fi

# --- optional Git backup (text history/off-site copy) -----------------------
git_configured=0
if [ -n "${GIT_REMOTE_URL:-}" ]; then
	git_configured=1
elif [ -d "$DATA_DIR/.git" ] && git -C "$DATA_DIR" remote get-url origin >/dev/null 2>&1; then
	git_configured=1
fi

if [ "$git_configured" -eq 1 ]; then
	ran=1
	log "starting Git backup"
	export MOBIKI_DATA_DIR="$DATA_DIR"
	if /usr/local/bin/git-ctl.sh; then
		log "Git backup finished"
	else
		rc=$?
		log "ERROR: Git backup failed (exit $rc); Mobiki is unaffected"
		status=1
	fi
fi

if [ "$ran" -eq 0 ]; then
	log "no backup backend configured (set RESTIC_REPOSITORY or GIT_REMOTE_URL); skipping"
fi

exit "$status"
