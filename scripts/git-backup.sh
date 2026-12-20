#!/usr/bin/env bash
# Optional Git backup for Mobiki data directory.
#
# Initializes a Git repository in the data directory (if needed), commits changed
# files with a dated message, and pushes the branch without forcing history.
# Never runs destructive commands (reset --hard, clean, checkout, rebase) on the
# data directory. Safe to run repeatedly (e.g. from cron or a systemd timer).
#
# Configuration: environment variables and/or CLI flags. See docs/en/GIT_BACKUP.md.

set -euo pipefail

log() {
	printf '[git-backup] %s\n' "$*"
}

fail() {
	printf '[git-backup] ERROR: %s\n' "$*" >&2
	exit 1
}

usage() {
	cat <<'EOF'
Usage: scripts/git-backup.sh [options]

Env / flag configuration (flags take precedence):
  MOBIKI_DATA_DIR / --data-dir PATH        Data directory (default: ./data)
  GIT_REMOTE_URL / --remote-url URL        Remote URL for 'origin' (required unless
                                            the data repo already has an origin)
  GIT_BRANCH / --branch NAME               Branch to commit and push (default: main)
  GIT_USER_NAME / --user-name NAME         Git author name (default: Mobiki Backup)
  GIT_USER_EMAIL / --user-email EMAIL      Git author email (default: mobiki-backup@localhost)
  GIT_SSH_KEY_FILE / --ssh-key-file PATH   Private SSH key used via GIT_SSH_COMMAND
  GIT_SSH_COMMAND                          Full ssh command (advanced; not logged)
  GIT_BACKUP_INCLUDE_DRAFTS / --include-drafts   Include drafts/ (default: 0)
  GIT_BACKUP_INCLUDE_ASSETS / --include-assets   Include assets/ (default: 1)
  --no-drafts / --no-assets                Disable drafts/ or assets/ backup
  -h, --help                               Show this help

Secrets (tokens, SSH keys) are never written to the repo or printed; keep them in
the environment or files outside the data directory. Git runs with
GIT_TERMINAL_PROMPT=0, so a missing credential fails instead of hanging.
EOF
}

DATA_DIR="${MOBIKI_DATA_DIR:-./data}"
REMOTE_URL="${GIT_REMOTE_URL:-}"
BRANCH="${GIT_BRANCH:-main}"
USER_NAME="${GIT_USER_NAME:-Mobiki Backup}"
USER_EMAIL="${GIT_USER_EMAIL:-mobiki-backup@localhost}"
SSH_KEY_FILE="${GIT_SSH_KEY_FILE:-}"
INCLUDE_DRAFTS_RAW="${GIT_BACKUP_INCLUDE_DRAFTS:-0}"
INCLUDE_ASSETS_RAW="${GIT_BACKUP_INCLUDE_ASSETS:-1}"

while [ "$#" -gt 0 ]; do
	case "$1" in
	--data-dir)
		[ "$#" -ge 2 ] || fail "--data-dir requires a value"
		DATA_DIR="$2"
		shift 2
		;;
	--data-dir=*)
		DATA_DIR="${1#*=}"
		shift
		;;
	--remote-url)
		[ "$#" -ge 2 ] || fail "--remote-url requires a value"
		REMOTE_URL="$2"
		shift 2
		;;
	--remote-url=*)
		REMOTE_URL="${1#*=}"
		shift
		;;
	--branch)
		[ "$#" -ge 2 ] || fail "--branch requires a value"
		BRANCH="$2"
		shift 2
		;;
	--branch=*)
		BRANCH="${1#*=}"
		shift
		;;
	--user-name)
		[ "$#" -ge 2 ] || fail "--user-name requires a value"
		USER_NAME="$2"
		shift 2
		;;
	--user-name=*)
		USER_NAME="${1#*=}"
		shift
		;;
	--user-email)
		[ "$#" -ge 2 ] || fail "--user-email requires a value"
		USER_EMAIL="$2"
		shift 2
		;;
	--user-email=*)
		USER_EMAIL="${1#*=}"
		shift
		;;
	--ssh-key-file)
		[ "$#" -ge 2 ] || fail "--ssh-key-file requires a value"
		SSH_KEY_FILE="$2"
		shift 2
		;;
	--ssh-key-file=*)
		SSH_KEY_FILE="${1#*=}"
		shift
		;;
	--include-drafts)
		INCLUDE_DRAFTS_RAW=1
		shift
		;;
	--no-drafts)
		INCLUDE_DRAFTS_RAW=0
		shift
		;;
	--include-assets)
		INCLUDE_ASSETS_RAW=1
		shift
		;;
	--no-assets)
		INCLUDE_ASSETS_RAW=0
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		fail "unknown argument: $1 (try --help)"
		;;
	esac
done

# Parse booleans without bash 4-only case conversion (macOS ships bash 3.2).
parse_bool() {
	local name="$1" raw lowered
	raw="$2"
	lowered="$(printf '%s' "$raw" | tr '[:upper:]' '[:lower:]')"
	case "$lowered" in
	1 | true | yes | on) printf '1' ;;
	0 | false | no | off | '') printf '0' ;;
	*) fail "invalid boolean for $name: '$raw' (expected 0/1, true/false, yes/no)" ;;
	esac
}

INCLUDE_DRAFTS="$(parse_bool GIT_BACKUP_INCLUDE_DRAFTS "$INCLUDE_DRAFTS_RAW")"
INCLUDE_ASSETS="$(parse_bool GIT_BACKUP_INCLUDE_ASSETS "$INCLUDE_ASSETS_RAW")"

command -v git >/dev/null 2>&1 || fail "git is required but was not found in PATH"
has_control_chars() {
	case "$1" in
	*[[:cntrl:]]*) return 0 ;;
	*) return 1 ;;
	esac
}
if has_control_chars "$BRANCH"; then fail "GIT_BRANCH must not contain control characters"; fi
if has_control_chars "$REMOTE_URL"; then fail "GIT_REMOTE_URL must not contain control characters"; fi
if has_control_chars "$USER_NAME"; then fail "GIT_USER_NAME must not contain control characters"; fi
if has_control_chars "$USER_EMAIL"; then fail "GIT_USER_EMAIL must not contain control characters"; fi
if has_control_chars "$SSH_KEY_FILE"; then fail "GIT_SSH_KEY_FILE must not contain control characters"; fi
if has_control_chars "$DATA_DIR"; then fail "MOBIKI_DATA_DIR must not contain control characters"; fi
[ -d "$DATA_DIR" ] || fail "data directory not found: $DATA_DIR"
DATA_DIR_ABS="$(cd -- "$DATA_DIR" && pwd -P)"
[ -n "$BRANCH" ] || fail "GIT_BRANCH must not be empty"
git check-ref-format --branch "$BRANCH" >/dev/null 2>&1 ||
	fail "invalid branch name: $BRANCH"

if [ -n "$SSH_KEY_FILE" ]; then
	[ -f "$SSH_KEY_FILE" ] && [ -r "$SSH_KEY_FILE" ] ||
		fail "GIT_SSH_KEY_FILE is not a readable file"
	if [ -z "${GIT_SSH_COMMAND:-}" ]; then
		escaped_key="$(printf '%s' "$SSH_KEY_FILE" | sed "s/'/'\\\\''/g")"
		GIT_SSH_COMMAND="ssh -i '$escaped_key' -o IdentitiesOnly=yes"
		export GIT_SSH_COMMAND
	fi
fi

# Fail fast instead of waiting for interactive credential input (cron/systemd).
export GIT_TERMINAL_PROMPT=0

git_data() {
	git -C "$DATA_DIR_ABS" "$@"
}

if [ ! -d "$DATA_DIR_ABS/.git" ]; then
	log "initializing git repository in $DATA_DIR_ABS"
	git_data init -q
	git_data symbolic-ref HEAD "refs/heads/$BRANCH"
else
	current_branch="$(git_data symbolic-ref --quiet --short HEAD 2>/dev/null || true)"
	if [ -z "$current_branch" ]; then
		fail "existing git repository is in detached HEAD state; check out branch '$BRANCH' manually"
	fi
	if [ "$current_branch" != "$BRANCH" ]; then
		fail "existing git repository is on branch '$current_branch' but GIT_BRANCH is '$BRANCH'; set GIT_BRANCH to match (refusing to switch branches)"
	fi
fi

git_data config user.name "$USER_NAME"
git_data config user.email "$USER_EMAIL"

if [ -n "$REMOTE_URL" ]; then
	# Refuse credentials embedded in an HTTP(S) remote URL (including the
	# username-only token form, case-insensitive scheme): git error output
	# could otherwise echo them into logs. Use GIT_ASKPASS or SSH instead.
	lower_remote_url="$(printf '%s' "$REMOTE_URL" | tr '[:upper:]' '[:lower:]')"
	case "$lower_remote_url" in
	http://*@* | https://*@*)
		fail "GIT_REMOTE_URL must not embed credentials; use GIT_ASKPASS (GIT_HTTPS_TOKEN) or SSH"
		;;
	esac
fi

if [ -n "$REMOTE_URL" ]; then
	if existing_url="$(git_data remote get-url origin 2>/dev/null)"; then
		if [ "$existing_url" != "$REMOTE_URL" ]; then
			git_data remote set-url origin "$REMOTE_URL"
		fi
	else
		git_data remote add origin "$REMOTE_URL"
	fi
fi

if ! git_data remote get-url origin >/dev/null 2>&1; then
	fail "no git remote configured: set GIT_REMOTE_URL or add an 'origin' remote in $DATA_DIR_ABS"
fi

# Defense in depth: ignore secrets/cache/temp even if the data .gitignore is
# older or was edited by the user. These entries live only in .git/info/exclude.
# The managed block is rewritten on each run so drafts/assets toggles apply.
info_exclude="$DATA_DIR_ABS/.git/info/exclude"
mkdir -p "$DATA_DIR_ABS/.git/info"
[ -e "$info_exclude" ] || : >"$info_exclude"
tmp_exclude="$(mktemp "$DATA_DIR_ABS/.git/info/exclude.XXXXXX")"
cleanup_tmp_exclude() {
	[ -z "$tmp_exclude" ] || rm -f "$tmp_exclude"
}
trap cleanup_tmp_exclude EXIT
exclude_start="# >>> mobiki git-backup managed excludes >>>"
exclude_end="# <<< mobiki git-backup managed excludes <<<"
awk -v start="$exclude_start" -v end="$exclude_end" '
	$0 == start { skip = 1; next }
	$0 == end { skip = 0; next }
	!skip { print }
' "$info_exclude" >"$tmp_exclude"
{
	printf '%s\n' "$exclude_start"
	printf '%s\n' \
		'*.log' \
		'*.pid' \
		'.env' \
		'.env.*' \
		'secrets/' \
		'sessions/' \
		'tmp/' \
		'temp/' \
		'*.tmp' \
		'logs/' \
		'cache/' \
		'indexes/'
	if [ "$INCLUDE_DRAFTS" = "0" ]; then
		printf '%s\n' 'drafts/'
	fi
	if [ "$INCLUDE_ASSETS" = "0" ]; then
		printf '%s\n' 'assets/'
	fi
	printf '%s\n' "$exclude_end"
} >>"$tmp_exclude"
chmod 644 "$tmp_exclude"
mv "$tmp_exclude" "$info_exclude"
tmp_exclude=""

git_data add -A

# Excluded paths may already be tracked from an earlier run; keep them out of
# the commit without touching working-tree data.
unstage_path() {
	local path="$1"
	if git_data rev-parse --verify --quiet HEAD >/dev/null &&
		[ -n "$(git_data ls-files -- "$path")" ]; then
		git_data restore --staged -- "$path"
	fi
}
if [ "$INCLUDE_DRAFTS" = "0" ]; then
	unstage_path drafts
fi
if [ "$INCLUDE_ASSETS" = "0" ]; then
	unstage_path assets
fi

# drafts/ is ignored by the generated data .gitignore; opt in with force-add.
if [ "$INCLUDE_DRAFTS" = "1" ] && [ -d "$DATA_DIR_ABS/drafts" ]; then
	git_data add -f -- drafts
fi

if git_data diff --cached --quiet; then
	log "no changes to commit"
else
	timestamp="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
	git_data commit -q -m "backup: $timestamp"
	log "committed changes ($timestamp)"
fi

if ! git_data rev-parse --verify --quiet HEAD >/dev/null; then
	log "no commits yet; skipping push"
	exit 0
fi

log "pushing $BRANCH to origin"
if ! git_data push --set-upstream origin "$BRANCH"; then
	fail "git push failed (remote may be ahead or rejected the update); no force push was attempted. Reconcile manually, e.g. 'git -C \"$DATA_DIR_ABS\" pull --rebase origin \"$BRANCH\"'"
fi
log "push complete"
