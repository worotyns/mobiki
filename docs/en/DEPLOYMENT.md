# Deployment guide

English | [Polski](../pl/DEPLOYMENT.md) | [Español](../es/DEPLOYMENT.md)

This guide covers a single Mobiki instance using Docker Compose or the prebuilt
GitHub Container Registry (GHCR) image. For Fly.io, use the complete
[Fly.io example](../../examples/fly.io/README.md). Mobiki is a single-process
application: run one server process against one data directory.

## Requirements and configuration

Choose the final public HTTPS origin before creating the first author. Set
`base_url` to that exact origin, such as `https://wiki.example.com`. WebAuthn
passkeys are bound to the RP ID and origin derived from `base_url`; changing
the hostname later means users must register passkeys again.

Start from `config.docker.example.json` for containers. The config file must
exist and is mounted read-only at `/app/config.json`; the data directory is
mounted separately at `/data`. Configure `site_name`, `base_url`, `data_dir`
(`/data` in the container), and any optional `lang`, `favicon`, `seo`,
`og_image`, `sections`, `asset_storage`, and upload-size settings. Keep all
credentials out of JSON configuration. S3 credentials are supplied through
`MOBIKI_S3_*` or the AWS credential chain.

## Build and run with Docker Compose

```sh
cp config.docker.example.json config.json
# Edit site_name and base_url before creating the first author.
docker compose up -d --build
curl -fsS http://localhost:8080/healthz
```

The expected health response is `ok`. The root [Dockerfile](../../Dockerfile)
builds a static Go binary in `golang:1.27.5-alpine` and runs it in `alpine:3.22`
as UID/GID `10001`. It exposes port `8080`, declares `/data` as a volume, and
has a Docker health check against `/healthz`. Compose uses a named volume,
which inherits the image's data ownership. For a host bind mount instead:

```sh
mkdir -p data
sudo chown -R 10001:10001 data
```

The process needs write access to `/data`. Do not run multiple instances
against the same data directory. Compose allows a 15-second graceful shutdown.

## GHCR prebuilt image

The multi-architecture image is `ghcr.io/worotyns/mobiki:<tag>` (`linux/amd64`
and `linux/arm64`). Use the provided [compose file](../../docker-compose.ghcr.yml):

```sh
cp config.docker.example.json config.json
# Set site_name and base_url in config.json.
docker compose -f docker-compose.ghcr.yml pull
docker compose -f docker-compose.ghcr.yml up -d
```

Pin a release tag such as `1.0.0` for production. Moving tags include `1.0`,
`1`, and `latest` for stable releases. If the first published GHCR package is
private, an owner must set **GitHub → Packages → worotyns/mobiki → Package
settings → Change visibility → Public**. Confirm anonymous access with
`docker pull ghcr.io/worotyns/mobiki:1.0.0`.

To upgrade, change the image tag, then run `docker compose -f
docker-compose.ghcr.yml pull` and `docker compose -f
docker-compose.ghcr.yml up -d`. Keep a verified backup before upgrades.

## HTTPS and reverse proxies

Terminate TLS at a trusted reverse proxy such as Caddy, nginx, Traefik, or
Fly.io, and set `base_url` to the public `https://` origin. Do not expose an
unencrypted production instance to the internet. Configure the proxy to pass
requests to Mobiki on port 8080 and preserve the external host and HTTPS
scheme as needed by your proxy topology. Mobiki does not use forwarded headers
to determine WebAuthn origin: `base_url` is authoritative.

`cookie_secure` defaults to true when `base_url` is HTTPS. Override it only
for a deliberate proxy arrangement. `/healthz` is suitable for container or
platform health checks; it returns `ok` when the process is healthy.

## Backups, updates, and troubleshooting

- Follow [Backup and restore](BACKUP.md) for restic, retention, validation,
  restore drills, and data consistency.
- [Git backup](GIT_BACKUP.md) is optional and does not encrypt data or replace
  restic, particularly for large assets.
- With S3 asset storage, protect the bucket separately; see
  [Object storage](OBJECT_STORAGE.md).
- For errors, inspect `docker compose logs mobiki`, check that `/data` is
  writable by UID 10001, verify the mounted `config.json`, and confirm that
  `base_url` uses the real HTTPS origin. A passkey failure after a domain
  change generally requires registering a new passkey.
- If an asset upload remains pending, check available disk space under
  `data_dir` and server logs. The server resumes pending upload jobs on
  startup; the worker can also be run with
  `mobiki worker assets --once -config config.json -data /data`.

## Deployment security

Keep the data volume private and restrict access to configuration and secret
environment variables. Use a private S3 bucket and least-privilege credentials.
Back up both `data_dir` and the config, but never include `.env`, passkey
secrets, restic passwords, or cloud credentials in source control. Mobiki has
no private pages or role-based access: every published page is public and any
signed-in author can edit pages. See the [security audit](SECURITY_AUDIT.md)
and [MVP limitations](../../README.md#non-goals-and-limitations).
