# syntax=docker/dockerfile:1

# Fly.io wrapper image for Mobiki (#34).
#
# Build context: repository root. The published Mobiki image (#33) already
# contains /app/mobiki and runs it as UID/GID 10001. This wrapper adds backup
# tooling (git, ssh, restic), supervisord + supercronic, and an entrypoint that
# prepares the Fly volume and secrets as root, then drops privileges.
#
# Local build from the repository root:
#   podman build -f examples/fly.io/Dockerfile -t mobiki-fly:local .
#   # or with a base image built from the root Dockerfile:
#   podman build -t mobiki:local .
#   podman build -f examples/fly.io/Dockerfile --build-arg BASE_IMAGE=mobiki:local -t mobiki-fly:local .
#
# Fly deploy (from repository root):
#   fly deploy -c examples/fly.io/fly.toml
#   # or override the tag/image:
#   fly deploy -c examples/fly.io/fly.toml --build-arg BASE_IMAGE=ghcr.io/worotyns/mobiki:1.0.0

ARG BASE_IMAGE=ghcr.io/worotyns/mobiki:1.0.0
ARG RESTIC_VERSION=0.20.0
FROM ${BASE_IMAGE}

# The entrypoint starts as root only to chown the Fly volume (/data) and to
# prepare secret files in /run/mobiki, then execs supervisord via su-exec as
# mobiki (10001:10001). Neither Mobiki, the scheduler, nor supervisord runs as
# root after startup.
USER root

# Alpine 3.22 repositories (main + community) ship supercronic and supervisor.
# bash is required by scripts/git-backup.sh and scripts/backup-restic.sh.
# restic is installed below from the pinned release instead of Alpine's 0.18
# package: scripts/backup-restic.sh runs `restic check --host ... --tag ...`,
# and the project standard is restic 0.20.0 (same as Docker Compose examples).
RUN apk add --no-cache \
        bash \
        git \
        jq \
        openssh-client \
        su-exec \
        supercronic \
        supervisor \
    && mkdir -p /app /data /opt/mobiki/scripts /etc/mobiki /home/mobiki /run/mobiki \
    && chown 10001:10001 /home/mobiki /run/mobiki

# Pin restic to the release used by docs/en/BACKUP.md, verify SHA256SUMS, and
# install the static binary (multi-arch: amd64/arm64).
ARG RESTIC_VERSION
ARG TARGETARCH
RUN set -eu; \
    restic_arch="${TARGETARCH:-}"; \
    if [ -z "$restic_arch" ]; then \
        case "$(uname -m)" in \
            x86_64 | amd64) restic_arch=amd64 ;; \
            aarch64 | arm64) restic_arch=arm64 ;; \
            *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;; \
        esac; \
    fi; \
    case "$restic_arch" in \
        amd64 | arm64) ;; \
        *) echo "unsupported TARGETARCH: $restic_arch" >&2; exit 1 ;; \
    esac; \
    asset="restic_${RESTIC_VERSION}_linux_${restic_arch}.bz2"; \
    base_url="https://github.com/restic/restic/releases/download/v${RESTIC_VERSION}"; \
    tmpdir="$(mktemp -d)"; \
    wget -q -O "$tmpdir/$asset" "$base_url/$asset"; \
    wget -q -O "$tmpdir/SHA256SUMS" "$base_url/SHA256SUMS"; \
    grep "  ${asset}\$" "$tmpdir/SHA256SUMS" >"$tmpdir/check.sha"; \
    (cd "$tmpdir" && sha256sum -c check.sha); \
    bunzip2 -c "$tmpdir/$asset" >/usr/local/bin/restic; \
    chmod 0755 /usr/local/bin/restic; \
    rm -rf "$tmpdir"; \
    /usr/local/bin/restic version

# Start configuration; the entrypoint validates base_url and can override
# site_name/base_url from MOBIKI_SITE_NAME / MOBIKI_BASE_URL into
# /run/mobiki/config.json without rebuilding the image.
COPY --chown=10001:10001 examples/fly.io/config.fly.example.json /app/config.json

# Backup scripts from the repository (#28, #29).
COPY scripts/git-backup.sh scripts/backup-restic.sh /opt/mobiki/scripts/

# Wrapper scripts and process manager / scheduler configuration.
COPY examples/fly.io/entrypoint.sh /usr/local/bin/mobiki-fly-entrypoint
COPY examples/fly.io/run-scheduler.sh /usr/local/bin/run-scheduler.sh
COPY examples/fly.io/backup-cron.sh /usr/local/bin/backup-cron.sh
COPY examples/fly.io/restic-ctl.sh /usr/local/bin/restic-ctl.sh
COPY examples/fly.io/restic-raw.sh /usr/local/bin/restic-raw.sh
COPY examples/fly.io/git-ctl.sh /usr/local/bin/git-ctl.sh
COPY examples/fly.io/supervisord.conf /etc/mobiki/supervisord.conf
COPY examples/fly.io/crontab /etc/mobiki/crontab

RUN chmod 0755 \
        /usr/local/bin/mobiki-fly-entrypoint \
        /usr/local/bin/run-scheduler.sh \
        /usr/local/bin/backup-cron.sh \
        /usr/local/bin/restic-ctl.sh \
        /usr/local/bin/restic-raw.sh \
        /usr/local/bin/git-ctl.sh \
        /opt/mobiki/scripts/git-backup.sh \
        /opt/mobiki/scripts/backup-restic.sh \
    && chmod 0644 /etc/mobiki/supervisord.conf /etc/mobiki/crontab

WORKDIR /app

# Override the base image's ENTRYPOINT/CMD (they would run Mobiki directly).
# The entrypoint drops privileges before exec'ing supervisord.
ENTRYPOINT ["/usr/local/bin/mobiki-fly-entrypoint"]
CMD []

# Keep the base image's internal port/healthcheck metadata; Fly uses the
# [[http_service.checks]] entry from fly.toml for /healthz.
EXPOSE 8080
