#!/usr/bin/env bash
# Mobiki restic backup helper.
#
# Configuration is done exclusively through environment variables (never through
# command-line passwords). See docs/en/BACKUP.md for the full standard.
#
# Required:
#   RESTIC_REPOSITORY            restic repository (local path or s3:/b2:/sftp: URL)
#   RESTIC_PASSWORD_FILE         path to a chmod 600 password file outside the repo
#                                (or RESTIC_PASSWORD / RESTIC_PASSWORD_COMMAND)
#
# Optional:
#   MOBIKI_ROOT                  directory containing data/ (default: repo root)
#   MOBIKI_DATA_DIR              data directory, relative to MOBIKI_ROOT or absolute (default: data)
#   MOBIKI_CONFIG_FILE           config file, relative to MOBIKI_ROOT or absolute (default: config.json;
#                                set to empty string to skip config)
#   MOBIKI_BACKUP_DRAFTS         include data/drafts (default: 1; set 0 to exclude drafts)
#   RESTIC_HOST                  snapshot host label (default: mobiki)
#   RESTIC_TAG                   snapshot tag (default: mobiki)
#   RESTIC_KEEP_DAILY            retention days (default: 7)
#   RESTIC_KEEP_WEEKLY           retention weeks (default: 4)
#   RESTIC_KEEP_MONTHLY          retention months (default: 6)
#   RESTIC_CHECK_AFTER_BACKUP    run `restic check` after backup (default: 1; 0 disables)
#   RESTIC_CHECK_READ_DATA_SUBSET optional subset for check, e.g. 10% (default: unset)
#   RESTIC_BIN                   restic binary (default: restic)
#
# Usage:
#   scripts/backup-restic.sh [backup]
#   scripts/backup-restic.sh init
#   scripts/backup-restic.sh check
#   scripts/backup-restic.sh snapshots [extra restic args]
#   scripts/backup-restic.sh help
#
# Never commit .env, secrets/, or the backup repository to Git.

set -euo pipefail
umask 077

RESTIC_BIN="${RESTIC_BIN:-restic}"
HOST="${RESTIC_HOST:-mobiki}"
TAG="${RESTIC_TAG:-mobiki}"
KEEP_DAILY="${RESTIC_KEEP_DAILY:-7}"
KEEP_WEEKLY="${RESTIC_KEEP_WEEKLY:-4}"
KEEP_MONTHLY="${RESTIC_KEEP_MONTHLY:-6}"
CHECK_AFTER_BACKUP="${RESTIC_CHECK_AFTER_BACKUP:-1}"
CHECK_READ_DATA_SUBSET="${RESTIC_CHECK_READ_DATA_SUBSET:-}"

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
DEFAULT_ROOT="$(cd -- "${SCRIPT_DIR}/.." && pwd -P)"

usage() {
  cat <<'EOF'
Usage: scripts/backup-restic.sh <command>

Commands:
  backup      Create a snapshot, apply retention policy, and check the repository (default)
  init        Initialize a new restic repository (run once)
  check       Verify repository integrity (optionally with RESTIC_CHECK_READ_DATA_SUBSET=10%)
  snapshots   List snapshots (extra arguments are passed to `restic snapshots`)
  help        Show this help

Required environment:
  RESTIC_REPOSITORY           restic repository (local path or remote URL)
  RESTIC_PASSWORD_FILE        password file outside the repo with mode 600
                              (or RESTIC_PASSWORD / RESTIC_PASSWORD_COMMAND)

Important optional environment:
  MOBIKI_ROOT                 directory containing data/ (default: project root)
  MOBIKI_DATA_DIR             data directory (default: data)
  MOBIKI_CONFIG_FILE          config file (default: config.json; empty string skips it)
  MOBIKI_BACKUP_DRAFTS        include drafts/ (default: 1; set 0 to exclude)
  RESTIC_HOST                 snapshot host label (default: mobiki)
  RESTIC_TAG                  snapshot tag (default: mobiki)
  RESTIC_KEEP_DAILY           default: 7
  RESTIC_KEEP_WEEKLY          default: 4
  RESTIC_KEEP_MONTHLY         default: 6
  RESTIC_CHECK_AFTER_BACKUP   default: 1 (set 0 to skip check after backup)
  RESTIC_CHECK_READ_DATA_SUBSET e.g. "10%" for stronger checks
  RESTIC_BIN                  restic binary path (default: restic)

Backup includes:
  data/ (excluding indexes/, cache/, sessions/, secrets/, tmp/, temp/, upload-jobs/, .env*, *.tmp, .tmp-*)
  and the config file, unless it is located inside data/ or MOBIKI_CONFIG_FILE is empty.

Snapshots are labeled with --host "$RESTIC_HOST" --tag "$RESTIC_TAG".
The password is never printed or passed on the command line.
EOF
}

info() { printf '[backup-restic] %s\n' "$*" >&2; }
warn() { printf '[backup-restic] warning: %s\n' "$*" >&2; }
die() { printf '[backup-restic] error: %s\n' "$*" >&2; exit 1; }

validate_positive_int() {
  local name="$1"
  local value="$2"
  case "$value" in
    ''|*[!0-9]*|0) die "${name} must be a positive integer (got '${value}')" ;;
  esac
}

parse_bool() {
  local name="$1"
  local value="$2"
  case "$value" in
    1|true|TRUE|yes|YES|on|ON) printf '1\n' ;;
    0|false|FALSE|no|NO|off|OFF) printf '0\n' ;;
    *) die "${name} must be 1/0, true/false, yes/no, or on/off (got '${value}')" ;;
  esac
}

require_restic_bin() {
  if ! command -v "${RESTIC_BIN}" >/dev/null 2>&1; then
    die "restic binary not found: ${RESTIC_BIN} (install restic or set RESTIC_BIN)"
  fi
}

require_restic_env() {
  if [[ -z "${RESTIC_REPOSITORY:-}" && -z "${RESTIC_REPOSITORY_FILE:-}" ]]; then
    die "RESTIC_REPOSITORY (or RESTIC_REPOSITORY_FILE) is not set"
  fi
  if [[ -n "${RESTIC_REPOSITORY_FILE:-}" && ( ! -f "${RESTIC_REPOSITORY_FILE}" || ! -r "${RESTIC_REPOSITORY_FILE}" ) ]]; then
    die "RESTIC_REPOSITORY_FILE is not a readable file: ${RESTIC_REPOSITORY_FILE}"
  fi
  if [[ -z "${RESTIC_PASSWORD:-}" && -z "${RESTIC_PASSWORD_FILE:-}" && -z "${RESTIC_PASSWORD_COMMAND:-}" ]]; then
    die "set RESTIC_PASSWORD_FILE (recommended) or RESTIC_PASSWORD / RESTIC_PASSWORD_COMMAND"
  fi
  if [[ -n "${RESTIC_PASSWORD_FILE:-}" ]]; then
    if [[ ! -f "${RESTIC_PASSWORD_FILE}" || ! -r "${RESTIC_PASSWORD_FILE}" ]]; then
      die "RESTIC_PASSWORD_FILE is not a readable file: ${RESTIC_PASSWORD_FILE}"
    fi
    local perms=""
    perms="$(stat -c '%a' "${RESTIC_PASSWORD_FILE}" 2>/dev/null || stat -f '%Lp' "${RESTIC_PASSWORD_FILE}" 2>/dev/null || true)"
    case "${perms}" in
      [0-7]00|'') ;;
      *) die "RESTIC_PASSWORD_FILE must be private (mode ${perms}); run: chmod 600 ${RESTIC_PASSWORD_FILE}" ;;
    esac
  fi
  if [[ -n "${RESTIC_HOST:-}" && "${RESTIC_HOST}" == -* ]]; then
    die "RESTIC_HOST must not start with '-'"
  fi
  if [[ -n "${RESTIC_TAG:-}" && "${RESTIC_TAG}" == -* ]]; then
    die "RESTIC_TAG must not start with '-'"
  fi
  if [[ "${HOST}" == *[[:cntrl:]]* ]]; then
    die "RESTIC_HOST must not contain control characters"
  fi
  if [[ "${TAG}" == *[[:cntrl:]]* ]]; then
    die "RESTIC_TAG must not contain control characters"
  fi
}

# Resolve data/config paths and build the backup target and exclusion lists.
prepare_targets() {
  local root="${MOBIKI_ROOT:-${DEFAULT_ROOT}}"
  if [[ ! -d "${root}" ]]; then
    die "MOBIKI_ROOT is not a directory: ${root}"
  fi
  cd -- "${root}"

  local data_dir="${MOBIKI_DATA_DIR:-data}"
  if [[ ! -d "${data_dir}" ]]; then
    die "data directory not found: ${data_dir} (resolved from ${root}; set MOBIKI_DATA_DIR)"
  fi
  local data_abs=""
  data_abs="$(cd -- "${data_dir}" && pwd -P)"

  local drafts_mode=""
  drafts_mode="$(parse_bool MOBIKI_BACKUP_DRAFTS "${MOBIKI_BACKUP_DRAFTS:-1}")"

  local config_file="${MOBIKI_CONFIG_FILE-config.json}"
  local include_config=0
  local config_abs=""
  if [[ -n "${config_file}" ]]; then
    if [[ -f "${config_file}" ]]; then
      local config_dir=""
      config_dir="$(cd -- "$(dirname -- "${config_file}")" && pwd -P)" ||
        die "cannot resolve config file directory: ${config_file}"
      config_abs="${config_dir}/$(basename -- "${config_file}")"
      include_config=1
    else
      warn "config file not found: ${config_file}; continuing without it (set MOBIKI_CONFIG_FILE or set it to empty to skip)"
    fi
  fi

  # Absolute targets always start with '/', so a directory or config named
  # like an option (for example '-x') can never be parsed as a restic flag.
  TARGETS=("${data_abs}")
  if [[ "${include_config}" -eq 1 ]]; then
    TARGETS+=("${config_abs}")
  fi

  EXCLUDES=(
    --exclude "${data_abs}/indexes"
    --exclude "${data_abs}/tmp"
    --exclude "${data_abs}/temp"
    --exclude "${data_abs}/cache"
    --exclude "${data_abs}/sessions"
    --exclude "${data_abs}/secrets"
    --exclude "${data_abs}/upload-jobs"
    --exclude "${data_abs}/.env"
    --exclude "${data_abs}/.env.*"
    --exclude '*.tmp'
    --exclude '.tmp-*'
  )
  if [[ "${drafts_mode}" -eq 0 ]]; then
    EXCLUDES+=(--exclude "${data_abs}/drafts")
  fi
}

run_check() {
  local args=(check --host "${HOST}" --tag "${TAG}")
  if [[ -n "${CHECK_READ_DATA_SUBSET}" ]]; then
    args+=("--read-data-subset=${CHECK_READ_DATA_SUBSET}")
  fi
  info "Checking repository integrity"
  if "${RESTIC_BIN}" "${args[@]}"; then
    return 0
  else
    local rc=$?
    die "restic check failed (exit ${rc})"
  fi
}

cmd_init() {
  require_restic_bin
  require_restic_env
  info "Initializing restic repository"
  if "${RESTIC_BIN}" init; then
    info "Repository initialized"
  else
    local rc=$?
    die "restic init failed (exit ${rc}); if the repository already exists, skip init"
  fi
}

cmd_backup() {
  require_restic_bin
  require_restic_env
  validate_positive_int RESTIC_KEEP_DAILY "${KEEP_DAILY}"
  validate_positive_int RESTIC_KEEP_WEEKLY "${KEEP_WEEKLY}"
  validate_positive_int RESTIC_KEEP_MONTHLY "${KEEP_MONTHLY}"
  local check_mode=""
  check_mode="$(parse_bool RESTIC_CHECK_AFTER_BACKUP "${CHECK_AFTER_BACKUP}")"

  prepare_targets

  local repo_label="${RESTIC_REPOSITORY:-${RESTIC_REPOSITORY_FILE:-<repository>}}"
  if [[ "${repo_label}" == *@* ]]; then
    # Do not echo credentials or user info embedded in a repository URL.
    repo_label="<repository>"
  fi
  info "Backing up Mobiki data to ${repo_label}"
  if "${RESTIC_BIN}" backup \
    --host "${HOST}" \
    --tag "${TAG}" \
    "${EXCLUDES[@]}" \
    "${TARGETS[@]}"; then
    :
  else
    local rc=$?
    if [[ "${rc}" -eq 10 ]]; then
      die "restic repository does not exist (exit 10); run '$0 init' first or check RESTIC_REPOSITORY"
    fi
    die "restic backup failed (exit ${rc})"
  fi

  info "Applying retention policy (daily=${KEEP_DAILY}, weekly=${KEEP_WEEKLY}, monthly=${KEEP_MONTHLY}, prune)"
  if "${RESTIC_BIN}" forget \
    --host "${HOST}" \
    --tag "${TAG}" \
    --keep-daily "${KEEP_DAILY}" \
    --keep-weekly "${KEEP_WEEKLY}" \
    --keep-monthly "${KEEP_MONTHLY}" \
    --prune; then
    :
  else
    local rc=$?
    die "restic forget/prune failed (exit ${rc})"
  fi

  if [[ "${check_mode}" -eq 1 ]]; then
    run_check
  fi

  info "Backup complete"
}

cmd_check() {
  require_restic_bin
  require_restic_env
  run_check
  info "Repository check complete"
}

cmd_snapshots() {
  require_restic_bin
  require_restic_env
  if "${RESTIC_BIN}" snapshots --host "${HOST}" "$@"; then
    :
  else
    local rc=$?
    if [[ "${rc}" -eq 10 ]]; then
      die "restic repository does not exist (exit 10); run '$0 init' first"
    fi
    die "restic snapshots failed (exit ${rc})"
  fi
}

main() {
  local command="${1:-backup}"
  if [[ "$#" -gt 0 ]]; then
    shift
  fi

  case "${command}" in
    backup)
      [[ "$#" -eq 0 ]] || die "backup does not accept extra arguments"
      cmd_backup
      ;;
    init)
      [[ "$#" -eq 0 ]] || die "init does not accept extra arguments"
      cmd_init
      ;;
    check)
      [[ "$#" -eq 0 ]] || die "check does not accept extra arguments"
      cmd_check
      ;;
    snapshots)
      cmd_snapshots "$@"
      ;;
    help|-h|--help)
      usage
      ;;
    *)
      die "unknown command '${command}' (use: backup, init, check, snapshots, help)"
      ;;
  esac
}

main "$@"
