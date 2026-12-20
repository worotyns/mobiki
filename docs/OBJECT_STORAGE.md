# Optional S3-compatible object storage and async asset uploads

Mobiki stores pages, revisions, authors and drafts on the local filesystem.
Assets (images, audio, video and attachments) use the local filesystem by
default as well. Optionally, asset content and metadata can be stored in any
S3-compatible object storage service while pages and revisions remain local.

Supported providers include AWS S3, Cloudflare R2, Backblaze B2, Garage and
other S3-compatible services. The backend uses the official AWS SDK for Go v2
and supports custom endpoints and path-style addressing.

## Configuration

Add `asset_storage` to `config.json`. With `backend: "filesystem"` the layout
under `data/assets/<kind>/<asset-id>/` is unchanged.

```json
{
  "max_asset_bytes": 10485760,
  "max_video_bytes": 262144000,
  "upload_async_threshold_bytes": 8388608,
  "asset_storage": {
    "backend": "filesystem",
    "s3": {
      "endpoint": "",
      "bucket": "",
      "region": "",
      "prefix": "assets/",
      "path_style": true
    }
  }
}
```

To use object storage set `"backend": "s3"` and fill the `s3` section:

```json
"asset_storage": {
  "backend": "s3",
  "s3": {
    "endpoint": "https://<ACCOUNT_ID>.r2.cloudflarestorage.com",
    "bucket": "mobiki-assets",
    "region": "auto",
    "prefix": "assets/",
    "path_style": true
  }
}
```

| Field | Meaning |
|---|---|
| `asset_storage.backend` | `filesystem` (default) or `s3`. |
| `s3.endpoint` | Base URL (`http(s)://host[:port]`) for S3-compatible providers. Empty selects AWS S3. Userinfo, paths, queries and fragments are rejected. |
| `s3.bucket` | Bucket name. Required for `s3`. |
| `s3.region` | Signing region (for example `us-east-1`, `auto` for R2, or the region configured in Garage). Required for `s3`. |
| `s3.prefix` | Optional slash-separated key prefix, normalized with a trailing slash. Empty means bucket root. `..`, absolute paths, whitespace and control characters are rejected. |
| `s3.path_style` | Use path-style addressing (`endpoint/bucket/key`). Defaults to `true` for broad compatibility with S3-compatible services. Set `false` for AWS virtual-hosted-style if desired. |
| `upload_async_threshold_bytes` | Maximum upload size (default 8 MiB) saved synchronously with the filesystem backend. Larger uploads, and **all** uploads with `s3`, are processed asynchronously. |

Configuration validation rejects unknown fields and credential-like field
names (`access_key`, `secret`, `session_token`, `password`, etc.). **Never put
credentials in `config.json` or in the repository.**

### Credentials

Credentials come only from the environment or the standard AWS credential
chain:

```dotenv
MOBIKI_S3_ACCESS_KEY_ID=
MOBIKI_S3_SECRET_ACCESS_KEY=
# Optional for temporary credentials:
MOBIKI_S3_SESSION_TOKEN=
```

If the `MOBIKI_S3_*` variables are not set, the SDK default chain is used:
`AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY`/`AWS_SESSION_TOKEN`, shared config
(`~/.aws`), and IAM roles / workload identity on supported platforms. When
`MOBIKI_S3_ACCESS_KEY_ID` is set, `MOBIKI_S3_SECRET_ACCESS_KEY` must be set
too. Secrets are never written to job files, logs or API responses, and
backend errors redact credential values.

The S3 client is lazy: server startup does not contact the bucket. A wrong
endpoint or unavailable bucket surfaces on asset operations and upload jobs
(with a safe `storage_error` job status and HTTP 502 on asset reads).

### Provider examples

AWS S3:

```json
"asset_storage": {
  "backend": "s3",
  "s3": {
    "endpoint": "",
    "bucket": "mobiki-assets",
    "region": "eu-central-1",
    "prefix": "assets/",
    "path_style": false
  }
}
```

Cloudflare R2:

```json
"asset_storage": {
  "backend": "s3",
  "s3": {
    "endpoint": "https://<ACCOUNT_ID>.r2.cloudflarestorage.com",
    "bucket": "mobiki-assets",
    "region": "auto",
    "prefix": "assets/",
    "path_style": true
  }
}
```

Backblaze B2 (S3-compatible API):

```json
"asset_storage": {
  "backend": "s3",
  "s3": {
    "endpoint": "https://s3.us-west-004.backblazeb2.com",
    "bucket": "mobiki-assets",
    "region": "us-west-004",
    "prefix": "assets/",
    "path_style": true
  }
}
```

Garage (example endpoint on a private network):

```json
"asset_storage": {
  "backend": "s3",
  "s3": {
    "endpoint": "http://garage:3900",
    "bucket": "mobiki-assets",
    "region": "garage",
    "prefix": "assets/",
    "path_style": true
  }
}
```

Use HTTPS whenever the endpoint crosses an untrusted network. Plain HTTP is
intended only for local development or private container networks such as
Garage in Docker/Podman Compose. The endpoint is operator configuration only;
request content can never choose or influence it.

## Bucket layout and security

Objects are stored under deterministic keys derived from validated asset IDs:

```text
<prefix><kind>/<asset-id>/content
<prefix><kind>/<asset-id>/asset.json
```

`kind` is one of `images`, `audio`, `video`, `attachments`; the asset ID matches
`^asset-[a-z0-9]{6,32}$`. Original upload filenames never appear in keys (the
sanitized filename is only stored inside `asset.json` for `Content-Disposition`).
Metadata lives in S3 together with content, so the bucket is self-contained.
File type sniffing, extension allowlists/denylists, per-kind size limits,
metadata validation and content-size checks are identical to the filesystem
backend.

Recommended bucket settings:

- Keep the bucket **private**. Disable public access and do not attach a public
  bucket policy or CDN origin.
- Allow only the required object actions for the prefix, for example
  `s3:PutObject`, `s3:GetObject` and `s3:DeleteObject` on
  `arn:aws:s3:::<bucket>/<prefix>*`. Listing the bucket is not required.
- Require TLS and enable server-side encryption (SSE-S3, SSE-KMS or the
  provider equivalent).
- Use versioning and/or replication if you need protection against accidental
  overwrites/deletes; configure lifecycle rules carefully so live assets are
  never expired by mistake.
- **Do not expose presigned URLs.** Mobiki proxies `GET/HEAD /assets/{id}`
  itself and always sends `Content-Type` from validated metadata,
  `X-Content-Type-Options: nosniff`, `Content-Disposition`,
  `Cache-Control: public, max-age=31536000, immutable` and `Content-Length`.
  Backend failures return 404/502 without leaking backend details or secrets.

## Asynchronous uploads and worker subprocess

`POST /api/assets` requires a signed-in author and CSRF. The multipart file is
streamed to a private staging file on local disk:

```text
<data_dir>/upload-jobs/staging/<job-id>.part
```

Directories are `0700`, files are `0600`, and the stream is capped at
`max(max_asset_bytes, max_video_bytes)` (and by the HTTP body limit plus
multipart overhead). Nothing is buffered completely in memory.

Synchronous vs asynchronous rule:

- Filesystem backend and `size <= upload_async_threshold_bytes`: save
  synchronously and return `201 Created` with
  `{id, url, kind, content_type, size}` (the historical response).
- Filesystem backend and larger files, or **any** upload with the `s3`
  backend: persist a durable job at
  `<data_dir>/upload-jobs/<job-id>.json` with status `pending`, then launch a
  worker subprocess and return `202 Accepted` with
  `{id, status: "pending", status_url: "/api/assets/uploads/<job-id>"}` and
  `Cache-Control: no-store`.

The production server starts the worker with its own executable:

```text
mobiki worker assets --once -config <config> -data <data_dir>
```

The child inherits the server environment (including S3 credential variables)
and is detached: the HTTP handler only waits for `Start()`, not for the S3
upload. If the subprocess cannot be started, the job is marked `error`
(`worker_failed`), staging is removed and the API returns 500. A job is
idempotent: processing uses an exclusive `O_EXCL` claim file
(`<job-id>.claim` containing the worker PID) and atomic JSON updates, so
multiple pending jobs and multiple workers never process the same job twice.
Jobs interrupted by a crash are reset to `pending` (or marked `staging_missing`
if the staging file is gone) on server/worker startup.

Worker behavior:

- `--once` drains all pending jobs and exits; without `--once` it polls until
  SIGINT/SIGTERM. Exit code is 0 when the queue was drained (including jobs
  that ended in `error` status); non-zero indicates a configuration or queue
  failure.
- Each job re-validates MIME type/extension/size, writes the asset atomically
  (local rename or S3 `PutObject` of content then metadata) and updates the job
  to `ready` with the asset metadata or `error` with a safe message/code.
- Staging is removed on success and on error. Completed jobs are kept for
  24 hours for status polling, then cleaned up together with orphan staging
  files. `data/upload-jobs/` is runtime state and is excluded from backups and
  Git backups.
- The server also launches the worker at startup if pending jobs exist after a
  restart. In platforms where the main process cannot spawn children, run
  `mobiki worker assets --once` periodically (cron/sidecar) against the same
  `data_dir`; claims keep it safe.

### Job status API

`GET /api/assets/uploads/{jobID}` (authenticated; only the job owner can see
it; other users and missing/expired jobs return 404) returns `no-store` JSON:

```json
{"id":"job-...","status":"pending"}
{"id":"job-...","status":"processing"}
{"id":"job-...","status":"ready","asset":{"id":"asset-...","url":"/assets/asset-...","kind":"image","content_type":"image/png","size":1234}}
{"id":"job-...","status":"error","error":"Unsupported file type","code":"unsupported_media_type"}
```

Statuses are `pending`, `processing`, `ready`, `error`. Job error messages are
fixed safe messages (for example `File too large`, `Unsupported file type`,
`Asset storage is temporarily unavailable`); raw backend errors and secrets are
never exposed.

The editor handles both `201` and `202`. For `202` it polls `status_url` with
same-origin credentials, exponential backoff from 500 ms up to 2 s, and a
15-minute timeout, showing `Uploading…` and `Processing…` states and inserting
the asset (image/video/attachment) only after `ready`.

## Migration and backup

Changing `asset_storage.backend` from `filesystem` to `s3` does not read or
delete existing local files; there is no automatic fallback between backends
and no built-in migration command in this release. Existing assets remain
served only from whichever backend is configured. To migrate manually while
the server is stopped:

1. Back up `data/assets/` and `config.json` first.
2. For each local asset directory `data/assets/<kind>/<asset-id>/`, upload
   `content` to `<prefix><kind>/<asset-id>/content` with the MIME type from
   `asset.json`, and upload `asset.json` to `<prefix><kind>/<asset-id>/asset.json`.
   Any S3-compatible CLI or `rclone` can copy the tree; keep the exact key
   layout above.
3. Verify a few assets via the bucket before switching `backend` to `s3`.
4. Only after verification remove or archive the local `data/assets/` copy if
   desired. Mobiki never deletes local asset files automatically.

Backup implications:

- With the **filesystem** backend, existing `restic` backups include
  `data/assets/` as before.
- With the **s3** backend, `data/assets/` is empty (or only historical files
  after a manual migration). The authoritative asset content and metadata are
  in the bucket; protect them with bucket versioning/replication/lifecycle or
  back the bucket up with your provider tools. `restic` still backs up pages,
  revisions, authors, drafts and `config.json` (and the bucket is not needed to
  restore pages themselves, only to serve assets referenced by them).
- `data/upload-jobs/` contains in-flight staging and short-lived job status; it
  is excluded from `restic` and Git backups. A pending upload can be retried by
  the user after a restore; assets already marked `ready` are in the configured
  asset backend.
- See `docs/BACKUP.md` for the restic standard and restore procedure.

## Limits and caveats

- The job queue and staging live on local disk: `data_dir` must have room for
  the largest in-flight upload (up to `max_video_bytes`). Multiple Mobiki
  server instances sharing one data directory are not supported.
- Asset reads are proxied in full (`GET`/`HEAD`); HTTP Range requests are not
  implemented in this release, so large video seeking depends on the browser's
  progressive download behavior.
- There is no asset deletion API or automatic bucket lifecycle management;
  manage retention/versioning in the provider.
- Alternate backends do not change the validation policy or safe response
  headers; `Content-Type` always comes from validated metadata, never from the
  bucket's object metadata alone.
