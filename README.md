# Mobiki

English | [Polski](README.pl.md) | [Español](README.es.md)

Mobiki is a lightweight, mobile-first, self-hosted wiki engine written in Go. It is designed to run as a **single process with a single data directory**: no SQLite, no SPA, no microservices, and no external services required. Pages are plain Markdown files with JSON metadata that you can read, copy, back up, and version with Git.

- **Filesystem-first** — the source of truth is ordinary files: clean Markdown (`page.md`) and JSON (`page.json`). No database is required.
- **Single process, one data directory** — one Mobiki instance owns one `data_dir`.
- **In-memory, rebuildable indexes** — search, backlinks, page lists, and author statistics are rebuilt from files at startup; the on-disk `indexes/` cache can be deleted at any time.
- **Server-rendered HTML** — pages are readable without JavaScript. Alpine.js handles small interactions, and Tiptap/ProseMirror is loaded only on the editor screen.
- **Passkeys** — passwordless author accounts and sign-in via WebAuthn.
- **Atomic, immutable revisions** — every publish creates an immutable snapshot, and restoring an older revision creates a new revision instead of deleting history.
- **Mobile-first PWA** — responsive UI and an installable app whose service worker caches only static assets.
- **Open source** — released under the [MIT License](LICENSE).

**Status:** 1.0.0 (MVP). The feature set is stable for 1.0.0; see [Non-goals and limitations](#non-goals-and-limitations) for the deliberate scope boundaries.

## Contents

- [Features](#features)
- [Quick start](#quick-start)
- [Docker, GHCR, and Fly.io](#docker-ghcr-and-flyio)
- [Configuration](#configuration)
- [Data and backup](#data-and-backup)
- [Markdown, storage, and revisions](#markdown-storage-and-revisions)
- [Security](#security)
- [MCP (Model Context Protocol)](#mcp-model-context-protocol)
- [Seed pages](#seed-pages)
- [Contributions](#contributions)
- [Development](#development)
- [License](#license)
- [Non-goals and limitations](#non-goals-and-limitations)

## Features

### Pages, sections, and navigation

- Create, read, edit, and publish wiki pages at human-readable paths such as `/getting-started` or `/docs/install`.
- `/create` opens the new-page form; the old `/new` path redirects to `/create`. Visiting a non-existent path shows a clear create prompt. `GET` requests never create pages or directories.
- Section indexes are derived from the path hierarchy of published pages — there are no separate section files. If `/section` has no page of its own but has descendant pages, `/section` renders an index of its children, subsections, counts, and a create action.
- The home page `/` is a system index with section cards (configured order first, then alphabetical) and a **Recently changed** list. A page at `home` remains an ordinary page at `/home`.
- `/index` is a public, JavaScript-free list of all published pages grouped by top-level sections.
- `/on-this-day` lists published revisions edited on the same month and day in previous years, grouped by year. It reads revision metadata without parsing page content; drafts and autosaves are ignored.
- Breadcrumbs (`Home / Section / Subsection / …`) use page titles, configured section titles, or human-readable path segments.
- `/recent`, `/random`, and `/search` provide discovery; every page shows its **Linked from** backlinks.
- Optional `sections` configuration adds titles, descriptions, and ordering for top-level sections (see [Configuration](#configuration)).

### Editor, drafts, and publishing

- Tiptap/ProseMirror editor loaded only on `/{path}/edit`, with an icon toolbar and keyboard shortcuts: undo/redo, H1–H3 headings, bold, italic, bulleted and ordered lists, blockquote, code block with language selector, Mermaid diagram, horizontal divider, link, wiki link, image upload, video (embed URL or upload), attachment upload, and a GFM pipe table (insert, add/delete rows and columns, column alignment).
- Supported content elements: headings H1–H3, paragraphs, bold, italic, links (`http`, `https`, `mailto`, or local paths), wiki links (`[[page-path]]`), bulleted and ordered lists (single-paragraph items), blockquotes (single paragraph), code blocks (including `mermaid`), horizontal rules, images from the asset store, video blocks, links to uploaded attachments, and GFM pipe tables (header row, alignment, inline formatting per cell). Raw HTML and scripts are not supported.
- Videos can be an uploaded MP4/WebM/Ogg asset or an embed from YouTube (`youtube-nocookie.com`) or Vimeo; other video links are inserted as plain links.
- Mermaid diagrams are stored as fenced ```` ```mermaid ```` code blocks. The server renders a safe source fallback; the browser lazy-loads the bundled Mermaid library only on pages that contain a diagram, then renders and sanitizes the SVG.
- Autosave writes only a draft (debounced ~1.5 s) and requires the edit-lock token and draft version. It never publishes.
- Editing uses an in-memory page lock bound to the author and a random lock token (only its hash is stored server-side). The lock TTL (`page_lock_ttl`, default 15 minutes) counts from the last real draft change; the 60-second heartbeat keeps the session alive but does not extend the TTL. Locks are cleared on restart.
- Publishing is explicit: it verifies the author, lock, lock token, draft version, expected page revision, and document validity; creates a new immutable revision; updates indexes; removes the draft; and releases the lock.
- Page history (`/{path}/history`) shows every revision with author and date. You can view a revision, compare two revisions (`/{path}/diff/{from}/{to}`), and restore an older revision. Restore creates a new revision based on the selected state and is rejected while the page is locked or has changed since the history view was loaded.

### Authors, passkeys, and display names

- Passwordless authors: registration, discoverable sign-in, and adding additional passkeys on your profile, all via WebAuthn/passkeys. No passwords and no account recovery by nickname — losing all passkeys means losing the account.
- New authors register with a full name (at least two words, no digits or `#`) and a passkey. If the name is already taken, `#2`, `#3`, … is appended automatically.
- Signed-in authors can change their display name in **Account** on their profile. The previous name remains visible in parentheses for 30 days (`New Name (Old Name)`), then stops being rendered publicly. Author IDs, passkeys, contributions, and profile links stay the same. The change is a full-name validation and handles collisions with a `#N` suffix.
- Author profiles (`/author/{id}`) show published contribution statistics: created blocks, unique edited blocks, published changes, and currently present blocks. Only published revisions count.

### Search, backlinks, and statistics

- In-memory indexes are built from page and revision files at startup and updated after publish/restore.
- Full-text search tokenizes Unicode text, matches all query tokens (AND), and ranks title matches above tags above content, with term frequency capped to limit keyword stuffing.
- Backlinks track wiki links and internal links and remove stale links when pages change.
- Recently changed and random page lists, plus per-author contribution statistics computed only from published revisions.

### Assets

- Uploads are accepted for images (PNG, JPEG, GIF, WebP), audio (MP3, Ogg, WAV, M4A), video (MP4, WebM, Ogg), and attachments (PDF, plain text, Markdown, CSV, log, JSON, ZIP). The server enforces a strict content-type allowlist with content sniffing and extension checks; HTML, SVG, JavaScript, XML, and executable files are rejected.
- Size limits: `max_asset_bytes` (default 10 MiB) for images, audio, and attachments; `max_video_bytes` (default 250 MiB) for video uploads. Exceeding a limit returns `413`.
- Uploads stream to private staging files (`0700`/`0600`) instead of being buffered entirely in memory. The default filesystem backend stores assets atomically under `data/assets/<kind>/<asset-id>/` with random IDs and metadata in `asset.json`.
- Optional S3-compatible object storage (`asset_storage.backend: "s3"`) for asset content and metadata — AWS S3, Cloudflare R2, Backblaze B2, Garage, and others. Credentials come only from the environment (`MOBIKI_S3_*` or the standard AWS credential chain). See [docs/en/OBJECT_STORAGE.md](docs/en/OBJECT_STORAGE.md).
- Uploads larger than `upload_async_threshold_bytes` (filesystem backend) and **all** S3 uploads are processed asynchronously by a durable job queue and a detached worker subprocess (`mobiki worker assets`). The API returns `202`, the editor polls `GET /api/assets/uploads/{jobID}`, and pending jobs are resumed at startup.
- Assets are served through Mobiki with validated `Content-Type`, `X-Content-Type-Options: nosniff`, safe `Content-Disposition`, immutable cache headers, and no presigned URLs.

### MCP API, SEO, and PWA

- Remote MCP server at `POST {base_url}/mcp` (stateless Streamable HTTP, JSON-RPC 2.0, bearer tokens) with per-author tokens, scopes (`search`, `edit`), and tools for reading, searching, indexing, creating, and editing pages. See [MCP](#mcp-model-context-protocol).
- SEO metadata (`title`, description, keywords, canonical) in automatic or manual mode, Open Graph/Twitter card tags on content pages, a deterministic dynamic SVG card endpoint (`/og/{page-path}.svg`, `/og/home.svg`), an optional fixed `og_image` override, and a configurable self-hosted `favicon`.
- PWA manifest and service worker. The service worker precaches/caches only static assets (`/static/...`, manifest, icons); it never caches HTML pages, API responses, assets, drafts, or session-dependent content. Full offline editing is not part of the MVP.
- The English-only contribution guide [CONTRIBUTIONS.md](CONTRIBUTIONS.md) and the issue templates explain how to request tasks and why external pull requests are not accepted; the footer links to the guide.

## Quick start

### Requirements

- **Go 1.26+** to run and test the backend (the module declares `go 1.26.0` and pins `toolchain go1.27.5`; release images build with Go 1.27.5, which includes standard-library security fixes).
- **Node.js 20+** (optional) only to rebuild the editor/Mermaid bundles or run JavaScript tests. The built bundles `web/static/js/editor.bundle.js` and `web/static/js/mermaid.bundle.js` are committed, so running Mobiki does not require Node.js.
- **Docker or Podman** (optional) if you prefer containers.

### Run locally

```sh
cp config.example.json config.json
go run ./cmd/mobiki -config config.json
```

Or build a binary:

```sh
go build -o bin/mobiki ./cmd/mobiki
./bin/mobiki -config config.json
```

Open `http://localhost:8080`. On first use, open **Login / Register** (or `/register`) and create an author with a passkey. Browsers allow WebAuthn on `localhost` over HTTP; in production you must serve Mobiki over HTTPS and set `base_url` to the matching `https://` origin.

Create a page via `/create` (the old `/new` URL redirects there) or by visiting a non-existent path such as `/getting-started`.

### Command-line flags

```text
mobiki [flags]                                  run the server
mobiki seed [flags]                             publish starter pages
mobiki worker assets [--once] [flags]           process async upload jobs
```

| Flag | Command | Description |
|---|---|---|
| `-config` | `mobiki`, `seed`, `worker` | Path to the JSON configuration file (default `config.json`; if missing, defaults are used). |
| `-addr` | `mobiki` | Override `listen_addr` from the config. |
| `-data` | `mobiki`, `seed`, `worker` | Override `data_dir` from the config. |
| `-version` | `mobiki` | Print the version (release builds inject the git tag; local builds print `dev`). |
| `-lang` | `seed` | Starter-page language: `en`, `pl`, `es`, or `all` (default: `en`). |
| `-dry-run` | `seed` | Report what would be created without writing anything. |

## Docker, GHCR, and Fly.io

### Build and run with Docker Compose

```sh
cp config.docker.example.json config.json
# Edit config.json: set site_name and base_url (e.g. https://wiki.example.com)
docker compose up -d --build
```

Check the health endpoint:

```sh
curl -fsS http://localhost:8080/healthz   # -> ok
```

The [Dockerfile](Dockerfile) builds a static Go binary in `golang:1.27.5-alpine` (without Node.js, because the bundles are committed) and runs it in `alpine:3.22` as non-root **UID/GID 10001**:

- binary at `/app/mobiki`, working directory `/app`
- config mounted read-only at `/app/config.json` (`-config /app/config.json -data /data`)
- data volume `/data` declared as `VOLUME`, exposed port `8080`
- healthcheck runs `wget -q -O /dev/null http://127.0.0.1:8080/healthz` every 30 s
- graceful shutdown (`stop_grace_period: 15s` in [docker-compose.yml](docker-compose.yml))

[docker-compose.yml](docker-compose.yml) uses a named volume `mobiki-data:/data`, which inherits ownership (10001:10001) from the image. If you prefer a host bind mount (`./data:/data`), fix ownership first:

```sh
mkdir -p data
chown -R 10001:10001 ./data
```

`config.json` must exist because it is bind-mounted read-only at `/app/config.json`; use [config.docker.example.json](config.docker.example.json) as the starting point (`data_dir: "/data"`). The compose file also passes optional S3 credentials from your environment (`MOBIKI_S3_ACCESS_KEY_ID`, `MOBIKI_S3_SECRET_ACCESS_KEY`, `MOBIKI_S3_SESSION_TOKEN`).

### HTTPS, reverse proxy, and passkeys

Run Mobiki behind a TLS-terminating reverse proxy (for example Caddy, nginx, Traefik, or Fly.io TLS) and set `base_url` to the public `https://` URL. `base_url` determines the WebAuthn RP ID and origin, the default `Secure` cookie flag, and canonical/Open Graph URLs. Changing `base_url` (or the host/domain) after authors are registered invalidates existing passkeys — choose the final origin before registering the first author. `cookie_secure` can override the cookie default only for deliberate proxy setups.

### Prebuilt image from GHCR

A public multi-architecture image (`linux/amd64`, `linux/arm64`) is published to GitHub Container Registry:

```text
ghcr.io/worotyns/mobiki:<tag>
```

Use [docker-compose.ghcr.yml](docker-compose.ghcr.yml) (no local Go/Node toolchain or build needed):

```sh
cp config.docker.example.json config.json
# Edit config.json and, if needed, pin the image tag in docker-compose.ghcr.yml
docker compose -f docker-compose.ghcr.yml pull
docker compose -f docker-compose.ghcr.yml up -d
```

Available tags (semver tags pushed to the repository, e.g. `v1.0.0`):

- pinned release such as `1.0.0` (recommended),
- moving tracks `1.0`, `1`, and `latest` for stable releases only,
- exact prerelease tags such as `1.2.3-beta.1` (never `latest` or moving tracks),
- `sha-<short>` for the exact commit.

The release workflow builds and pushes the image with provenance and SBOM attestations and creates a GitHub Release for each `v*` tag. A manual `workflow_dispatch` run is a build/test dry run without login, push, or release.

**One-time package visibility:** new GitHub Container Registry packages can default to private, and the workflow's built-in token cannot reliably change that. After the first publish, an owner must open **GitHub → Packages → `ghcr.io/worotyns/mobiki` → Package settings → Change visibility → Public**. Verify anonymous access by pulling without logging in:

```sh
docker pull ghcr.io/worotyns/mobiki:1.0.0
```

### Fly.io example

[examples/fly.io/README.md](examples/fly.io/README.md) contains a complete Fly.io deployment example: one Machine, one persistent volume mounted at `/data`, forced HTTPS, configuration through the image plus environment variables, and an in-container backup scheduler (supervisord + supercronic running restic and optionally Git backups). The wrapper image defaults to `ghcr.io/worotyns/mobiki:1.0.0` (configurable via the `BASE_IMAGE` build argument).

From the repository root:

```sh
fly deploy -c examples/fly.io/fly.toml
```

Keep it at **one Machine, one volume, one Mobiki process**: do not enable horizontal scaling or scale-to-zero, because sessions and edit locks live in memory and the volume is attached to a single Machine. See the example README for volume creation, secrets, first author, backup initialization, restore, and upgrades.

### Backup and object storage

- [docs/en/BACKUP.md](docs/en/BACKUP.md) — restic standard, retention, verification, full and single-page restore, and [docker-compose.backup.yml](docker-compose.backup.yml) / [`scripts/backup-restic.sh`](scripts/backup-restic.sh).
- [docs/en/GIT_BACKUP.md](docs/en/GIT_BACKUP.md) — optional Git auto-commit/push backup, security notes, and [docker-compose.git-backup.yml](docker-compose.git-backup.yml) / [`scripts/git-backup.sh`](scripts/git-backup.sh).
- [docs/en/OBJECT_STORAGE.md](docs/en/OBJECT_STORAGE.md) — optional S3-compatible asset storage and asynchronous upload worker.

[docs/en/DEPLOYMENT.md](docs/en/DEPLOYMENT.md) covers Docker, GHCR, HTTPS/reverse proxies, upgrades, health checks, troubleshooting and Fly.io. Translated guides are available in [Polish](docs/pl/BACKUP.md) and [Spanish](docs/es/BACKUP.md); see the [documentation index](docs/README.md).

## Configuration

Start from [config.example.json](config.example.json) (local) or [config.docker.example.json](config.docker.example.json) (container). A missing config file is allowed and uses all defaults. All fields are validated at startup; invalid values stop the process with a clear error.

| Field | Default | Description |
|---|---|---|
| `site_name` | `"Mobiki"` | Wiki name shown in the UI and used as the WebAuthn RP display name. |
| `lang` | `"en"` | Default interface language: `en`, `pl`, or `es`. Seed content is selected separately with `mobiki seed -lang`; changing this field does not translate page content. |
| `base_url` | `"http://localhost:8080"` | Public base URL (`http(s)://host`, no userinfo/query/fragment). Determines WebAuthn RP ID/origin, default `Secure` cookie behavior, canonical URLs, and absolute `og:image` URLs. |
| `data_dir` | `"./data"` | Directory holding pages, revisions, drafts, authors, assets, upload jobs, and index cache. |
| `listen_addr` | `":8080"` | HTTP listen address. |
| `session_ttl` | `"168h"` | Session lifetime as a positive Go duration. Sessions are stored in process memory. |
| `page_lock_ttl` | `"15m"` | Edit-lock TTL as a positive Go duration, measured from the last real draft change (heartbeats do not extend it). |
| `max_asset_bytes` | `10485760` (10 MiB) | Maximum upload size for images, audio, and attachments. Must be positive and at most 1 GiB. |
| `max_video_bytes` | `262144000` (250 MiB) | Maximum upload size for videos. Must be positive and at most 4 GiB. Uploads stream to disk; exceeding the limit returns `413`. |
| `upload_async_threshold_bytes` | `8388608` (8 MiB) | Filesystem-backend uploads up to this size are saved synchronously; larger filesystem uploads and all S3 uploads go through an async job + worker. Must be positive. |
| `cookie_secure` | auto (`true` when `base_url` is `https`) | Optional boolean override for the `Secure` cookie attribute. |
| `favicon` | `""` (default icon `/static/icons/icon-192.png`) | Optional self-hosted favicon: `/assets/asset-<id>` (image asset) or `/static/<image>` (embedded PNG/JPEG/GIF/WebP/ICO/SVG). External URLs, `data:`, protocol-relative URLs, traversal, queries/fragments are rejected; a missing or non-image target safely falls back to the default icon. |
| `seo.mode` | `"auto"` | `"auto"` derives metadata from each page; `"manual"` uses non-empty configured `seo.*` values globally, falling back to auto per field. Any other value is rejected. |
| `seo.title` | `""` | Manual global title (max 120 characters); empty keeps automatic titles. |
| `seo.description` | `""` | Manual global description (max 160 characters); empty keeps automatic descriptions. |
| `seo.keywords` | `[]` | Manual keyword list (at most 15 entries, each max 60 characters; lowercased and deduplicated). |
| `og_image` | `""` (same as `"auto"`) | `""`/`"auto"` uses the dynamic per-page SVG card; a local `/assets/asset-<id>` or `/static/<image>` path is made absolute with `base_url`; an absolute `http(s)` URL is used verbatim for metadata and never fetched by the server. `javascript:`, `data:`, `//`, traversal, control characters, and queries/fragments on local paths are rejected. |
| `sections` | `[]` | Optional ordered list of top-level sections: `{"path": "...", "title": "...", "description": "..."}`. `path` must be a unique single path segment other than `home` and not reserved; `title` (max 120 characters) and `description` (max 200 characters) are optional. Order controls section order on `/` and `/index`. |
| `asset_storage.backend` | `"filesystem"` | Asset storage backend: `filesystem` or `s3`. |
| `asset_storage.s3.endpoint` | `""` (AWS S3) | Base URL for an S3-compatible provider (`http(s)://host[:port]`, no userinfo/path/query/fragment). Empty selects AWS S3. |
| `asset_storage.s3.bucket` | `""` | Bucket name; required for the `s3` backend. |
| `asset_storage.s3.region` | `""` | Signing region (for example `eu-central-1`, `auto` for R2, or the provider region); required for the `s3` backend. |
| `asset_storage.s3.prefix` | `""` (bucket root) | Optional slash-separated key prefix; normalized with a trailing slash (examples use `"assets/"`). Absolute paths, `..`, whitespace, and control characters are rejected. |
| `asset_storage.s3.path_style` | `true` | Use path-style addressing (`endpoint/bucket/key`) for S3-compatible services. Set `false` for AWS virtual-hosted-style. |

Minimal example:

```json
{
  "site_name": "My Wiki",
  "base_url": "https://wiki.example.com",
  "data_dir": "./data",
  "listen_addr": ":8080"
}
```

### Setting a custom favicon

The `favicon` field accepts only self-hosted local image paths; external URLs and `data:` URLs are rejected. To use a custom icon without rebuilding the binary:

1. Upload a square PNG, SVG, ICO, or other image in the editor or through `POST /api/assets`.
2. Copy the returned `/assets/asset-<id>` path.
3. Set it in `config.json` and restart Mobiki:

```json
{
  "site_name": "My wiki",
  "favicon": "/assets/asset-0123456789abcdef"
}
```

The asset must be an image (`image/*`) and is stored in `data_dir/assets/images`, so it persists across restarts. If the asset is missing or is not an image, Mobiki falls back to the default `/static/icons/icon-192.png`. Alternatively, `/static/<image>` references a file embedded in the binary from `web/static/`, which requires adding the file to the source tree and rebuilding. `/favicon.ico` follows the resolved icon.

### SEO, Open Graph, and favicon behavior

- **Titles and meta tags:** content pages get `<title>Page title · site_name</title>` (or `site_name` when untitled) and a canonical URL; the home page uses `site_name`. System screens (login, editor, history, search, errors) render `noindex`. All values are escaped by `html/template`, and Markdown is reduced to plain text (no HTML/JS; Unicode preserved) before generating descriptions/keywords.
- **`seo.mode: "auto"`:** description comes from the first ~155 characters of plain content text (word-boundary truncation with an ellipsis; fallback: `seo.description`, then tagline/site name). Keywords come from page tags plus title/early content words (lowercase, deduplicated, simple Polish/English stopwords filtered, max 15; fallback: `seo.keywords`).
- **`seo.mode: "manual"`:** non-empty `seo.title`, `seo.description`, and `seo.keywords` override the automatic values globally; any empty field falls back to automatic behavior.
- **Open Graph / Twitter:** content and home/landing pages emit `og:title`, `og:description`, `og:type` (`article`/`website`), `og:url`, `og:image`, `og:site_name`, and `twitter:card=summary_large_image`, `twitter:title`, `twitter:description`, `twitter:image`. System screens omit them.
- **Dynamic SVG:** `GET`/`HEAD /og/{page-path}.svg` (and `/og/home.svg` for the home/landing page) returns a deterministic 1200×630 SVG built from the wiki name, title, path, and tags, with no external fonts, images, or scripts. It is served as `image/svg+xml; charset=utf-8` with `Cache-Control: public, max-age=300` and `nosniff`; missing pages return `404`, corrupt pages `500`, other methods `405`. The top-level `og` path segment is reserved.
- **Override:** `og_image` sets a single fixed image for all pages. A configured external URL is only rendered into metadata (escaped) and never fetched. Local paths are made absolute with `base_url`.
- **MVP limitation:** some services (for example Facebook or X/Twitter) do not render SVG as `og:image`. Set `og_image` to your own PNG/JPEG if you need a raster card.

### Validation and secrets

Configuration is validated on load:

- `base_url` must be `http(s)://host` without userinfo, query, or fragment;
- durations must be positive Go durations; size limits must be positive and within the 1 GiB (asset) / 4 GiB (video) sanity caps;
- `seo` and `sections` enforce the length/count limits above;
- `favicon` and `og_image` reject external `favicon` URLs, dangerous schemes, traversal, and unsupported local file types;
- `asset_storage` and `asset_storage.s3` reject unknown fields and any credential-like field names (`access_key`, `secret`, `session_token`, `password`, …).

**Never put secrets in `config.json`.** S3 credentials come only from the environment:

```dotenv
MOBIKI_S3_ACCESS_KEY_ID=
MOBIKI_S3_SECRET_ACCESS_KEY=
# Optional for temporary credentials:
MOBIKI_S3_SESSION_TOKEN=
```

If those variables are unset, the standard AWS credential chain is used (`AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY`/`AWS_SESSION_TOKEN`, shared config, IAM roles/workload identity). Secrets are not written to job files, logs, or API responses.

## Data and backup

### Data directory layout

```text
data/
├── .gitignore                       # generated on first start if missing (never overwrites user file)
├── authors/<author_id>.json         # public WebAuthn credentials, display-name history, MCP token hashes
├── pages/<page-path>/
│   ├── current.json                 # manifest pointing at the active revision
│   └── revisions/NNNNNN/
│       ├── page.md                  # clean canonical Markdown content
│       └── page.json                # page metadata + block IDs/authorship
├── drafts/<page_id>.json            # unpublished drafts and autosave sidecar (block_ids)
├── assets/<kind>/<asset-id>/
│   ├── content                      # raw bytes (images/audio/video/attachments)
│   └── asset.json                   # validated metadata
├── upload-jobs/                     # async upload staging/jobs (runtime only, excluded from backups)
└── indexes/                         # rebuildable cache: pages.json, search.json, backlinks.json, authors.json
```

With `asset_storage.backend: "s3"`, asset content and metadata live in the bucket under `<prefix><kind>/<asset-id>/{content,asset.json}` and `data/assets/` is not used (or holds only historical local files from before a manual migration). The configuration file (`config.json` or the `-config` path) normally lives outside `data_dir`; back it up alongside the data.

**Source of truth:**

- `pages/` (immutable revisions plus `current.json`) is the authoritative published content.
- `authors/` holds public passkey credentials and MCP token hashes; private passkeys never leave users' devices.
- The configured asset backend (local `assets/` or S3 bucket) is authoritative for assets.
- `drafts/` holds unpublished work; it is not indexed and not publicly visible. Decide consciously whether to back it up.
- `indexes/` is a disposable cache rebuilt from pages/revisions at startup and via reindexing.
- `upload-jobs/` is short-lived runtime state (staging and job status), excluded from restic and Git backups.
- Sessions, edit locks, auth ceremonies, and rate-limit state live only in process memory.

### Backup and restore

- **Standard:** [docs/en/BACKUP.md](docs/en/BACKUP.md) uses [restic](https://restic.net/) for encrypted, deduplicated backups of `data_dir` and `config.json`, with retention, verification, full restore, single-page/revision restore, and a test-restore procedure. It includes [docker-compose.backup.yml](docker-compose.backup.yml) and [`scripts/backup-restic.sh`](scripts/backup-restic.sh).
- **Optional Git backup:** [docs/en/GIT_BACKUP.md](docs/en/GIT_BACKUP.md) describes auto-commit/push of text data with [`scripts/git-backup.sh`](scripts/git-backup.sh) and [docker-compose.git-backup.yml](docker-compose.git-backup.yml). Git is optional, does not replace restic (large assets and encryption), and is never required at runtime.
- **Object storage:** with S3 assets, protect the bucket with versioning/replication/lifecycle or provider tools; restic still backs up pages, revisions, authors, drafts, and config. See [docs/en/OBJECT_STORAGE.md](docs/en/OBJECT_STORAGE.md).
- Backups include `authors/` and `config.json`: without `authors/` users cannot sign in after restore, and changing `base_url` breaks existing passkeys. Restic does not need `indexes/`; delete it after restore to force a clean rebuild. Do not back up `.env`, `secrets/`, sessions, or credentials.
- Backup consistency: each page is crash-consistent because publishing is atomic, but a live backup is not a transactional snapshot of all pages. Stop the server (or run during a quiet window without publishing/editing) for a fully consistent backup. See [docs/en/BACKUP.md](docs/en/BACKUP.md).

### External edits and reindexing

Files are readable and editable outside Mobiki, but the server does not watch the filesystem. After external changes, either restart the process or call the authenticated `POST /api/reindex` (session + CSRF; the **Rebuild indexes** button on your profile does the same). Corrupt pages are logged and reported as data errors instead of being silently overwritten or treated as missing. `GET` requests never create pages or directories.

**Single writer:** one Mobiki process must own one `data_dir`. Do not run multiple instances against the same directory.

## Markdown, storage, and revisions

- `page.md` is clean, standard Markdown with no block-ID comments. Headings H1–H3, paragraphs, bulleted/ordered lists, blockquotes, fenced code blocks, horizontal rules, images (`![alt](/assets/asset-<id>)`), attachments/links, GFM pipe tables (`| A | B |` with a `| --- | :---: |` delimiter row), and videos via an explicit directive are supported:

  ```markdown
  :::video
  /assets/asset-<id>
  :::
  ```

  Tables render as responsive wrappers (`.table-wrap` with horizontal scrolling on narrow screens, safe header/body alignment classes) and serialize back to canonical pipe Markdown; cells support inline formatting and escaped pipes (`\|`).

External video blocks accept only canonical YouTube (`https://www.youtube-nocookie.com/embed/<id>`) or Vimeo (`https://player.vimeo.com/video/<id>`) embed URLs. Inline syntax supports `**bold**`, `*italic*`, `[text](url)`, and wiki links `[[page-path]]`. Links are limited to `http`, `https`, `mailto`, or local paths; assets must come from the local asset store.
- `page.json` stores page metadata (`schema_version`, stable `page_id`, path, title, timestamps, `created_by`/`updated_by`, `published_revision`, tags, asset list) and block metadata: stable block ID, type, `created_by`/`created_at`, `updated_by`/`updated_at`. Block identity and authorship live in JSON rather than in the Markdown, keeping `page.md` readable and diff-friendly.
- **Round-trip fidelity:** the Tiptap/ProseMirror document model serializes deterministically to the Markdown subset and back without data loss; both Go and JavaScript tests use the shared fixture [`internal/markdown/testdata/roundtrip.json`](internal/markdown/testdata/roundtrip.json). Quote blocks and list items are intentionally limited to a single paragraph to guarantee lossless round-trip.
- **Legacy compatibility:** older files that contain `<!-- block:<id> -->` markers still parse; marker IDs are preserved for block identity, and new serialization writes clean Markdown. Legacy drafts without a `block_ids` sidecar are accepted and matched deterministically.
- **Safe rendering:** user content is never treated as trusted HTML. Raw HTML/JS is not interpreted, dangerous URLs are rejected, Markdown is rendered safely server-side, and all template output is escaped.
- **Immutable revisions and atomic publishing:** each revision directory is assembled in a temporary location, files are fsynced, the directory is renamed into `revisions/NNNNNN`, and the directory is fsynced. `current.json` is then replaced atomically (temp file + fsync + rename + directory fsync), so a page never mixes `page.md` from one revision with `page.json` from another. Writes are serialized per page, indexes are updated only after the commit, and crashes leave either the old or the new valid state.
- **Restore:** restoring revision `N` creates a new revision based on `N`; newer revisions are never deleted.

## Security

The 1.0.0 OWASP Top 10 audit, threat-by-threat results, findings and remediation evidence are in [docs/en/SECURITY_AUDIT.md](docs/en/SECURITY_AUDIT.md); see also [Polish](docs/pl/SECURITY_AUDIT.md) and [Spanish](docs/es/SECURITY_AUDIT.md).

- **Authentication:** WebAuthn/passkeys only — no passwords. Registration requires a full name and a passkey; user verification (PIN, biometric or device unlock) is required for registration and sign-in; users can add multiple passkeys from their profile. Signature counters are updated and a clone warning is rejected. There is no account recovery by public nickname; losing all passkeys loses the account.
- **WebAuthn origin:** RP ID and origin are derived from `base_url`. `localhost` works over HTTP for local development, but production must use HTTPS and a matching `base_url`; changing `base_url` requires re-registering passkeys.
- **Sessions:** stored only in process memory; the cookie token is `HttpOnly`, `SameSite=Lax`, and `Secure` by default for `https` `base_url` (override with `cookie_secure`). Only a SHA-256 hash of the session token is kept in the server map. Logout invalidates the session, and restarting the process logs everyone out. Dynamic HTML and JSON API responses are sent with `Cache-Control: no-store` so edit-lock tokens, CSRF tokens and draft content are not cached.
- **CSRF:** every POST form or API request requires a CSRF token (session-bound for signed-in users, anonymous cookie otherwise), sent via the `X-CSRF-Token` header or `csrf_token` form field and compared in constant time. Multipart form-field verification is memory-bounded, and anonymous `/api/assets` requests without the header are rejected before any body parsing. `/mcp` uses bearer tokens without cookies/CSRF; `/healthz` is public. The `next` redirect target accepts only local paths (including percent-encoded traversal/backslash variants rejected).
- **Rate limiting:** `/api/auth/*` endpoints are rate-limited per client IP in memory (default 30 requests per 5-minute window, with `Retry-After`). The key comes from the TCP peer address; `X-Forwarded-For` is intentionally not trusted, so clients cannot bypass the limiter by spoofing headers.
- **Security headers:** CSP `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self'; media-src 'self'; frame-src https://www.youtube-nocookie.com https://player.vimeo.com; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'`, plus `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: strict-origin-when-cross-origin`, `Permissions-Policy` (camera, microphone, geolocation, payment, USB disabled), and HSTS when `base_url` is HTTPS. `style-src 'unsafe-inline'` is a deliberate exception required by Mermaid's inline SVG styles; `script-src` stays strictly `'self'` with no `unsafe-inline`/`unsafe-eval` (Alpine.js CSP build is used). Asset responses additionally use `Content-Security-Policy: default-src 'none'; sandbox`.
- **Filesystem safety:** page paths pass through one central normalization function: lowercase segments (`[a-z0-9]` with `-`/`_`), length limits, no `..`, backslashes, `%`, or reserved path segments (including action segments `edit`, `history`, `revisions`, `restore`, `create`; `diff` is reserved except as a final legacy page segment). The Go and editor JavaScript validators stay in sync. Page/author/asset IDs are generated by the server (`page-…`, `author-…`, `asset-…`); revision names are numeric. Filesystem joins reject escaping paths and symlink components under the data root; data subdirectories and `.gitignore` are checked for symlinks, drafts/authors/upload-job directories are `0700` and draft/author/job files are `0600`.
- **Content and upload safety:** Markdown validation rejects raw HTML/unsafe URLs and non-allowlisted video sources; templates escape all values; Mermaid source is escaped on the server, rendered with `securityLevel: 'strict'`/no HTML labels, and the client sanitizes rendered SVG (removing scripts, `foreignObject`, animation, event handlers, external hrefs and unsafe CSS). Uploads use a strict MIME allowlist, content sniffing, extension denylist, and size limits; HTML/SVG/JS/XML/executables are never accepted. Asset responses set validated `Content-Type`, `nosniff`, safe `Content-Disposition` (CRLF/quotes sanitized), sandbox CSP, and immutable caching.
- **MCP tokens:** format `mobiki_mcp_<id>_<secret>`; the plaintext is shown once, and only its SHA-256 hash and metadata are stored in `authors/<author_id>.json`. Tokens are scoped (`search`, `edit`), enforced server-side on `tools/list` and `tools/call`, survive restart, have no TTL, and are revoked manually with immediate effect. Token creation/revocation logs include only author/token IDs, never secrets. Treat tokens like passwords: never commit them, use HTTPS, and revoke any token you no longer use. Backups preserve hashes but cannot recover plaintext.
- **Display-name retention:** the previous display name is rendered publicly in parentheses for 30 days after a change, then hidden from all Mobiki views. Backups, logs, snapshots, and Git history may still contain the old name and must be purged or expired separately if required.
- **Secret hygiene:** never place credentials in `config.json`; use `MOBIKI_S3_*` or the AWS chain. Keep `.env`, `secrets/`, restic passwords, SSH keys, and tokens out of the repository, the data directory, and public backups. Data-dir `.gitignore` and backup examples exclude secrets, sessions, indexes, and temporary files. Backup scripts refuse group/world-readable restic password files, reject HTTP(S) remote URLs with embedded credentials, quote all environment values and pass absolute restic targets so option-like paths cannot be parsed as flags.
- **No private pages or roles:** every published page is public, and every signed-in author can create new pages and edit any existing page. Authorship identifies contributions, not access control.

## MCP (Model Context Protocol)

Mobiki exposes a remote MCP server for AI agents and clients at the same address as the wiki:

- **Endpoint:** `POST {base_url}/mcp` — stateless Streamable HTTP with JSON-RPC 2.0. Every request is authorized with `Authorization: Bearer <token>` (no cookies, no CSRF), responses use `Cache-Control: no-store`, and `GET`/`DELETE` return `405`.
- **Tokens:** a signed-in author generates separate tokens in the **MCP access** section of their profile (`/author/{id}`). Format: `mobiki_mcp_<id>_<secret>`. The plaintext and a ready client config snippet are shown only once; `authors/<author_id>.json` stores only the SHA-256 hash and metadata (`mcp_tokens`). Tokens survive restarts, have no TTL, and are revoked immediately with **Revoke** or the API.
- **Token API** (author session + CSRF for POST):
  - `GET /api/mcp/tokens` — list token metadata (`id`, `name`, `prefix`, `scopes`, `created_at`, `last_used_at`), never hashes or plaintext;
  - `POST /api/mcp/tokens` with JSON `{"name": "optional label", "scopes": ["search", "edit"]}` — returns `201` with the one-time `token`, metadata, and `config_snippet`;
  - `POST /api/mcp/tokens/{id}/revoke` — permanently revoke a token; foreign or unknown IDs return `404`.
- **Scopes:** `search` (read tools) and `edit` (write tools). `tools/list` returns only tools permitted by the token's scopes, and `tools/call` enforces the required scope server-side.

| Tool | Scope | Arguments | Action |
|---|---|---|---|
| `get_page` | `search` | `{path}` | Title, path, revision, timestamps, visible author name, tags, Markdown content, URL. |
| `search_page` | `search` | `{query, limit?}` | Wiki search results (path, title, excerpt, revision, score). |
| `index` | `search` | `{prefix?}` | Sections and published pages (path, title, revision, updated_at). |
| `create_page` | `edit` | `{path, title, content?, tags?}` | Creates and publishes a new page as the token's author; validates path/Markdown, assigns stable block IDs, respects locks, and cleans up drafts/locks on error. |
| `edit_page` | `edit` | `{path, content, title?, tags?, expected_revision?}` | Publishes a new full-content revision as the token's author; `expected_revision` prevents overwriting concurrent changes, and an active lock held by another author returns an error. |

Tools cannot modify authors, tokens, or configuration and never render content as HTML. Domain errors (revision conflict, lock held, missing scope, etc.) are returned as MCP results with `isError: true` and a readable message. The profile works without JavaScript via server-rendered token lists and POST forms with CSRF; `mcp.js` adds fetch calls, copy buttons, and revoke confirmation.

Example client configuration (also generated in the profile):

```json
{
  "mcpServers": {
    "mobiki": {
      "type": "http",
      "url": "https://wiki.example.com/mcp",
      "headers": {
        "Authorization": "Bearer mobiki_mcp_<id>_<secret>"
      }
    }
  }
}
```

Example JSON-RPC calls (`initialize`, `tools/list`, `tools/call`):

```sh
TOKEN='mobiki_mcp_<id>_<secret>'
curl -sS https://wiki.example.com/mcp \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}'
curl -sS https://wiki.example.com/mcp \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
curl -sS https://wiki.example.com/mcp \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_page","arguments":{"path":"getting-started"}}}'
```

**Writing guidance for agents:** `initialize.instructions` (independent of token identity/scopes and containing no secrets) and the tool descriptions ask models to follow **value over volume**: write concise, high-signal pages and edits without filler or repetition; before editing, call `get_page` and preserve the existing author's voice, tone, terminology, language, heading structure, formatting, and links; change only what is necessary; check conventions with `search_page`/`index`/`get_page`; use wiki links; do not invent facts; and pass `expected_revision` to avoid blind overwrites.

In production use HTTPS — the bearer token is not encrypted without TLS. Backups of `authors/` keep token hashes but cannot recover plaintext; revoke a lost token and generate a new one. The top-level `mcp` path segment is reserved and cannot be a page path.

## Seed pages

Mobiki ships built-in starter pages for new wikis. Run the seed command **while the server is stopped** (edit locks live in memory and seed writes directly to the same `data_dir`):

```sh
go run ./cmd/mobiki seed -config config.json -lang en
```

- `-lang en|pl|es|all` selects the starter language. The default is `en`. Seed language is independent of the interface language in `config.lang`.
- Pages are published as the system author `author-mobiki` (**Mobiki Team**), which has no passkeys and cannot sign in.
- Built-in pages: Polish `warunki` and `jak-korzystac`; English `terms` and `how-to-use`; Spanish `terminos` and `como-usar`.
- Seeding is idempotent and never overwrites existing pages or user drafts: existing pages are skipped, rerunning is safe. Use `-dry-run` to see what would be created. Flags: `-config`, `-data`, `-lang`, `-dry-run`.

## Contributions

Mobiki is developed by its maintainer with the help of AI agents. **Issues and task requests are welcome; external code contributions and pull requests are not accepted** — pull requests are closed without being merged. See [CONTRIBUTIONS.md](CONTRIBUTIONS.md) (English only; [CONTRIBUTING.md](CONTRIBUTING.md) points to it) and the guides at [`.github/ISSUE_TEMPLATE/`](.github/ISSUE_TEMPLATE/):

- **Task or feature request** — new behavior or improvements;
- **Bug report** — something broken;
- **Content, docs, or translation** — wiki content, documentation, or translation requests.

Issue content is public: never include secrets, tokens, passwords, personal data, or private logs. The full guide lives in [CONTRIBUTIONS.md](CONTRIBUTIONS.md) in the repository (English only) and is linked from the wiki footer; it is not a page served by the wiki. Editing wiki pages on a Mobiki instance (signed-in authors with passkeys) is separate from contributing to Mobiki software.

## Development

### Architecture

```text
cmd/mobiki/          entry point, CLI flags, seed and upload-worker commands, graceful shutdown
internal/config/     config loading/validation, data-directory initialization
internal/seo/        pure SEO metadata logic (plain text, description, keywords, canonical)
internal/og/         deterministic 1200×630 Open Graph SVG generator
internal/model/      shared data model (pages, revisions, drafts, documents, block metadata)
internal/fsutil/     path normalization, SafeJoin, atomic writes + fsync
internal/markdown/   canonical Markdown parser/serializer, safe renderer, video rules
internal/storage/    immutable page snapshots/manifests/revisions, drafts
internal/assets/     validated asset store, filesystem + S3 backends, async upload jobs
internal/index/      in-memory indexes: pages, search, backlinks, author stats, sections
internal/auth/       authors, WebAuthn/passkeys, sessions, CSRF, rate limiting, MCP tokens
internal/wiki/       locks, autosave, publishing, restore, diff, on-this-day, index sync
internal/diff/       line-based revision diff
internal/mcp/        MCP JSON-RPC server, tools, service integration
internal/seed/       embedded starter pages (en, pl, es) and idempotent seeding
web/                 HTTP handlers, middleware, html/template templates, embedded static/PWA, editor
  editor/            Tiptap/ProseMirror source, Markdown bridge, Mermaid entry, Node tests
docs/                operational guides in English, Polish and Spanish
examples/fly.io/     Fly.io deployment example
scripts/             backup-restic.sh, git-backup.sh
```

Templates and static files are embedded into the Go binary via `web/embed.go`.

### Tests and builds

```sh
go test ./...
go test -race ./internal/storage/... ./internal/index/... ./internal/auth/... ./internal/wiki/... ./web/...
go vet ./...
npm test                 # Node tests for editor/Markdown/Mermaid logic
npm run build:editor     # rebuild web/static/js/editor.bundle.js
npm run build:mermaid    # rebuild web/static/js/mermaid.bundle.js
npm run build            # both bundles
```

Or with the [Taskfile](Taskfile.yml) and [Task](https://taskfile.dev) (`brew install go-task`): `task run`, `task build` (outputs `bin/mobiki`), `task test`, `task test-race`, `task vet`, `task build-editor` (runs both bundle builds), `task test-editor`, `task e2e`. Run `task --list` for a summary.

Notes:

- **Committed bundles:** `web/static/js/editor.bundle.js` (~0.46 MB) and `web/static/js/mermaid.bundle.js` (~3.5 MB) are committed on purpose so Go builds and Docker builds do not need Node.js. If you change `web/editor/`, rebuild with `npm run build:editor` or `npm run build` and commit the result; the release workflow verifies the editor bundle is up to date (`npm run build:editor` followed by `git diff --exit-code`). Mermaid is intentionally not precached by the service worker; it is fetched on demand only on pages with diagrams.
- `go.mod` declares Go `1.26.0`; the release workflow uses Node 24 for tests and bundle verification (Node 20+ is sufficient locally).
- JavaScript tests run with Node's built-in test runner (`node --test web/editor/*.test.mjs`); no browser or external test framework is required.
- `go test -race` is run in `task test-race` over the concurrency-sensitive packages listed above.

## License

Mobiki is open-source software released under the **MIT License**. See [LICENSE](LICENSE).

```text
Copyright (c) 2026 worotyns
```

Source code and releases: [https://github.com/worotyns/mobiki](https://github.com/worotyns/mobiki).

Attribution: the Mobiki web UI includes a footer credit **"Powered by Mobiki"** linking to the repository, and the footer contribution guide links to [CONTRIBUTIONS.md](CONTRIBUTIONS.md) and the MIT License. Bundled third-party libraries (for example Alpine.js, Tiptap/ProseMirror, and Mermaid) retain their own licenses; see [package.json](package.json) and the license header in `web/static/vendor/`.

## Non-goals and limitations

Mobiki is deliberately a small, focused wiki engine. The following are out of scope for the MVP / 1.0.0:

- **No real-time collaboration:** no concurrent editing, WebSockets, CRDT, or shared cursors. One page has at most one active editor via an in-memory lock.
- **No private pages, workspaces, or roles:** all published pages are public; every authenticated author can create pages and edit any existing page. Authorship is for contribution history, not access control.
- **No social or gamification features:** no comments, likes, followers, reputation, streaks, points, or complex editorial workflow.
- **No multi-instance or distributed storage:** one process owns one data directory. S3 is optional asset storage only — pages, revisions, authors, and drafts always live on the local filesystem. There is no distributed storage backend.
- **No full offline mode:** the PWA caches static assets only; offline editing is not supported.
- **No plugin system or domain-specific features:** the core stays a general-purpose wiki engine (no built-in city/district/place/event concepts).
- **No SPA or heavy frontend framework:** the server renders HTML; JavaScript enhances interactions and is required only for the editor (and for rendering Mermaid diagrams — the source fallback remains visible without it), while reading, navigation, search, index, history, and forms work without JavaScript.
- **Session/lock volatility:** sessions and edit locks live in memory; restarting logs users out and clears locks. Drafts remain on disk.
- **No account recovery:** losing all passkeys loses the account. `base_url`/domain changes break existing passkeys until re-registered.
- **Asset limitations:** no HTTP Range requests (large video seeking depends on browser progressive download), no asset deletion API or automatic bucket lifecycle management, no automatic migration between filesystem and S3 backends (manual migration is documented), and no automatic fallback between backends. S3 credential fields are rejected in `config.json`; provide credentials through the environment.
- **Async worker limitations:** the job queue and staging live on local disk and need room for the largest in-flight upload. If the main process cannot spawn child processes, run `mobiki worker assets --once` periodically (cron/sidecar) against the same `data_dir`; claims prevent duplicate processing.
- **MCP limitations:** tokens have no TTL and are revoked manually; plaintext is shown once and cannot be recovered from backups; use HTTPS.
- **SEO/OG limitations:** the dynamic Open Graph image is SVG, which some services do not render; use a PNG/JPEG `og_image` override for those services.
- **Git is optional:** Git backup and versioning are optional external tools and never required for Mobiki to run; Git does not replace the built-in immutable revision history.
- **Data corruption handling:** corrupt pages are reported (startup logs, error pages, skipped in indexes) rather than silently repaired or overwritten; restore from a backup or fix files manually and reindex.

The full original design document is [`concept.md`](concept.md) (in Polish).
