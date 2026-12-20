# Mobiki 1.0 RC2 — raport E2E (#38)

**Wynik:** PASS — `npm run test:e2e` na świeżym katalogu tymczasowym z `mobiki seed -lang pl`,
mobile viewport **390×844 @2x** (`isMobile`, `hasTouch`), systemowy Chrome przez
`playwright-core` (bez pobierania przeglądarki), uwierzytelnianie przez **CDP virtual
WebAuthn authenticator** (bez produkcyjnego bypassu). Finalny przebieg z
`MOBIKI_E2E_PODMAN_BUILD=1`: **20/20 kroków PASS**, **38 screenshotów**, **0 błędów
aplikacji**, brak zmian w kodzie produkcyjnym.

Pełna macierz #12–#43 znajduje się w [`report.json`](report.json). Screenshoty są w
`docs/e2e/1.0-rc2/`.

## Uruchomienie i walidacja

| Komenda | Wynik |
|---|---|
| `npm run test:e2e` (finalnie `MOBIKI_E2E_PODMAN_BUILD=1`) | PASS — 20/20 kroków, 38 screenshotów |
| `go test ./...` | PASS |
| `go test -race ./internal/storage/... ./internal/index/... ./internal/auth/... ./internal/wiki/... ./web/...` | PASS |
| `go vet ./...` | PASS |
| `npm test` | PASS — 97 testów Node |
| `npm run build` | PASS — bundle bez zmian |
| `podman build -t mobiki:e2e-smoke .` | PASS |
| `podman compose config` (`docker-compose.yml`, `docker-compose.backup.yml`, git profile) | PASS |
| `bash -n scripts/*.sh examples/fly.io/*.sh` + `--help`/`help` | PASS |
| `mobiki seed -dry-run`, `seed -lang pl`, idempotentny rerun, `worker assets --once` | PASS |

## Zakres E2E

- **Auth/passkeys:** `/login`, `/register`, etykieta „Imię i nazwisko”, walidacja,
  rejestracja „Mateusz Worotyński”, logout, discoverable login z `next`, dodanie
  kolejnego passkey i logowanie nowym kluczem, duplikat nazwy → `#2`, ochrona
  `/create`/`/edit`, CSRF (brak/zły token; 403), brak sesji (401), rate limit 429.
- **Edytor:** toolbar 18 ikonowych przycisków SVG z aria, H1–H3, bold/italic, listy,
  cytat (Enter na końcu → akapit po cytacie), blok kodu z językiem, divider, link
  zewnętrzny z ikoną CSS, wiki-link, upload PNG/PDF/WebM, dialog wideo (Embed/URL:
  YouTube + Vimeo iframe; Upload video), Mermaid, undo/redo, autosave + odtworzenie
  draftu po reloadzie, publish, blokada 423 drugiego autora, czysty `page.md` i
  `page.json` z block IDs.
- **Historia/diff/restore:** v1 → v2 → diff z dodanymi/usuniętymi liniami → restore v1
  tworzy v3 bez utraty historii; `page.md` bez `<!-- block:`.
- **Display name:** walidacja, `Bolec Testowy (Mateusz Worotyński)`, inicjały `BT`,
  autor na stronie/historii, publiczny profil bez kontrolek self.
- **MCP:** tokeny z profilu (search+edit, search-only), jednorazowy token + config
  `base_url/mcp` + Bearer (screenshoty z zamaskowanym tokenem), brak tokenu po
  odświeżeniu, `initialize` (value over volume/style), `tools/list` (5 narzędzi),
  `create_page`/`get_page`/`search_page`/`index`/`edit_page`, konflikt rewizji,
  scope enforcement, revoke w UI → 401, brak tokenu w logu serwera.
- **Strony:** `/warunki`, `/jak-korzystac`, `/`, `/index`, `/recent`, `/random`,
  `/search?q=`, `/on-this-day` (empty + historyczna rewizja w temp), `/contributions`,
  404 „Create this page”, 400 zła ścieżka/traversal, 500 uszkodzona strona,
  auto-indeksy `/wiadomosci`, `/lokale`, `/lokale/knajpy`, breadcrumbs, `/healthz`.
- **SEO/OG/favicon/PWA:** meta/canonical/OG/Twitter, `/og/...svg` + podgląd
  `34-og-image.png`, skonfigurowany favicon + `/favicon.ico`, manifest, service
  worker (cache tylko statyków, bez HTML/API/draftów), lazy Mermaid bez requestów na
  stronach bez diagramu, brak błędów CSP.
- **Bezpieczeństwo:** XSS w tytule/treści escapowany i niewykonywany, złośliwy Mermaid
  bez JS/wstrzyknięć, odrzucenie HTML/SVG/ukrytego HTML w PNG/JS (415) i za dużego
  pliku (413), path traversal 400, brak sekretów w HTML/logach.
- **Infrastruktura/backup/docs:** podman compose config (main/backup/git profile),
  podman build, skrypty `bash -n`, `seed -dry-run`/idempotencja, `worker assets --once`,
  statyczna weryfikacja release/Fly/docs.

## Task matrix (skrót)

| Task | Status | Scenariusze E2E | Screenshoty |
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
| #30 MCP tokeny/narzędzia/revoke | PASS | mcp-tokens-tools-scope-revoke, secrets-not-in-server-log | 16-mcp-token-generated-masked.jpg, 17-profile-mcp-active.jpg, 18-profile-mcp-revoked.jpg |
| #31 MIT/README/atrybucja | PASS | public-home…, public-discovery…, infra… | 19-home.jpg, 27-contributions.jpg |
| #32 On this day | PASS | public-discovery-pages | 25-on-this-day-empty.png, 26-on-this-day-history.png |
| #33 release/GHCR | N/A | infra… (static) | — |
| #34 Fly.io example (smoke) | PASS | infra… | — |
| #35 Display Name 30 dni | PASS | display-name…, public-author-profiles, editor…, public-home… | 15-profile.jpg, 33-author-public.jpg, 10-page-published.jpg |
| #36 seed pl/en | PASS | infra…, public-seed-pages | 20-warunki.jpg, 21-jak-korzystac.jpg |
| #37 Mermaid | PASS | editor…, mermaid-lazy-load-and-csp, history… | 11-mermaid-rendered.png, 35-mermaid-malicious-safe.png, 10-page-published.jpg |
| #38 E2E + raporty | PASS | wszystkie 20 kroków | wszystkie 38 |
| #39 OWASP audyt | N/A | security-xss-upload-path i in. (bazowo) | 36-xss-safe.png, 35-mermaid-malicious-safe.png |
| #40 i18n docs/seed | N/A | public-seed-pages (pl) | 20-warunki.jpg, 21-jak-korzystac.jpg |
| #41 i18n aplikacji | N/A | auth-register…, display-name… | 01-login.png, 15-profile.jpg |
| #42 S3 + async worker | PASS | editor…, security…, infra… | 10-page-published.jpg |
| #43 Contributions | PASS | public-discovery-pages | 27-contributions.jpg |

## Znalezione/naprawione błędy

Brak błędów aplikacji w objętym zakresie — **0 zmian w kodzie produkcyjnym**.
Wszystkie problemy podczas pracy dotyczyły wyłącznie harnessu (selektory, timing,
oczekiwane logi konsoli dla celowo odrzucanych HTTP 400/401/403/404/405/413/415/423/429/500)
i zostały rozwiązane w `e2e/run.mjs` bez osłabiania asercji bezpieczeństwa.

## Ograniczenia

- 30-dniowe ukrycie starego display name, heartbeat 60 s, wygasanie blokady i
  równoległe konflikty draftów — pokryte testami jednostkowymi/race, nie czekane w E2E.
- S3/Garage/R2/B2 — brak żywego endpointu w E2E; pokryte testami jednostkowymi i
  dokumentacją. E2E sprawdza filesystem + prawdziwy asynchroniczny worker (`processed=1`).
- Restic backup/restore i Git push — smoke/static (`bash -n`, `help`, compose config),
  bez zewnętrznego repozytorium/poświadczeń.
- GHCR/release workflow i Fly deploy — bez konta i bez tworzenia tagu; statyczna
  weryfikacja plików + lokalny `podman build`.
- Komentarze w issues #12–#43 nie były publikowane przez subagenta; #38 pozostaje
  otwarte. Macierz w `report.json` jest gotowa do wykorzystania w komentarzach po pushu.

## Uwagi dla #39 / #40 / #41

- **#39:** bazowy zestaw kontroli bezpieczeństwa jest już w E2E; można go rozszerzyć
  o zależności/nagłówki i pełny OWASP. W sprawdzonym zakresie brak podatności.
- **#40:** seed:pl pokryty E2E; seed:en tylko testami jednostkowymi. Po zmianie
  domyślnego języka/seed:es zaktualizować asercje tekstowe dla `/warunki`, `/jak-korzystac`.
- **#41:** UI ma stałe etykiety (np. polskie „Imię i nazwisko”, angielskie nagłówki),
  które E2E asertuje; po dodaniu `config.lang` i katalogów YAML trzeba sparametryzować
  testy E2E (np. ustawić `lang=pl`/`en`) i zaktualizować asercje.
