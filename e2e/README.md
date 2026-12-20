# Mobiki E2E (1.0.0)

The end-to-end suite exercises the whole Mobiki UI in a mobile browser viewport
(390×844, deviceScaleFactor 2, mobile + touch) against a **fresh temporary
environment** seeded with `mobiki seed -lang pl`. It never reads or writes the
repository `data/` directory or user `config.json`.

## Requirements

- Node.js 20+ (CI/local uses Node 24)
- Go 1.26+
- A system Chrome or Chromium binary. The runner checks `CHROME_PATH` first and
  then common macOS/Linux paths (`/Applications/Google Chrome.app/Contents/MacOS/Google Chrome`,
  `/opt/homebrew/bin/chromium`, `/usr/bin/chromium`, `/usr/bin/google-chrome`, …).
- Optional: `podman` (`podman compose config` is checked when available; set
  `MOBIKI_E2E_PODMAN_BUILD=1` to also run `podman build`).
- Optional tools used only to regenerate committed fixtures: `ffmpeg`.

`playwright-core` is a devDependency only. No browser is downloaded: the suite
launches the system Chrome/Chromium in headless mode.

## Run

```sh
npm install
npm run test:e2e        # or: npm run e2e / task e2e
```

Useful environment variables:

- `CHROME_PATH=/path/to/chrome` — explicit browser executable
- `MOBIKI_E2E_KEEP=1` — keep the temporary data directory and server log for debugging
- `MOBIKI_E2E_PODMAN_BUILD=1` — run `podman build -t mobiki:e2e-smoke .` at the end

The runner logs every step, writes `last-run.json` next to the screenshots and
updates screenshots and `last-run.json` in `docs/e2e/1.0.0/` (committed to the
repository so contributors can review the evaluated mobile UI). The runner
exits non-zero on the first failure.

## What is created at runtime

All state lives under a new `mkdtemp` directory:

- `mobiki` binary built with `go build -o <tmp>/mobiki ./cmd/mobiki`
- `config.json` with `base_url=http://localhost:<free-port>`,
  `listen_addr=127.0.0.1:<port>`, `data_dir=<tmp>/data`, configured `sections`
  (`wiadomosci`, `lokale`, `spotted`), a 1 MiB asset limit to exercise the 413
  path, and the configured favicon `/static/icons/icon-512.png`
- `data/` seeded by `mobiki seed -config <tmp>/config.json -lang pl`
  after verifying `-dry-run` writes nothing
- the server subshell log, stopped at the end

## Authentication

Authentication uses a **CDP virtual WebAuthn authenticator**
(`WebAuthn.enable` + `WebAuthn.addVirtualAuthenticator` with `ctap2`,
`internal`, resident key and user verification). Registration, discoverable
sign-in, adding another passkey and the duplicate-name `#2` suffix all run
against the real WebAuthn endpoints; there is no insecure runtime bypass or
test-session seeding in the production binary.

To test adding a second passkey, the runner clears only the virtual
authenticator's local credentials before `Add passkey` (the server keeps the
old credential), then logs out and logs in with the newly created credential.

## Coverage overview

- Auth: `/login`, `/register`, full-name validation, registration, logout,
  discoverable login, add passkey, duplicate `#2` suffix, session protection
  for `/create` and `/edit`, CSRF rejection, rate limit (last step).
- Editor: toolbar icons/aria (27 buttons, incl. 9 table commands; single
  scrollable row with arrow controls), H1–H3, bold/italic, lists,
  blockquote Enter behavior, code block + language, divider, external link
  (CSS icon), wiki link, image/PDF/video uploads, video dialog (YouTube/Vimeo
  embeds + local WebM), Mermaid source, GFM table insert/fill/add-delete rows
  and columns/column alignment, undo/redo, autosave + draft reload, publish,
  edit lock 423, v2 edit, history, revision, diff, restore v1 → v3, clean
  `page.md` (including table Markdown) without block markers and block IDs in
  `page.json` (including `table`).
- Display name: validation, change to `Kowal Testowy`, transitional
  `Kowal Testowy (Jan Kowalski)` rendering, `KT` initials, public profile
  without self controls.
- MCP: profile UI token generation (search+edit and search-only), one-time
  token/config snippet, masked screenshots, reload hides token, JSON-RPC
  `initialize`/`tools/list`/`tools/call`, `create_page`, `get_page`,
  `search_page`, `index`, `edit_page`, revision conflict, scope enforcement,
  UI revoke and 401 after revoke, no token in server log.
- Public pages: seed `/warunki` and `/jak-korzystac`, home (sections, recent,
  header/footer/nav, no main forms), index, recent, random, search, on-this-day
  empty + historical fixture, contributions, 404 “Create this page”, 400
  invalid/traversal path, 500 corrupt page, auto-index `/wiadomosci`,
  `/lokale`, `/lokale/knajpy`, breadcrumbs, `/healthz`.
- SEO/OG/favicon/PWA: meta/canonical/OG/Twitter on page/home, noindex and no OG
  on system screens, `/og/...svg` headers/content + rendered `34-og-image.png`,
  configured favicon + `/favicon.ico`, manifest, service worker registration and
  cache content verification.
- Security: stored XSS in title/content escaped and not executed, unsafe
  `javascript:` link rejected on publish, malicious Mermaid (HTML labels and
  `click ... javascript:`) does not execute or inject elements, HTML/SVG/disguised
  PNG/JS uploads return 415, oversized upload returns 413, Mermaid lazy-load/CSP
  without console errors.
- i18n: default config without `lang` renders English UI + default English seed
  (`terms`, `how-to-use`); `lang=es` with `seed:es` renders Spanish UI and
  `terminos`/`como-usar`; unknown `lang` is rejected by config validation.
- Infrastructure smoke: idempotent seed rerun/dry-run, `worker assets --once`,
  `bash -n` on backup/Fly scripts, `podman compose config`, documentation
  presence checks and optional `podman build`.

Unit/integration tests still cover timing-dependent aspects not waited for in
this mobile suite (30-day display-name retention, heartbeat interval/expiry,
concurrent draft conflicts, some config/SEO manual-mode permutations, S3/Garage).

## Fixtures

`e2e/fixtures/` contains small committed fixtures:

- `test.png` (128×128 PNG)
- `video.webm` (~8.5 KB one-second WebM generated with ffmpeg)
- `attachment.pdf` (minimal one-page PDF)
