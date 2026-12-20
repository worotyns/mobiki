# Mobiki 1.0.0 — finalny raport E2E (issue #38 / #44)

**Wynik:** PASS — `MOBIKI_E2E_PODMAN_BUILD=1 npm run test:e2e` na świeżym katalogu
tymczasowym z `mobiki seed -lang pl`, mobilny viewport **390×844 @2x**
(`isMobile`, `hasTouch`), systemowy Chrome przez `playwright-core` (bez pobierania
przeglądarki), uwierzytelnianie przez **CDP virtual WebAuthn authenticator**
(bez produkcyjnego bypassu i bez testowego seedowania sesji). Finalny przebieg:
**21/21 kroków PASS**, **41 screenshotów** w `docs/e2e/1.0.0/`, **0 błędów
aplikacji**, **0 zmian w kodzie produkcyjnym** wymuszonych przez E2E.

Pełna macierz zadań (#12–#46) i wyniki komend są w [`report.json`](report.json).
Ocena zgodności z `concept.md` (sekcje 22–23) jest w
[`CONCEPT_COMPLIANCE.md`](CONCEPT_COMPLIANCE.md).

## Walidacja końcowa

| Komenda | Wynik |
|---|---|
| `MOBIKI_E2E_PODMAN_BUILD=1 npm run test:e2e` | PASS — 21/21 kroków, 41 screenshotów, `podman build` w przebiegu |
| `go test ./...` | PASS — wszystkie pakiety, w tym `internal/i18n`, `internal/markdown/table_test.go`, `internal/seed`, `web/i18n_test.go`, `web/docs_i18n_test.go` |
| `go test -race ./internal/storage/... ./internal/index/... ./internal/auth/... ./internal/wiki/... ./web/...` | PASS |
| `go vet ./...` | PASS |
| `npm test` | PASS — 110 testów Node |
| `npm run build` | PASS — `editor.bundle.js` (Tiptap table) i `mermaid.bundle.js` |
| `podman build -t mobiki:e2e-smoke .` | PASS |
| `podman compose config` (`docker-compose.yml`, backup, git profile) | PASS |
| `bash -n scripts/*.sh examples/fly.io/*.sh` + `help`/`--help` | PASS |
| `govulncheck` na Go 1.27.5 / `npm audit` | 0 podatności (raport bezpieczeństwa) |

## Zakres E2E (21 kroków)

- **Auth/passkeys:** `/login`, `/register`, polska etykieta „Imię i nazwisko”,
  walidacja, rejestracja „Jan Kowalski”, logout, discoverable login z `next`,
  dodanie kolejnego passkey i logowanie nowym kluczem, duplikat nazwy → `#2`,
  ochrona `/create`/`/edit`, CSRF (brak/zły token → 403), brak sesji (401),
  rate limit 429.
- **Edytor (27 przycisków, 7 grup):** toolbar jednoliniowy z ikonami SVG,
  `aria-label`/`title` z i18n, poziomym scrollem i strzałkami prev/next; H1–H3,
  bold/italic, listy, cytat (Enter na końcu → akapit), blok kodu z wyborem
  języka, divider, link zewnętrzny z ikoną CSS, wiki-link, upload PNG/PDF/WebM
  (asynchroniczny worker), dialog wideo (YouTube/Vimeo), Mermaid, **tabela GFM
  3×3** (wypełnianie komórek, dodawanie/usuwanie wiersza i kolumny, wyrównanie
  kolumny do prawej, wrapper `.tableWrapper` w edytorze), undo/redo, autosave,
  odtworzenie draftu po reloadzie, publish, blokada 423 drugiego autora, czysty
  `page.md` z tabelą i `page.json` z metadanymi bloku `table`.
- **Historia/diff/restore:** v1 → v2 → diff z dodanymi/usuniętymi liniami →
  restore v1 tworzy v3 bez utraty historii; brak markerów `<!-- block:` w clean
  Markdown.
- **Display name:** walidacja, `Kowal Testowy (Jan Kowalski)`, inicjały `KT`,
  autor na stronie/historii, publiczny profil bez kontrolek self.
- **MCP:** tokeny z profilu (search+edit, search-only), jednorazowy token +
  config `base_url/mcp` + Bearer, brak tokenu po odświeżeniu, `initialize`
  (value over volume + styl autora), `tools/list` (5 narzędzi),
  `create_page`/`get_page`/`search_page`/`index`/`edit_page`, konflikt rewizji,
  scope enforcement, revoke w UI → 401, brak tokenu w logu serwera.
- **Strony:** `/warunki`, `/jak-korzystac`, `/`, `/index`, `/recent`, `/random`,
  `/search?q=`, `/on-this-day` (empty + historyczna rewizja), `/contributions` → 404 (przeniesione do repo `CONTRIBUTIONS.md`),
  404, 400 zła ścieżka/traversal, 500 uszkodzona strona, auto-indeksy
  `/wiadomosci`, `/lokale`, `/lokale/knajpy`, breadcrumbs, `/healthz`.
- **i18n (EN/PL/ES + fallback):** główny serwer `lang=pl`; osobne świeże serwery
  dla config bez `lang` (domyślny EN, `<html lang="en">`, `Recently changed`,
  domyślny seed `terms`/`how-to-use`) oraz `lang=es` + `seed:es` (hiszpański UI,
  `Iniciar sesión`, `Cambios recientes`, `terminos`/`como-usar`, tytuły
  „Términos y normas”/„Cómo usar la wiki”); nieznany `lang: "xx"` odrzucony
  walidacją. Screenshoty: `37-i18n-en-home.png`, `38-i18n-es-home.png`,
  `39-i18n-es-terminos.png`.
- **SEO/OG/favicon/PWA:** meta/canonical/OG/Twitter, `/og/...svg` + podgląd
  `34-og-image.png`, skonfigurowany favicon + `/favicon.ico`, manifest, service
  worker (cache tylko statyków, network-first + `mobiki-static-v3`, bez HTML/API/draftów), lazy Mermaid bez
  requestów na stronach bez diagramu, brak błędów CSP.
- **Bezpieczeństwo:** XSS w tytule/treści escapowany i niewykonywany, złośliwy
  Mermaid bez JS/wstrzyknięć, odrzucenie HTML/SVG/ukrytego HTML w PNG/JS (415)
  i za dużego pliku (413), path traversal 400, brak sekretów w HTML/logach.
- **Infrastruktura/backup/docs:** podman compose config (main/backup/git
  profile), podman build, skrypty `bash -n`, `seed -dry-run`/idempotencja,
  `worker assets --once`, statyczna weryfikacja release/Fly/docs oraz obecności
  dokumentacji `docs/en/*` i `docs/e2e/1.0.0/`.

## Tabela wyników zadań (skrót)

Pełna tabela z dowodami i testami jednostkowymi jest w `report.json`.

| Task | Status | Kluczowe scenariusze | Screenshoty |
|---|---|---|---|
| #12 ikonowy toolbar | PASS | editor-create-rich-page | 06-editor-toolbar.png |
| #13 czysty page.md + page.json | PASS | editor-create-rich-page, history-diff-restore | 10-page-published.jpg, 12-history.png |
| #14 block_ids JS/API | PASS | editor-create-rich-page, history-diff-restore | 08-editor-saved.png, 09-editor-draft-restored.png |
| #15 diff rewizji | PASS | history-diff-restore | 12-history.png, 13-revision.png, 14-diff.png |
| #16 home + 404 | PASS | public-home-navigation-footer, public-discovery-pages | 19-home.jpg, 28-not-found.png |
| #17 cytat Enter | PASS | editor-create-rich-page | 10-page-published.jpg |
| #18 wideo embed/upload | PASS | editor-create-rich-page | 07-editor-video-dialog.png, 10-page-published.jpg |
| #19 ikona external-link | PASS | editor-create-rich-page | 10-page-published.jpg, 06-editor-toolbar.png |
| #20 sekcje/auto-indeksy/breadcrumbs | PASS | public-sections-breadcrumbs, public-home-navigation-footer, public-discovery-pages | 19-home.jpg, 29…32 |
| #21 header/footer/Sign out | PASS | auth-csrf…, display-name…, public-home… | 19-home.jpg, 15-profile.jpg |
| #22 pełna nazwa + #N | PASS | auth-register…, auth-discoverable… | 02-register.png, 03-register-validation.png, 04-author-duplicate-suffix.png |
| #23 epik self-hosting/SEO/backup | PASS | seo-og-favicon, infra… | 34-og-image.png |
| #24 favicon config | PASS | seo-og-favicon | 01-login.png |
| #25 SEO auto/manual | PASS | seo-og-favicon | 19-home.jpg |
| #26 OG SVG/meta | PASS | seo-og-favicon | 34-og-image.png |
| #27 Dockerfile/compose | PASS | infra… | — |
| #28 backup restic (smoke) | PASS | infra… | — |
| #29 backup Git (smoke) | PASS | infra… | — |
| #30 MCP tokeny/narzędzia/revoke | PASS | mcp-tokens-tools-scope-revoke, secrets-not-in-server-log | 16…18 |
| #31 MIT/README/atrybucja | PASS | public-home…, public-discovery…, infra… | 19-home.jpg |
| #32 On this day | PASS | public-discovery-pages | 25-on-this-day-empty.png, 26-on-this-day-history.png |
| #33 release/GHCR | N/A | infra… (statycznie; bez tagu/release) | — |
| #34 Fly.io example (smoke) | PASS | infra… | — |
| #35 Display Name 30 dni | PASS | display-name…, public-author-profiles, editor… | 15-profile.jpg, 33-author-public.jpg |
| #36 seed EN/PL/ES | PASS | public-seed-pages, i18n-languages-seeds-and-fallback | 20, 21, 37, 38, 39 |
| #37 Mermaid | PASS | editor…, mermaid-lazy-load-and-csp, history… | 11-mermaid-rendered.png, 35-mermaid-malicious-safe.png |
| #38 E2E + raporty | PASS | wszystkie 21 kroków | wszystkie 41 |
| #39 OWASP audyt | PASS | security-xss-upload-path, rate-limit…, mermaid… | 35, 36 |
| #40 i18n docs/seed | PASS | public-seed-pages, i18n-languages-seeds-and-fallback | 20, 21, 37, 38, 39 |
| #41 i18n UI | PASS | i18n…, editor…, auth… | 01, 06, 15, 37, 38, 39 |
| #42 S3 + async worker | PASS | editor…, security…, infra… | 10-page-published.jpg |
| #43 Contributions → CONTRIBUTIONS.md (EN, poza wiki) | PASS | public-home-navigation-footer, public-discovery-pages | 19-home.jpg |
| #44 finalne E2E + compliance | PASS | wszystkie 21 kroków | wszystkie 41 |
| #45 UI polish (checkboxy/toolbar) | PASS | editor-create-rich-page | 06-editor-toolbar.png |
| #46 tabele GFM (Markdown/edytor) | PASS | editor-create-rich-page | 11b-table-rendered.png |

## Zmiany po przeglądzie użytkownika

- Statyczne assety mają dynamiczny `?v=<12-hex content hash>` (`assetURL` liczony z embedded plików) — bez ręcznego bumpowania daty wersji.
- Service worker działa network-first dla statyków (`mobiki-static-v3`) i nie serwuje wiecznie starego CSS.
- Strona `/contributions` została przeniesiona poza wiki do `CONTRIBUTIONS.md` (English only) i podlinkowana z footera; `/contributions` zwraca 404.
- Home nie powtarza już nagłówka z nazwą wiki i tagline (są tylko w SEO/OG/brandzie).

## Ograniczenia i świadome odstępstwa

- Użyto **tabel GFM** (#46) jako świadomego rozszerzenia ponad pierwotny MVP —
  konkretna potrzeba zgłoszona przez użytkownika; nie narusza filozofii
  filesystem-first (czysty Markdown + stabilne block ID).
- S3-compatible storage (AWS S3/R2/B2/Garage) oraz restic/Git backup są
  opcjonalne i nie mają żywego testu w E2E (brak endpointu/repozytorium w
  środowisku); pokryte testami jednostkowymi, `bash -n`, `help` i `compose config`.
- Brak tagu/release/GHCR i deployu Fly (brak konta i wyraźnego polecenia);
  zweryfikowano `podman build`, workflow i przykłady statycznie.
- Brak pełnego offline (PWA cache tylko statyków), prywatnych stron/ról,
  współbieżnej edycji/WebSocketów/CRDT, komentarzy/lajków i pluginów — zgodnie
  z `concept.md` (poza MVP).
- Testy 30-dniowego ukrywania nazwy, długich TTL blokad i heartbeatów pozostały
  w testach jednostkowych/race, nie są czekane w E2E.
