#!/bin/sh
# Fly.io wrapper entrypoint for Mobiki.
#
# Runs as root (image USER root) only to:
#   1. make the Fly volume /data owned by mobiki (10001:10001),
#   2. resolve the effective config (config.json + optional env overrides),
#   3. decode secret material from Fly secrets into 0600 files under
#      /run/mobiki/secrets (never logged),
# then drops privileges with su-exec and execs supervisord as mobiki.
#
# supervisord then runs Mobiki and supercronic (the backup scheduler) as
# non-root processes in the same Machine/container.

set -eu

log() {
	printf '[mobiki-fly] %s\n' "$*"
}

die() {
	printf '[mobiki-fly] ERROR: %s\n' "$*" >&2
	exit 1
}

APP_UID=10001
APP_GID=10001
DATA_DIR=/data
RUN_DIR=/run/mobiki
SECRETS_DIR="$RUN_DIR/secrets"
CONFIG_SRC=/app/config.json
CONFIG_OUT="$RUN_DIR/config.json"

mkdir -p "$DATA_DIR" "$RUN_DIR" "$SECRETS_DIR" /home/mobiki

if [ "$(id -u)" = "0" ]; then
	# Fly volumes are mounted owned by root. Mobiki, git and restic all run as
	# UID/GID 10001, so make the data tree (including restored files) writable
	# for them. This also covers files copied back by a manual restore.
	log "preparing data directory $DATA_DIR for ${APP_UID}:${APP_GID}"
	chown -R "${APP_UID}:${APP_GID}" "$DATA_DIR"
	chown -R "${APP_UID}:${APP_GID}" "$RUN_DIR" /home/mobiki
fi

[ -f "$CONFIG_SRC" ] || die "config file not found: $CONFIG_SRC"
command -v jq >/dev/null 2>&1 || die "jq is required but was not found"

# Effective config always lives at /run/mobiki/config.json. Optional env
# overrides let users change base_url/site_name via Fly env/secrets without
# rebuilding the image; otherwise values come from the image's /app/config.json.
umask 077
jq --arg base "${MOBIKI_BASE_URL:-}" --arg site "${MOBIKI_SITE_NAME:-}" '
	(if $base != "" then .base_url = $base else . end)
	| (if $site != "" then .site_name = $site else . end)
' "$CONFIG_SRC" >"$CONFIG_OUT.tmp" || die "failed to render effective config from $CONFIG_SRC"
mv "$CONFIG_OUT.tmp" "$CONFIG_OUT"
chown "${APP_UID}:${APP_GID}" "$CONFIG_OUT"
chmod 600 "$CONFIG_OUT"
umask 022

base_url="$(jq -r '.base_url // ""' "$CONFIG_OUT")"
case "$base_url" in
*REPLACE_ME* | "")
	die "base_url is still a placeholder (https://REPLACE_ME.fly.dev). Edit examples/fly.io/config.fly.example.json before deploy, or set MOBIKI_BASE_URL (e.g. fly secrets set MOBIKI_BASE_URL=https://<app>.fly.dev or [env] in fly.toml)."
	;;
https://*) ;;
*)
	die "base_url must use https:// on Fly.io (WebAuthn/passkeys require HTTPS): $base_url"
	;;
esac
log "configuration ready (base_url=$base_url)"

# Decode a base64 Fly secret into a file with strict permissions.
# Returns 1 (without error) when the environment variable is not set.
decode_b64_secret() {
	name="$1"
	dest="$2"
	mode="$3"
	value="$(printenv "$name" 2>/dev/null || true)"
	if [ -z "$value" ]; then
		return 1
	fi
	umask 077
	if ! printf '%s' "$value" | tr -d ' \t\r\n' | base64 -d >"$dest" 2>/dev/null; then
		rm -f "$dest"
		umask 022
		die "failed to base64-decode secret $name"
	fi
	umask 022
	if [ ! -s "$dest" ]; then
		rm -f "$dest"
		die "secret $name decoded to an empty value"
	fi
	chown "${APP_UID}:${APP_GID}" "$dest"
	chmod "$mode" "$dest"
	log "prepared secret file for $name"
	return 0
}

# --- Git backup credentials -------------------------------------------------
GIT_KNOWN_HOSTS_FILE=""
if decode_b64_secret GIT_SSH_PRIVATE_KEY_B64 "$SECRETS_DIR/git_ssh_key" 600; then
	if [ -z "${GIT_SSH_KEY_FILE:-}" ]; then
		GIT_SSH_KEY_FILE="$SECRETS_DIR/git_ssh_key"
		export GIT_SSH_KEY_FILE
	fi
fi

if decode_b64_secret GIT_KNOWN_HOSTS_B64 "$SECRETS_DIR/git_known_hosts" 600; then
	GIT_KNOWN_HOSTS_FILE="$SECRETS_DIR/git_known_hosts"
fi

if [ -n "${GIT_SSH_KEY_FILE:-}" ] && [ -n "$GIT_KNOWN_HOSTS_FILE" ] && [ -z "${GIT_SSH_COMMAND:-}" ]; then
	escaped_key_file="$(printf '%s' "$GIT_SSH_KEY_FILE" | sed "s/'/'\\\\''/g")"
	escaped_known_hosts="$(printf '%s' "$GIT_KNOWN_HOSTS_FILE" | sed "s/'/'\\\\''/g")"
	GIT_SSH_COMMAND="ssh -i '$escaped_key_file' -o IdentitiesOnly=yes -o UserKnownHostsFile='$escaped_known_hosts' -o StrictHostKeyChecking=yes"
	export GIT_SSH_COMMAND
fi

# HTTPS token support: git calls GIT_ASKPASS; the token stays in the
# environment and is never written to the volume or logged.
if [ -n "${GIT_HTTPS_TOKEN:-}" ]; then
	ASKPASS="$SECRETS_DIR/git-askpass.sh"
	cat >"$ASKPASS" <<'EOF'
#!/bin/sh
case "$1" in
*Username* | *username*) printf '%s\n' "${GIT_HTTPS_USER:-x-access-token}" ;;
*Password* | *password*) printf '%s\n' "${GIT_HTTPS_TOKEN:-}" ;;
*) exit 1 ;;
esac
EOF
	chown "${APP_UID}:${APP_GID}" "$ASKPASS"
	chmod 700 "$ASKPASS"
	export GIT_ASKPASS="$ASKPASS"
	log "configured GIT_ASKPASS for HTTPS Git remote"
fi

# --- Restic credentials -----------------------------------------------------
if decode_b64_secret RESTIC_PASSWORD_B64 "$SECRETS_DIR/restic-password" 600; then
	if [ -z "${RESTIC_PASSWORD_FILE:-}" ]; then
		RESTIC_PASSWORD_FILE="$SECRETS_DIR/restic-password"
		export RESTIC_PASSWORD_FILE
	fi
fi

# --- Environment for Mobiki and backup scripts ------------------------------
# backup-restic.sh and git-backup.sh both use these variables.
export MOBIKI_ROOT=/
export MOBIKI_DATA_DIR="$DATA_DIR"
export MOBIKI_CONFIG_FILE="$CONFIG_OUT"
export HOME=/home/mobiki

# Scheduler autostart flag consumed by supervisord (%(ENV_SCHEDULER_AUTOSTART)s).
case "${BACKUP_SCHEDULER:-on}" in
0 | false | FALSE | no | NO | off | OFF | disabled)
	SCHEDULER_AUTOSTART=false
	log "backup scheduler disabled (BACKUP_SCHEDULER=${BACKUP_SCHEDULER})"
	;;
*)
	SCHEDULER_AUTOSTART=true
	;;
esac
export SCHEDULER_AUTOSTART

# Keep supervisord's pkg_resources deprecation warning out of fly logs.
PYTHONWARNINGS=ignore::UserWarning
export PYTHONWARNINGS

# Ensure runtime directories are owned by the unprivileged user.
if [ "$(id -u)" = "0" ]; then
	chown "${APP_UID}:${APP_GID}" "$RUN_DIR" "$SECRETS_DIR"
	chmod 750 "$RUN_DIR"
	chmod 700 "$SECRETS_DIR"
	log "dropping privileges to mobiki (${APP_UID}:${APP_GID}) and starting supervisord"
	exec su-exec mobiki:mobiki /usr/bin/supervisord -c /etc/mobiki/supervisord.conf
fi

# Local testing path when the container is started with --user 10001:10001.
log "starting supervisord as existing non-root user"
exec /usr/bin/supervisord -c /etc/mobiki/supervisord.conf
