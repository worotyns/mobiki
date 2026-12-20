# Mobiki 1.0.0 — Security Audit (OWASP Top 10)

**Audit date:** 2026-12-20
**Target version:** Mobiki 1.0.0
**Scope:** Go server, embedded templates/static assets, editor and Mermaid bundles, asset storage and async upload worker, MCP endpoint and token management, authentication/WebAuthn/CSRF/rate limiting, backup and deployment scripts, Docker/Fly.io examples, and the release workflow.
**Baseline:** commit `4225fdc` plus the follow-up hardening and regression tests in this audit's working tree.

## 1. Executive summary

No known High or Critical vulnerability remains open in the audited code. The audit found and remediated two Medium availability/secret-handling issues in the follow-up pass, confirmed and completed the hardening from `4225fdc`, and added regression tests for every new control.

Key outcomes:

- The only dependency finding was six Go standard-library advisories present in the local Go 1.27.4 toolchain. The project now pins **Go 1.27.5** in `go.mod`, the release workflow and the Docker build; `govulncheck` with Go 1.27.5 reports **No vulnerabilities found**. Developers must use Go 1.27.5 (or allow Go's toolchain auto-selection) rather than an older local toolchain.
- `npm audit` reports **0 vulnerabilities** for both production and full dependency trees.
- Anonymous and authenticated multipart parsing is bounded, temporary multipart files are removed on every path, and upload multipart part flooding is rejected.
- Uploads are allowlisted by both sniffed MIME type and extension, streamed to private staging, served with validated `Content-Type`/`Content-Disposition`, `X-Content-Type-Options: nosniff` and a sandbox CSP. HTML, SVG, JS, XML, executables and polyglot markup are never served as active content.
- Markdown, templates, author names, page metadata, diffs, search results, 404 pages, OG SVG and Mermaid output are escaped/sanitized; the CSP has no `unsafe-eval` or inline script allowance. `style-src 'unsafe-inline'` remains a deliberate, documented exception for Mermaid's inline SVG styles.
- Path handling is centralized through `fsutil.NormalizePagePath` and `fsutil.SafeJoin`; symlink checks and private permissions cover drafts, authors, upload jobs, indexes and `.gitignore`.
- WebAuthn registration and sign-in require user verification; clone warnings are rejected; sessions are rotated on login/registration, bound to hashed tokens in memory, and cookies are `HttpOnly`, `SameSite=Lax`, and `Secure` by default for HTTPS.
- Git/restic/Fly scripts quote values, reject control characters and embedded credential URLs, require private restic password files, pass absolute targets and avoid logging credentials.
- GitHub Actions are pinned to full commit SHAs, checkout credentials are not persisted, and the backup sidecar image is pinned instead of using `latest`.

Verification results are in [section 3](#3-methodology-and-tool-results), the OWASP matrix is in [section 4](#4-owasp-top-10-matrix), findings are in [section 6](#6-findings-and-remediation), and accepted risks are in [section 7](#7-accepted-risks-and-limitations).

## 2. Scope and data handling

The audit covered:

- HTTP routing, middleware, body limits, CSRF, sessions, rate limiting, cookies and security headers (`web/`).
- Markdown parsing/rendering, editor schema, Mermaid rendering/sanitization, OG SVG and SEO metadata (`internal/markdown`, `internal/og`, `internal/seo`, `web/editor`, `web/static`).
- Path validation, filesystem stores, symlink handling, atomic writes and file permissions (`internal/fsutil`, `internal/storage`, `internal/wiki`, `internal/assets`, `internal/config`, `internal/seed`).
- Authentication, WebAuthn ceremonies, author/token persistence, MCP bearer tokens and tool scopes (`internal/auth`, `internal/mcp`).
- Asset uploads, validation, filesystem/S3 backends, async worker and subprocess launch (`internal/assets`, `cmd/mobiki`).
- Backup scripts, Fly.io wrapper scripts, Dockerfiles, compose files, `.dockerignore`, `.env.example` and `.github/workflows/release.yml`.
- Dependencies and build metadata (`go.mod`, `go.sum`, `package.json`, `package-lock.json`).

User data in `data/` and `config.json` was not modified. The E2E suite ran against a fresh temporary data directory.

## 3. Methodology and tool results

### 3.1 Static review and targeted searches

The full diff of `4225fdc` and the critical server/storage/auth/asset paths were reviewed manually. Targeted searches were run for:

- `template.HTML` / `template.JS` — only the trusted Markdown renderer, editor JSON config and render model use them; JSON is encoded with HTML escaping (`\u003c`/`\u003e`/`\u0026`) and Markdown escapes every text/attribute value.
- `os/exec`, `unsafe`, `InsecureSkipVerify`, runtime `http.Client`/`http.Get` — only the worker subprocess launcher (argument list, no shell), test helpers and the bounded S3 HTTP client exist; there is no server-side fetch of user-supplied URLs.
- `eval`, `new Function`, `innerHTML`, `document.write`, `srcdoc` in editor/static JS — no untrusted HTML assignment; the only `innerHTML` uses static icon/template data and the inert Mermaid fallback template before sanitization.
- `template.HTML`/`template.JS` output, raw HTML in Markdown, `href`/`src`/video embed handling, `Content-Disposition` filename sanitization, and CRLF/quote injection cases.
- Secret/token/password logging, `TODO`/`FIXME`/`DEBUG` markers, default credentials and example files.

### 3.2 Go dependency scan (`govulncheck`)

Using the pinned toolchain (Go 1.27.5):

```text
$ GOTOOLCHAIN=go1.27.5 go run golang.org/x/vuln/cmd/govulncheck@latest ./...
No vulnerabilities found.
```

Using the machine's globally selected local Go 1.27.4 (`GOTOOLCHAIN=local`), `govulncheck` did find six standard-library advisories, all fixed in Go 1.27.5:

- `GO-2026-7052` — excessive CPU in ReverseProxy/net/http/httputil
- `GO-2026-7051` — excessive CPU in IDNA processing in net/http
- `GO-2026-7049` — HTTPS proxy HTTP/2 connection pooling in net/http
- `GO-2026-7039` — mime/multipart small field names pinning large headers
- `GO-2026-7038` — encoding/json unused error memory consumption
- `GO-2026-7037` — excessive allocations in media type parsing

Mitigation: `go.mod` pins `toolchain go1.27.5`, `Dockerfile` builds with `golang:1.27.5-alpine`, and `.github/workflows/release.yml` uses Go `1.27.5`. The local 1.27.4 result is recorded so local developers know to upgrade or keep toolchain auto-selection enabled.

### 3.3 JavaScript dependencies and bundles

```text
$ npm audit --omit=dev   -> found 0 vulnerabilities
$ npm audit              -> found 0 vulnerabilities
```

Installed direct versions at audit time: `@tiptap/*` 3.35.3, `mermaid` 11.17.2, `esbuild` 0.28.2, `playwright-core` 1.66.1; Mermaid's transitive `dompurify` 3.5.1 and `katex` 0.18.10 (via the existing `overrides` entry). Node 24.22.1, npm 11.19.1.

```text
$ npm test       -> PASS (101 tests)
$ npm run build  -> PASS (editor bundle unchanged; Mermaid bundle rebuilt after sanitizer hardening)
```

### 3.4 Go tests, vet and race detector

```text
$ go test ./...           -> PASS (all packages)
$ go vet ./...            -> PASS
$ GOTOOLCHAIN=go1.27.5 go test -race \
    ./internal/storage/... ./internal/index/... ./internal/auth/... \
    ./internal/wiki/... ./web/... -> PASS
```

### 3.5 Shell, container and E2E checks

```text
$ bash -n scripts/git-backup.sh scripts/backup-restic.sh -> PASS
$ sh -n examples/fly.io/*.sh                               -> PASS
$ npm run test:e2e                                        -> PASS (20/20 steps)
$ podman build -t mobiki:e2e-smoke .                      -> PASS
```

The E2E suite ran with `GOTOOLCHAIN=go1.27.5` against a fresh seeded temporary data directory and covered auth/CSRF/session protection, editor and asset uploads, upload rejections, XSS/Mermaid, path traversal, MCP scopes/revoke, rate limiting, security headers, PWA cache boundaries and server-log secret checks. It also runs `podman compose config` for the main, backup and Git-backup compose files.

## 4. OWASP Top 10 matrix

| Area | What was checked | Result / risk | Status, fix and regression tests |
|---|---|---|---|
| **A01 Broken Access Control / path traversal** | Every mutating route requires auth + CSRF; author own-profile/MCP-token ownership; MCP token revoke IDOR; lock token author binding; publish/restore/draft lock enforcement; page/path/ID validation; `..`, `%2e%2e`, encoded slashes, backslash, NUL, absolute paths, reserved routes (`api`, `assets`, `static`, `og`, `mcp`, `create`, `diff`, `edit`, `history`, `revisions`, `restore`, etc.); `SafeJoin`, symlinks in pages/drafts/authors/assets/jobs/indexes, `.gitignore`; HTTP methods/HEAD/OPTIONS and `next` redirects. | No open High/Medium IDOR or traversal found. Path/route reservation mismatch (`create`/`diff`) and heartbeat cross-author probing were low-risk issues and were fixed. | Go/JS reserved segments aligned (`internal/fsutil`, `web/editor/markdown.js`); heartbeat bound to session author (`web/handlers_api.go`, `internal/wiki/locks.go`); `SafeJoin` + symlink rejection extended; `next` hardened; tests: `TestPathTraversalAndReservedPaths`, `TestSymlinksInPagesRejected`, `TestDraftSecurityAndTraversal`, `TestUploadJobRejectsSymlinkedJobAndStagingFiles`, `TestNewJobManagerRejectsSymlinkedRoots`, `TestInitDataDirRejectsSymlinks`, `TestNewServiceRejectsSymlinkedAuthorsDirAndUsesPrivateDir`, `TestReservedActionSegmentsRejectedByCreateForm`, `TestSafeNextOpenRedirectHardening`, `TestHeartbeatIsBoundToLockOwner`, `og-reserved`/`mcp-reserved`/`contributions-reserved` JS tests, E2E `security-xss-upload-path` and traversal assertions. |
| **A02 Cryptographic Failures / secrets** | `crypto/rand` usage and entropy; session/lock/MCP token hashing and constant-time compare; session rotation and invalidation; MCP plaintext shown once and only hash stored; WebAuthn RP ID/origin, UV required, credential counter/CloneWarning; cookies `HttpOnly`/`SameSite`/`Secure`; secret hygiene in repo/config/env/logs; data/author/draft/job file permissions. | No plaintext session/lock/MCP token storage, weak PRNG or cookie flag issue found. WebAuthn UV was `preferred` and clone warnings were not rejected; fixed. Author/draft/job permissions tightened. | UV now `VerificationRequired`; clone-warning rejection; private `0700`/`0600` dirs/files and symlink checks (`internal/auth`, `internal/storage`, `internal/config`, `internal/seed`, `internal/assets`); MCP token creation/revocation logs only IDs; sessions/CSRF cookies configured `HttpOnly`/SameSite/Secure; tests: `TestBeginRegistrationOptions`, `TestBeginDiscoverableLoginOptions`, `TestValidateAssertedCredentialRejectsCloneWarning`, `TestDraftStorePrivatePermissions`, `TestInitDataDirPrivatePermissions`, `TestNewServiceRejectsSymlinkedAuthorsDirAndUsesPrivateDir`, `TestSessionCreateValidateDestroy`, `TestSessionRotation`, `TestSessionCookies`, `TestMCPTokenAPIAuthCSRFAndOneTimePlaintext`, `TestS3BackendErrorsAndSecretRedaction`, E2E `secrets-not-in-server-log`. |
| **A03 Injection — XSS, Markdown, HTML, SVG, Mermaid, shell** | Markdown raw HTML/script/event-handler/`javascript:`/`data:`/`vbscript:`/attribute injection; titles/tags/display names/token names; search/404/diff/history/recent/breadcrumbs; templates and JSON script config; Mermaid strict mode/sanitizer (scripts, embeds, `foreignObject`, animation, event handlers, external/local-only hrefs, unsafe CSS, presentation URLs); OG SVG XML escaping and forbidden elements; editor link/image/wiki/video validation; shell/command quoting and shell metacharacters in backup/Fly scripts. | Markdown/template/OG/editor escaping is solid; fixed Mermaid sanitizer gaps for CSS `image-set()`/`image()`/`cross-fade()` and SVG presentation `url(...)` references, plus URL/control-character/credential handling in scripts. No server command execution from user content. | Hardened `web/editor/mermaid-logic.js` and rebuilt bundle; added tests in `mermaid.test.mjs`, `TestRenderMermaidEscapesXSSSource`, `TestRenderEscapesXSS`, `TestXSSEscapedAndNoInlineScriptsInScreens`, `TestDiffEscapesUserContent`, `TestOGEndpointEscapesXSS`, `TestSEOEscapingXSS`, `TestDisplayNameFormEscapingAndNoInlineScripts`, `TestOnThisDayEscapesTitleAndAuthorXSS`, `TestContributionsEscapingAndTemplate`, `TestRenderVideoEmbedBlocksXSS`, `TestValidateForPublishRejectsUnsafeContent`, E2E `security-xss-upload-path`/`mermaid-lazy-load-and-csp`; script injection tests in `TestGitBackupRejectsCredentialURLAndShellInjection`, `TestBackupResticQuotesPathsAndProtectsPasswordFile`. |
| **A04 Insecure design** | Registration open + rate limit; no account recovery; edit locks/version checks; publish/restore lock enforcement; MCP create/edit lock and revision behavior; display-name retention; seed never overwrites; no private pages/roles; S3 optional asset-only design; upload async thresholds/recovery. | No High/Medium business-logic bypass found. Open registration, shared-edit model and in-memory locks are deliberate 1.0.0 design choices documented as limitations. | Lock/version enforcement verified in `TestPublishValidationMismatchAndLocks`, `TestRestoreRejections`, `TestConcurrentPublishSamePage`, `TestConcurrentOpenEditorAndStartNewPage`, `TestMCPToolsWorkflowWithWiki`, `TestSeedCLI...`; E2E locked-edit/restore/MCP scope scenarios. Accepted design risks documented below. |
| **A05 Security misconfiguration** | CSP, `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Permissions-Policy`, HSTS for HTTPS; error/404/405/400/413/415/423/429 consistency; `Server`/stack traces to clients; `http.Server` timeouts; body/multipart/file limits; static/embed exposure; directory listing; Docker non-root/no secrets; cache headers; service worker scope/cache rules; debug flags/defaults; `template.HTML`/`template.JS`, `unsafe`, `InsecureSkipVerify`, CORS. | No open configuration issue. Dynamic HTML/API lacked `no-store`; asset responses inherited the app CSP; fixed. CSP keeps `script-src 'self'` (no `unsafe-eval`/inline script) with only documented `style-src 'unsafe-inline'` for Mermaid. | Added `Cache-Control: no-store` on rendered HTML/JSON and sandbox CSP on assets; `withRecover` returns generic errors; `http.Server` has read-header/read/write/idle timeouts; Docker runs UID/GID 10001 and `.dockerignore` excludes data/config/secrets/local E2E artifacts; tests: `TestDynamicResponsesUseNoStoreAndAssetsAreSandboxed`, `TestCSPFrameSrcAllowlist`, `TestVideoEmbedPageRenderAndCSP`, `TestMermaidPageRenderFallbackEscapeAndCSP`, `TestFavicon...`, `TestPublicRoutesLandingAndPWA`/`TestMermaidBundleStaticServedAndNotPrecached`, E2E header/CSP/sw assertions. |
| **A06 Vulnerable and outdated components** | `go vet`; `govulncheck`; `npm audit` (prod/full); Mermaid/DOMPurify/KaTeX/Tiptap/Alpine/esbuild versions; Go/Mermaid/Tiptap/Alpine/GitHub Action/Docker base versions; known Mermaid XSS and sanitizer config; lockfiles. | Six Go standard-library advisories affected local Go 1.27.4; fixed by pinning 1.27.5 and verified clean with `govulncheck`. No npm advisories. Mermaid 11.17.2 with DOMPurify 3.5.1 and strict mode plus local sanitizer. | `go.mod` toolchain, Dockerfile and release workflow set Go 1.27.5; `package.json` keeps `katex` override (lockfile resolved 0.18.10); `go mod tidy` state committed; `npm audit` 0; E2E verifies Mermaid lazy-load/CSP and malicious diagram safety. Base image tags are version-pinned but not digest-pinned (accepted risk). |
| **A07 Identification and Authentication Failures** | Passkey registration/login/add-passkey ceremonies, one-time ceremony consumption/TTL/purpose/author binding, discoverable login, user verification, counter/clone handling, multiple passkeys, logout/session invalidation/rotation, session fixation, login/register/logout CSRF, rate limiting and XFF spoofing, MCP token create/list/revoke/auth/scopes/restart. | UV preference was too weak; fixed to required. No auth bypass, session fixation or CSRF/SameSite bypass found. Rate limiter ignores `X-Forwarded-For`; MCP secrets are 256-bit random and constant-time compared. | UV required; clone warning rejected; session rotation on finish; ceremony cookie path/TTL; logout destroys session; CSRF middleware; rate limiter keyed by `RemoteAddr`; tests: `TestAuthAPIBeginFinishCeremonyCookie`, `TestCeremonyOneTimeAndPurposeBinding`, `TestFinishDiscoverableLoginFailureIsGenericAndConsumes`, `TestFinishAddPasskeyBindingAndFailure`, `TestAuthRedirectsCSRFAndLogout`, `TestRateLimitingAuthAPI`, `TestClientIPHelpers`, `TestMCPTokenCreateListAuthRevokeAndRestart`, `TestMCPTokenFormFallbackAndRevoke`, `TestMCPToolsListScopeFilteringAndDescriptions`, E2E auth/rate-limit/MCP tests. |
| **A08 Software and Data Integrity Failures** | Atomic storage staging/fsync/rename/manifest and immutable revisions; corrupt data handling; backup integrity checks; deterministic commit bundles; `go.sum`/`package-lock`; Mermaid/editor build reproducibility; workflow permissions, pinned actions, provenance/SBOM; uploads never executed/extracted; code-block language class only; content-type allowlist. | No integrity bypass found. Supply chain hardening added: Actions pinned to SHA, checkout credentials not persisted, `alpine/git` pinned, local E2E artifacts excluded from Docker context. S3 metadata reads bounded. | Storage tests cover failpoints/corruption/symlinks; release workflow uses `contents: read` default, scoped release job permissions, provenance+SBOM; `TestReleaseWorkflowPinsActionsAndDisablesCredentialPersistence`; `TestStoreS3MetadataSizeLimit`; `TestUploadJobRecoveryAfterCrash`/`TestUploadJobLifecycleAndIdempotency`; `package-lock.json`/`go.sum` present; build verifies committed editor bundle. |
| **A09 Logging and Monitoring Failures** | Secrets/tokens/passwords/cookies in logs; client-visible errors vs stack traces; security event logging (failed auth, rate limit, MCP token create/revoke) without PII/secrets; rotating logs outside repo; backup script output. | No token/password/cookie/stack-trace leakage found. Added safe security event logs and repository URL credential redaction in restic logs. | `writeAuthError` logs failed auth/registration with method/path only; rate-limit warning; MCP token logs include author/token IDs only; S3 error redaction; Git credential URL rejection without echo; restic repository userinfo redacted; tests: `TestS3BackendErrorsAndSecretRedaction`, `TestGitBackupRejectsCredentialURLAndShellInjection`, `TestBackupResticQuotesPathsAndProtectsPasswordFile`, E2E `secrets-not-in-server-log`. |
| **A10 SSRF** | Server-side fetch of user URLs (links, images, video, OG image, favicon, MCP, uploads); runtime HTTP clients/redirects; DNS rebinding/redirect handling; operator-configured S3/backup targets. | No server-side request to user-controlled URLs exists; video embeds are browser-side iframe allowlist (YouTube-nocookie/Vimeo), OG/favicon are metadata only, external `og_image` is rendered escaped and never fetched. S3/restic/Git endpoints are operator configuration. | Verified no `http.Get`/fetch in request paths; S3 AWS SDK client has 2-minute timeout; S3 endpoint validation rejects userinfo/path/query/fragment; accepted operator trust documented below. |

## 5. Detailed analysis

### 5.1 Uploads, async worker and S3

- **Type/extension validation:** strict allowlist (`image/png`, `image/jpeg`, `image/gif`, `image/webp`, `audio/mpeg/ogg/wav/mp4`, `video/mp4/webm/ogg`, `application/pdf`, `text/plain`, `application/zip`) combined with `http.DetectContentType`/custom sniffing and extension matching. Denied MIME types and extensions block HTML/XHTML/SVG/XML/JS/CSS/PHP/shell/executables and also reject markup disguised as `.txt`/`.md`.
- **Content safety:** empty files rejected; polyglot PNG+HTML is stored only as an image, served as `image/png` with `nosniff` and `Content-Security-Policy: default-src 'none'; sandbox`; attachments use `Content-Disposition: attachment`; only images/audio/video are inline. Archives are stored as attachments and never extracted.
- **Names and headers:** filenames are reduced to a basename, control characters/NUL/CR/LF are stripped, length is bounded, quotes/backslashes are escaped in `Content-Disposition`, and tests cover CRLF/quote/header injection. Object keys and local storage paths use server-generated `asset-<random>` IDs, never original filenames. Asset IDs, job IDs and kinds are validated before joins.
- **Limits and streaming:** streaming multipart handler writes directly to `0600` staging (`0700` dir) with a one-byte-over limit check; request body limit is `max(max_asset_bytes, max_video_bytes) + 1 MiB`; per-kind limits are rechecked after sniffing. The multipart parser now rejects requests with more than 32 parts before reading the file; anonymous multipart requests to `/api/assets` without the CSRF header are rejected before parsing; form-field CSRF parsing uses a 1 MiB memory bound.
- **Temporary files:** `ParseMultipartForm` can spill parts to temporary files. The CSRF middleware now removes `r.MultipartForm` temporaries in a deferred cleanup on every outcome (handler success, early error, invalid token), and the upload handler also cleans up on the parsed-form path. Regression tests verify no `multipart-*` files remain after missing-file/invalid-token requests.
- **Symlinks and permissions:** `upload-jobs`, `staging`, `drafts`, `authors` are `0700`; job/staging/draft/author files are `0600`; job/claim/staging paths use `SafeJoin`; symlinked job/staging/claim files, symlinked roots, non-regular files and `.gitignore` symlinks are rejected. Stale claims/staging are recovered safely.
- **Worker subprocess:** launched with `exec.Command(exe, "worker", "assets", "--once", "-config", ..., "-data", ...)` (no shell, fixed arguments), inherits env (including S3 credentials) by design, and logs only job counts/IDs. No user-supplied shell arguments reach the launcher.
- **S3:** deterministic keys; strict bucket/region/endpoint/prefix validation; credentials only from env/AWS chain; secrets redacted from backend errors; bounded HTTP client timeout (2 min); metadata reads limited to 1 MiB; size checks on `content` vs metadata; upload/import validation identical to filesystem; failed metadata put deletes orphan content. The endpoint is operator configuration, never request-controlled.

### 5.2 XSS and content rendering

- **Markdown:** raw HTML is not parsed as HTML; text is HTML-escaped; links allow only `http`, `https`, `mailto` or single-slash local paths without traversal/backslash/space; images allow only `/assets/asset-<id>`; video uses exact canonical YouTube-nocookie/Vimeo URLs or local assets with sandboxed iframes; code is escaped; code-block language becomes a validated class; wiki-link targets are re-normalized. Publishing validates every block/inline again.
- **Templates and metadata:** `html/template` escapes all fields (titles, tags, display names, paths, excerpts, search query, 404 text, error messages, MCP token once, config snippet). The editor config JSON is encoded with HTML escaping and placed in `<script type="application/json">`. Author/token names are validated or escaped. Diff text/signs/classes are escaped. SEO/OG/favicon values are validated and escaped; OG SVG uses `xml.EscapeText` for every user value.
- **Mermaid:** server emits escaped source only; client initializes Mermaid with `securityLevel: 'strict'`, `startOnLoad: false`, global `htmlLabels: false` (labels stay as SVG `<text>` instead of `<foreignObject>`), and sanitizes the parsed SVG before insertion. Sanitizer now removes scripts/embeds/foreignObject/animation/handlers/event attributes, strips all `<a>` hrefs and allows only local-fragment hrefs elsewhere, blocks unsafe CSS (`@import`, `@font-face`, escapes, expression, javascript/behavior, non-fragment `url()`, and `image-set()`/`image()`/`cross-fade()`), and rejects non-local `url(...)` in presentation attributes. Malicious diagram regression tests pass.
- **CSP:** `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self'; media-src 'self'; frame-src https://www.youtube-nocookie.com https://player.vimeo.com; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'`. No `unsafe-eval`, no inline scripts, no external script/style/font/connect origins. `style-src 'unsafe-inline'` is required by Mermaid's inline SVG styles and is kept intentionally.
- **Editor/static JS:** no `eval`/`new Function`, no CDN dependencies, link/image/video/wiki validation mirrors Go, upload responses are validated before insertion, state/status updates use `textContent`.

### 5.3 Path traversal, symlinks and filesystem permissions

- `NormalizePagePath` rejects empty/`.`/`..`/absolute/leading/trailing slash, backslash, NUL, `%`, surrounding whitespace, overlong segments/paths and non-`[a-z0-9_-]` segments; reserves top-level routes and action segments (`edit`, `history`, `revisions`, `restore`, `create`); `diff` is reserved except as the final legacy segment. The editor JS validator matches these rules.
- IDs are server-generated (`page-`, `author-`, `asset-`, `block-`, `job-`, numeric revision directories) and validated with anchored regexes. `fsutil.SafeJoin` cleans relative paths, rejects absolute/escaping paths, verifies `filepath.Rel`, and walks existing components rejecting symlinks under the root.
- Authors/drafts/upload-job roots check symlinks and set private permissions; `InitDataDir` checks every subdirectory and `.gitignore`; index cache writes use `SafeJoin`; seed creates the system author with exclusive link creation without overwriting; storage rejects symlinked page/revision/current/page.json/page.md/draft/asset/job files.
- Local threat model: a process/user with write access to the data directory can still alter or delete data; filesystem checks prevent application writes from following planted symlinks and fail closed on observed symlinks, but full protection against a privileged concurrent local attacker requires OS-level ownership/permissions and a private data directory (documented below).

### 5.4 Authentication, sessions, CSRF, IDOR and MCP

- **WebAuthn:** passkeys only; registration requires full name + passkey; discoverable login; multiple passkeys only for the authenticated author; ceremonies have 32 random bytes, 5-minute TTL, purpose and author binding, one-time consumption; cookies are scoped to `/api/auth`, `HttpOnly`, `SameSite=Lax`, `Secure` per config; RP ID/origin derive from `base_url` and reject userinfo/query/fragment. User verification is required and clone warnings are rejected; credential counters are persisted atomically.
- **Sessions:** 32 random bytes, only SHA-256 hash stored in memory, TTL enforced, rotation/destruction on login/registration/logout, old session destroyed before issuing a new one (no fixation). Restart logs everyone out (in-memory design).
- **CSRF:** every POST except `/mcp` and `/healthz` requires a session-bound token (or anonymous cookie token for pre-auth), read from `X-CSRF-Token` or form field and compared in constant time. Multipart parsing is bounded and temp files are cleaned up. No CORS headers; custom headers cannot be sent cross-origin without preflight, and OPTIONS is rejected. Logout/delete/restore/publish actions are POST.
- **IDOR:** author profile changes and MCP token creation/revocation check the session author against the URL author; MCP token revoke/list are scoped to the session author; upload jobs are visible only to their owner (others get 404); heartbeat/editor/draft/publish/restore validate lock author/token; public profiles expose only public author metadata (template never renders credentials/token hashes).
- **Rate limiting:** `/api/auth/*` limited per TCP peer IP (default 30 per 5 min) with `Retry-After`; `X-Forwarded-For` is intentionally ignored, so spoofed headers cannot bypass it. Behind a reverse proxy all clients share the proxy IP; operators should size the limit or proxy per client.
- **MCP:** `/mcp` is stateless POST JSON-RPC with bearer token only (no cookies/CSRF), `Cache-Control: no-store`; `GET`/other methods return 405. Tokens are `mobiki_mcp_<id>_<32-byte secret>`, only SHA-256 hash persisted, prefix shown in UI, plaintext shown once, 256-bit random secret, constant-time hash compare. Scopes (`search`, `edit`) filter `tools/list` and are enforced server-side on `tools/call`; unknown tools rejected; create/edit use normal wiki locks/revisions and abort cleanup on error; token revoke is immediate and owner-only; token IDs/author IDs only in logs. MCP body is bounded by the 2 MiB server limit; no TTL is a documented limitation, not a bypass.

### 5.5 Scripts, backups, Fly.io and deployment

- `scripts/git-backup.sh`: no `eval`/`set -x`; branch validated with `git check-ref-format`; control characters rejected in `GIT_BRANCH`/`GIT_REMOTE_URL`/`GIT_USER_NAME`/`GIT_USER_EMAIL`/`GIT_SSH_KEY_FILE`/`MOBIKI_DATA_DIR`; embedded userinfo in HTTP(S) remote URLs (case-insensitive, including username-only tokens) rejected without echoing; SSH key path single-quote-escaped; `cd --`/`--` used for option-like paths; no force push; excludes secrets/sessions/indexes/tmp and respects drafts/assets toggles.
- `scripts/backup-restic.sh`: `umask 077`; restic password file must be mode `[0-7]00` (rejects group/world-readable); host/tag must not start `-` or contain control characters; absolute resolved targets prevent option-like paths being parsed as flags; config/data paths resolved; password never passed in argv; repository URL userinfo redacted from log output; `check` after backup; retention validated as positive integers.
- `examples/fly.io/*.sh`: SSH key/known_hosts paths escaped before building `GIT_SSH_COMMAND`; entrypoint validates HTTPS `base_url`, creates secret files `0600` under `0700` secrets dir, never logs secret values, drops root privileges via `su-exec`; backup lock cleanup safe against stale lock; wrappers pass arguments as arrays/quoted values.
- Tests: `TestBackupScriptsShellSyntax`, `TestGitBackupRejectsCredentialURLAndShellInjection`, `TestBackupResticQuotesPathsAndProtectsPasswordFile` (including hostile paths, shell metacharacters, option-like targets, weak password perms and credential redaction).

### 5.6 Docker, CI and supply chain

- Root `Dockerfile`: multi-stage build with `golang:1.27.5-alpine`, static stripped binary, runtime `alpine:3.22`, dedicated non-root UID/GID `10001`, no config/data/secrets baked in, volume `/data`, healthcheck. `.dockerignore` excludes `.git`, config, data, secrets, `node_modules`, local E2E artifacts and local dirs.
- Release workflow: default `permissions: contents: read`, release job scoped to `contents: write`, `packages: write`, `attestations: write`, `id-token: write`; tags only trigger publish, `workflow_dispatch` is build-only; provenance and SBOM enabled; all actions pinned to full commit SHAs; `persist-credentials: false` on both checkouts; Go 1.27.5 pinned; editor bundle diff verified. Backup sidecar uses pinned `alpine/git:2.56.1` instead of `latest`.
- Regression test `TestReleaseWorkflowPinsActionsAndDisablesCredentialPersistence` enforces action SHA pinning, non-persisted checkout credentials and no `alpine/git:latest`. `podman build -t mobiki:e2e-smoke .` succeeded; compose config validation runs in E2E.

## 6. Findings and remediation

Severity uses High/Critical = release-blocking, Medium = significant security/availability/secret risk, Low = hardening/defense-in-depth.

| ID | Severity | Location | Evidence / test | Remediation |
|---|---|---|---|---|
| **F-01** | **High** (dependency) | Go standard library via local Go 1.27.4; `go.mod`, `Dockerfile`, `.github/workflows/release.yml` | `GOTOOLCHAIN=local govulncheck ./...`: 6 advisories (`GO-2026-7037`, `7038`, `7039`, `7049`, `7051`, `7052`) in `net/http`, `mime/multipart`, `encoding/json`; fixed in 1.27.5. `GOTOOLCHAIN=go1.27.5 govulncheck`: no vulnerabilities. | Pin `toolchain go1.27.5` in `go.mod`, `golang:1.27.5-alpine`, workflow Go `1.27.5`; documented local upgrade requirement. |
| **F-02** | **Medium** | `web/server.go` (`withCSRF`/multipart CSRF fallback) | Multipart temp files created by `ParseMultipartForm` (form-field CSRF fallback) were not removed when handler returned early or token verification failed; repeated requests could consume temp-dir disk space (anonymous 2 MiB body; authenticated up to upload body limit). Regression: `TestCSRFMultipartFormTempFilesAreCleanedUp`. | Deferred `r.MultipartForm.RemoveAll()` in CSRF middleware on every outcome and in upload handler; temp files verified absent on missing-file/invalid-token paths. |
| **F-03** | **Medium** | `internal/auth/service.go` | WebAuthn registration/login selected `VerificationPreferred`; clone warnings not rejected. Tests `TestBeginRegistrationOptions`, `TestBeginDiscoverableLoginOptions`, `TestValidateAssertedCredentialRejectsCloneWarning`. | Require user verification for registration and discoverable login; reject `Authenticator.CloneWarning` before persisting credential; counters/flags atomically updated. |
| **F-04** | **Medium** | `internal/auth/csrf.go`, `web/server.go` | Unauthenticated multipart POST to `/api/assets` could reach `ParseMultipartForm` with 32 MiB memory before auth/CSRF rejection. Regression: `TestAnonymousLargeMultipartUploadRejectedBeforeParsing`, `TestVideoUploadViaCsrfFormField`. | Bound form-field parsing memory to 1 MiB; reject anonymous `/api/assets` without header CSRF before parsing; temporary cleanup as F-02. |
| **F-05** | **Low/Medium** | `web/handlers_api.go` (`handleAPIUploadAsset`) | Streaming multipart loop had no part-count bound; a valid session could send many tiny field parts in a large upload. Regression: `TestUploadRejectsTooManyMultipartParts`. | Cap at 32 parts (400 `invalid_upload`) before reading the file; boundary request with metadata fields still accepted. |
| **F-06** | **Medium** | `web/handlers_api.go` (`handleAsset`), `web/embed.go`, `web/server.go` | Dynamic HTML/JSON could be cached with CSRF/lock/draft data (`Cache-Control` absent); assets inherited app CSP when opened directly. Regression: `TestDynamicResponsesUseNoStoreAndAssetsAreSandboxed`, `TestAssetFilenameAndPolyglotSecurityHeaders`. | Add `Cache-Control: no-store` for rendered HTML and default JSON; asset responses use `Content-Security-Policy: default-src 'none'; sandbox` plus validated type/`nosniff`/safe disposition. |
| **F-07** | **Medium** | `web/editor/mermaid-logic.js` (+ rebuilt bundle) | Mermaid SVG sanitizer only checked `url()` and scheme prefixes; CSS `image-set()`/`image()`/`cross-fade()` and SVG presentation attributes such as `filter="url(https://…)"` could reference external resources; `file:` missing. Regression: `mermaid.test.mjs` additions, `TestRenderMermaidEscapesXSSSource`, `TestMermaidPageRenderFallbackEscapeAndCSP`. | Added allowed-local-fragment checks for presentation `url(...)`, rejected CSS image functions and escaped URLs/backslashes, added `file:`; strict Mermaid config unchanged; rebuilt `mermaid.bundle.js`. |
| **F-08** | **Medium** | `web/server.go` (`safeNext`) | `next` redirect allowed percent-encoded backslash/slashes and whitespace/control variants after decoding; potential open-redirect/protocol-relative confusion. Regression: `TestSafeNextOpenRedirectHardening`. | Reject whitespace/control/backslash, decode once and reject encoded `//`, backslashes, controls, schemes/hosts or non-local paths. |
| **F-09** | **Medium** | `internal/config/config.go`, `internal/auth`, `internal/storage`, `internal/seed`, `internal/wiki/indexes.go`, `internal/assets/jobs.go` | Symlinked data subdirectories/`authors`/`drafts`/`upload-jobs`/`.gitignore`/job/staging/claim files could redirect writes outside `data_dir`; drafts/authors/jobs used `0755` dirs and broader file modes. Tests listed in section 4/A01 + `TestDraftStorePrivatePermissions`, `TestInitDataDirPrivatePermissions`, `TestUploadJobRejectsSymlinkedJobAndStagingFiles`, `TestNewJobManagerRejectsSymlinkedRoots`, `TestNewServiceRejectsSymlinkedAuthorsDirAndUsesPrivateDir`. | Symlink checks and `SafeJoin` on directory/file creation and access; private `0700` dirs (`drafts`, `authors`, `upload-jobs`, `staging`) and `0600` files (drafts/authors/jobs); index cache path validation; seed safe exclusive create. |
| **F-10** | **Low** | `web/handlers_api.go`, `internal/wiki/locks.go` | `/api/heartbeat` validated only lock token, not session author; another signed-in author with a leaked token could probe lock expiry. Regression: `TestHeartbeatIsBoundToLockOwner`. | `HeartbeatForAuthor` requires session author match; web handler passes authenticated author. |
| **F-11** | **Low** | `internal/fsutil/fsutil.go`, `web/editor/markdown.js` | Route/reserved-segment validator mismatch (`create`, `diff`) between Go and editor JS could allow ambiguous paths. Regression: `TestReservedActionSegmentsRejectedByCreateForm`, `og-reserved.test.mjs`. | Reserve `create` everywhere; reserve `diff` except as final legacy page segment; align JS validator and tests. |
| **F-12** | **Medium** | `scripts/git-backup.sh`, `scripts/backup-restic.sh`, `examples/fly.io/entrypoint.sh`, `examples/fly.io/git-ctl.sh` | Credential-bearing HTTP(S) remote URLs could be echoed by git; unquoted paths in `GIT_SSH_COMMAND`; option-like restic targets; weak restic password file perms only warned; control chars/newline/log injection in env values; repository URL userinfo printed in log. Tests `TestGitBackupRejectsCredentialURLAndShellInjection`, `TestBackupResticQuotesPathsAndProtectsPasswordFile`. | Reject embedded userinfo/control chars; case-insensitive scheme check; single-quote escape; absolute targets; private password mode required; redact repository userinfo in logs. |
| **F-13** | **Low** | `web/handlers_api.go`, `web/handlers_pages.go`, `web/handlers_mcp.go`, `web/server.go` | Missing safe security-event logs for failed auth/registration, rate-limit blocks and MCP token create/revoke (no secrets); S3 error redaction already present. Tests: `TestS3BackendErrorsAndSecretRedaction`, E2E `secrets-not-in-server-log`. | Added logs containing method/path or author/token IDs only; rate-limit warning; redacted S3 secrets; no query strings/tokens/cookies logged. |
| **F-14** | **Low** | `.github/workflows/release.yml`, `docker-compose.git-backup.yml`, `.dockerignore` | Actions used mutable major tags and checkout persisted credentials; `alpine/git:latest` was mutable; local E2E screenshots could enter Docker build context. Regression: `TestReleaseWorkflowPinsActionsAndDisablesCredentialPersistence`. | Pin all actions to full SHAs, `persist-credentials: false`, pin `alpine/git:2.56.1`, ignore `prod`/`docs/e2e` in Docker context. |
| **F-15** | **Low** | `internal/assets/assets.go` (`loadMetaBackend`) | S3 `asset.json` reads had no size limit; a tampered/corrupt bucket object could allocate unbounded memory. Regression: `TestStoreS3MetadataSizeLimit`. | Limit metadata reads to 1 MiB and return `ErrCorrupt` beyond limit. |
| **F-16** | **Low** | `internal/assets/s3.go` | S3 HTTP client had no overall timeout; unresponsive endpoint could pin goroutines. | Configure `http.Client{Timeout: 2 * time.Minute}` for the S3 backend. |
| **F-17** | **Low** | `internal/config/config.go`, `package.json` | Dependency/configuration hygiene: S3 config validation rejects secret-like fields; lockfiles and npm audit verify current dependencies. Tests: `internal/config/*_test.go`, `npm audit`. | `go.mod` direct deps tidied; `katex` override resolved 0.18.10; npm audit clean; S3 secret fields rejected in config. |

## 7. Accepted risks and limitations

- **CSP `style-src 'unsafe-inline'`:** required by Mermaid's inline SVG style elements/attributes. `script-src` remains strictly `'self'`; no `unsafe-inline`, `unsafe-eval`, or remote scripts. If Mermaid is changed to support CSP nonces/hashes, this can be narrowed further.
- **Open registration / shared editing / no roles:** Mobiki 1.0.0 intentionally has public pages, no private pages or role model, open passkey registration (rate-limited per IP), and any signed-in author can edit any page. There is no account recovery; losing all passkeys loses the account. These are product decisions, not access-control bugs.
- **In-memory sessions and locks:** restarting the process logs users out and clears edit locks; single-instance/single-data-directory design. Not suitable for multi-instance deployments without external state.
- **MCP token lifetime and transport:** tokens have no TTL and are revoked manually; plaintext is shown once and cannot be recovered from backups. Treat them as passwords and use HTTPS. MCP endpoint is not separately rate-limited; the 256-bit random secret and constant-time hash check make online guessing infeasible, while authenticated clients are trusted for their own scopes.
- **S3/restic/Git trust:** S3 endpoint/credentials, restic repository, Git remote and Fly secrets are operator configuration. HTTP S3 endpoints are allowed for local/private networks (documented; use TLS across untrusted networks). The server never fetches user-supplied URLs, so DNS rebinding/redirect SSRF via content is not applicable; the AWS SDK may use standard proxy/credential-chain/IMDS behavior under operator control.
- **Local filesystem trust:** symlink checks prevent the application from following planted links during its own operations, but a concurrent local user/process with write access to `data_dir` can still tamper with files (including TOCTOU races) or read data if OS permissions are loosened. Run Mobiki with a dedicated OS user and a private data directory (`0700`/`0600` where appropriate).
- **Container image tags:** `golang:1.27.5-alpine`, `alpine:3.22` and `restic/restic:0.20.0` are version-pinned tags but not digest-pinned; `examples/fly.io/Dockerfile` installs `bash`/`git`/etc. via Alpine repositories at build/runtime, and the Git backup sidecar runs `apk add bash` at startup. Pin digests/packages for fully reproducible production builds if required by your deployment policy. GitHub Actions are commit-SHA pinned.
- **Fly.io root bootstrap:** the wrapper entrypoint starts as root only to chown `/data` and create `0600` secret files under `/run/mobiki/secrets`, then drops to UID/GID 10001 via `su-exec`. Single Machine/volume assumption; do not scale out.
- **Backup verification:** restic repository check and Git push tests use mocks/smoke scripts; a live off-site restore drill and bucket versioning check are deployment responsibilities. Asset deletion/cleanup and HTTP Range requests are not implemented in 1.0.0.
- **Reverse proxy rate limiting:** behind a reverse proxy the limiter keys on the proxy's TCP peer address (intentional anti-spoofing); configure proxy-level limits or separate listener setup if many clients share one IP.
- **`cookie_secure` override:** explicitly disabling Secure cookies is allowed for TLS-terminating proxy setups; ensure external HTTPS and correct `base_url`/HSTS behavior in that topology.

## 8. Regression test map and reproduction

Run from the repository root:

```bash
go test ./...
go vet ./...
GOTOOLCHAIN=go1.27.5 go test -race \
  ./internal/storage/... ./internal/index/... ./internal/auth/... \
  ./internal/wiki/... ./web/...
npm test
npm run build
GOTOOLCHAIN=go1.27.5 npm run test:e2e
GOTOOLCHAIN=go1.27.5 go run golang.org/x/vuln/cmd/govulncheck@latest ./...
npm audit --omit=dev
npm audit
bash -n scripts/git-backup.sh scripts/backup-restic.sh
for f in examples/fly.io/*.sh; do sh -n "$f"; done
podman build -t mobiki:e2e-smoke .
```

Security-focused regression tests (non-exhaustive):

- **Uploads/assets:** `internal/assets/assets_test.go` (allowlist, polyglot, filenames, streaming bounds, size limits), `internal/assets/s3_test.go` (`TestStoreS3MetadataSizeLimit`, redaction, mock S3), `web/asset_security_test.go`, `web/security_audit_test.go` (`TestAssetFilenameAndPolyglotSecurityHeaders`, `TestAnonymousLargeMultipartUploadRejectedBeforeParsing`, `TestUploadRejectsTooManyMultipartParts`, `TestCSRFMultipartFormTempFilesAreCleanedUp`), `web/asset_video_test.go`, E2E `security-xss-upload-path`.
- **XSS/Markdown/Mermaid/OG:** `internal/markdown/markdown_test.go`, `mermaid_test.go`, `video_test.go`, `internal/og/og_test.go`, `web/og_test.go`, `web/seo_test.go`, `web/display_name_test.go`, `web/sections_test.go`, `web/on_this_day_test.go`, `web/contributions_test.go`, `web/diff_test.go`, `web/security_audit_test.go`, `web/mermaid_test.go`, `web/video_embed_test.go`, `web/editor/*.test.mjs` (link/wiki/asset/video/Mermaid sanitizer), E2E `security-xss-upload-path`, `mermaid-lazy-load-and-csp`.
- **Traversal/symlinks/permissions:** `internal/fsutil/fsutil_test.go`, `internal/storage/security_concurrency_test.go`, `internal/storage/permissions_test.go`, `internal/assets/jobs_test.go`, `internal/config/config_test.go`, `internal/auth/service_test.go`, `internal/wiki/indexes_test.go`, `web/security_audit_test.go`, `web/routing_test.go`, `web/og_test.go`, JS `*-reserved.test.mjs`.
- **Auth/CSRF/IDOR/rate limit/MCP:** `internal/auth/*_test.go` (CSRF, cookies, sessions, ceremony, MCP tokens, rate limit, display names), `web/auth_test.go`, `web/mcp_test.go`, `internal/mcp/mcp_test.go`, `web/security_audit_test.go` (heartbeat lock owner), E2E `auth-*`, `rate-limit-auth-api`, `mcp-tokens-tools-scope-revoke`, `secrets-not-in-server-log`.
- **Headers/CSP/cache:** `web/test_helpers_test.go` assertions, `web/video_embed_test.go`, `web/mermaid_test.go`, `web/security_audit_test.go`, E2E header/CSP/PWA checks.
- **Scripts/CI/Docker:** `cmd/mobiki/scripts_security_test.go` (`TestBackupScriptsShellSyntax`, `TestGitBackupRejectsCredentialURLAndShellInjection`, `TestBackupResticQuotesPathsAndProtectsPasswordFile`, `TestReleaseWorkflowPinsActionsAndDisablesCredentialPersistence`), E2E compose/infra step, `podman build`.

## 9. Notes for follow-up issues

- **Documentation/i18n:** README, operational guides, Fly.io instructions, and this report are available in English, Polish, and Spanish; English is the default.
- **UI/i18n:** security labels/messages that are currently English/Polish fixed strings (e.g., form errors) will need catalog entries when UI strings are externalized.
- **Deployment:** before publishing 1.0.0 images, optionally pin base image digests and run a live restore drill against the chosen S3/restic target; verify GHCR visibility and workflow dry-run behavior as documented.
