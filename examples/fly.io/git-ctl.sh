#!/bin/sh
# Runs scripts/git-backup.sh with the container's runtime defaults.
#
# Like restic-ctl.sh, this makes manual `fly ssh console -C` runs use the same
# decoded SSH key/known_hosts/askpass files as the cron scheduler, without
# logging any secret values.

set -eu

SECRETS_DIR=/run/mobiki/secrets

if [ -z "${GIT_SSH_KEY_FILE:-}" ] && [ -f "$SECRETS_DIR/git_ssh_key" ]; then
	GIT_SSH_KEY_FILE="$SECRETS_DIR/git_ssh_key"
	export GIT_SSH_KEY_FILE
fi

if [ -z "${GIT_SSH_COMMAND:-}" ] && [ -n "${GIT_SSH_KEY_FILE:-}" ] && [ -f "$SECRETS_DIR/git_known_hosts" ]; then
	escaped_key_file="$(printf '%s' "$GIT_SSH_KEY_FILE" | sed "s/'/'\\\\''/g")"
	escaped_known_hosts="$(printf '%s' "${SECRETS_DIR}/git_known_hosts" | sed "s/'/'\\\\''/g")"
	GIT_SSH_COMMAND="ssh -i '$escaped_key_file' -o IdentitiesOnly=yes -o UserKnownHostsFile='$escaped_known_hosts' -o StrictHostKeyChecking=yes"
	export GIT_SSH_COMMAND
fi

if [ -z "${GIT_ASKPASS:-}" ] && [ -x "$SECRETS_DIR/git-askpass.sh" ]; then
	GIT_ASKPASS="$SECRETS_DIR/git-askpass.sh"
	export GIT_ASKPASS
fi

MOBIKI_DATA_DIR="${MOBIKI_DATA_DIR:-/data}"
export MOBIKI_DATA_DIR

exec /opt/mobiki/scripts/git-backup.sh "$@"
