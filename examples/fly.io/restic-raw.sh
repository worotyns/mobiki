#!/bin/sh
# Runs the restic CLI with the container's runtime defaults (useful for
# manual operations such as restore, dump, ls or snapshots from
# `fly ssh console`, where entrypoint-exported env vars are not inherited).
#
# Examples:
#   restic-raw.sh snapshots --host mobiki
#   restic-raw.sh restore latest --host mobiki --target /tmp/mobiki-restore
#   restic-raw.sh dump latest /data/pages/example/revisions/000001/page.md

set -eu

if [ -z "${RESTIC_PASSWORD_FILE:-}" ] &&
	[ -z "${RESTIC_PASSWORD:-}" ] &&
	[ -z "${RESTIC_PASSWORD_COMMAND:-}" ] &&
	[ -f /run/mobiki/secrets/restic-password ]; then
	RESTIC_PASSWORD_FILE=/run/mobiki/secrets/restic-password
	export RESTIC_PASSWORD_FILE
fi

exec restic "$@"
