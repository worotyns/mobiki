# Ocena zgodności Mobiki 1.0.0 z `concept.md`

**Wersja oceniana:** Mobiki 1.0.0 (MVP + świadome rozszerzenia: opcjonalny S3 i
tabele GFM). **Data:** 2026-12-20. **Werdykt:** **zgodne z `concept.md`; gotowe
do publikacji 1.0.0** (z ograniczeniami wymienionymi poniżej).

Zakres oceny: `concept.md` sekcje 2–24, w szczególności filozofia produktu,
architektura, model danych, strony, edytor, drafty/publikacja, authorzy,
indeksy, assety, backup, PWA/mobile, UI, URL-e, bezpieczeństwo, konfiguracja,
checklista MVP (sekcja 22) i wymagane testy (sekcja 23).

## 1. Zgodność z założeniami architektonicznymi

| Obszar `concept.md` | Stan 1.0.0 | Dowód / uwagi |
|---|---|---|
| Filozofia: lekkie, self-hosted, filesystem-first, jeden proces, jeden katalog danych | ✅ | Go single binary, `data/pages/.../page.md` + `page.json`, brak SQLite/SPA/mikrousług; E2E na świeżym katalogu tymczasowym. |
| Brak funkcji domenowych w core | ✅ | Strony/sekcje są generyczne; seed `warunki`/`terms`/`terminos` to zwykłe strony; brak pojęć dziedzinowych w kodzie. |
| HTML renderowany serwerowo + Alpine.js; Tiptap tylko w edytorze | ✅ | `html/template`, Alpine CSP build; `editor.bundle.js` ładowany tylko na `/edit`; E2E sprawdza brak Mermaid na stronach bez diagramu. |
| Markdown + JSON, round-trip bez utraty danych | ✅ | `internal/markdown` + `web/editor/markdown.js` + wspólny fixture `roundtrip.json` (z tabelami); czysty `page.md` bez markerów bloków, ID/autorstwo w `page.json`. |
| Stabilne ID bloków i autorstwo | ✅ | `block-*`/`block-ext-*` w `page.json`, hydrate legacy `<!-- block: -->`; E2E sprawdza `page.json` także dla bloku `table`. |
| Atomowa publikacja i niezmienne rewizje | ✅ | staging/fsync/rename, `current.json` atomowo, locki i wersje; testy storage/wiki + E2E historia/diff/restore. |
| Odbudowa indeksów z plików | ✅ | In-memory search/backlinks/statystyki; `/api/reindex` i restart; test `TestReindex...` i E2E. |
| Edycja: blokady, autosave, jawny publish | ✅ | Lock w pamięci z tokenem/hash, TTL, heartbeat; draft debounce; publikacja jawna; E2E 423 dla drugiego autora. |
| Passkeys/WebAuthn, bez haseł | ✅ | Rejestracja/logowanie discoverable/dodawanie passkey; UV required, clone warning odrzucany, sesje rotowane; testy auth + E2E z CDP virtual authenticator. |
| Autorzy: pełne imię i nazwisko, `#N`, zmiana z 30-dniowym okresem | ✅ | Walidacja, sufiksy, `Nowe (Stare)`, statystyki wkładu; testy jednostkowe + E2E. |
| Assety: bezpieczny upload, walidacja, limity, opcjonalny worker/S3 | ✅ | Streaming upload, allowlist MIME/rozszerzeń, `nosniff`, sandbox CSP; async worker prawdziwy w E2E; S3 opcjonalny (testy jednostkowe, bez żywego endpointu). |
| Backup: restic + opcjonalny Git, dokumentacja | ✅ | `scripts/backup-restic.sh`, `scripts/git-backup.sh`, compose backup/git, docs w 3 językach; E2E smoke `bash -n`/help/compose. |
| PWA/mobile-first, responsywność | ✅ | Manifest + service worker cache statyków; viewport 390×844 @2x w E2E; brak poziomego overflow; tabele scrollują w `.table-wrap`. |
| SEO/OG/favicon | ✅ | Auto/manual SEO, kanoniczne URL-e, dynamiczny SVG OG, favicon z configu; testy + E2E. |
| Bezpieczeństwo: XSS, traversal, CSRF, rate limit, nagłówki | ✅ | `docs/en/SECURITY_AUDIT.md` (+ PL/ES), OWASP Top 10, testy regresji Go/JS/E2E; CSP bez inline script/unsafe-eval (świadomy wyjątek `style-src 'unsafe-inline'` dla Mermaid). |
| Konfiguracja i operacje: prosty start, czytelne logi, restart | ✅ | `config.json` walidowany, `Taskfile.yml` (`task run/test/e2e/...`), graceful shutdown, brak sekretów w logach. |
| i18n (wymóg uzupełniający 1.0.0) | ✅ | `config.lang: en|pl|es` (domyślny/fallback EN), 572 klucze YAML ×3, wszystkie szablony/JS/edytor, seed `en` (domyślny)/`pl`/`es`, dokumentacja EN/PL/ES. |

## 2. Checklista MVP (`concept.md` sekcja 22)

### Core — wszystkie pozycje spełnione

- [x] Serwer HTTP w Go
- [x] Renderowanie HTML przez `html/template`
- [x] Minimalny frontend
- [x] Alpine.js
- [x] Responsywny layout
- [x] PWA
- [x] Filesystem storage
- [x] Struktura katalogów stron
- [x] Markdown jako format treści (round-trip testy Go/JS)
- [x] JSON jako format metadanych
- [x] System tworzenia stron (`/create`; `/new` jako alias/przekierowanie)
- [x] System odczytu stron
- [x] System edycji stron
- [x] System publikowania
- [x] Historia rewizji
- [x] Przywracanie rewizji
- [x] Passkeys / WebAuthn
- [x] System autorów
- [x] Blokady edycji
- [x] Autosave draftów
- [x] Wyszukiwanie
- [x] Indeks backlinks
- [x] Lista ostatnio zmienionych stron
- [x] Losowa strona
- [x] Statystyki autorów
- [x] Obsługa assetów
- [x] Bezpieczne renderowanie treści
- [x] Odbudowa indeksów po restarcie

Dodatkowo zrealizowane poza pierwotną checklistą (świadome rozszerzenia):
- [x] `POST /mcp` (MCP Streamable HTTP, tokeny per autor, scope `search`/`edit`)
- [x] `/on-this-day`, `/index`, sekcje/breadcrumbs, dynamiczny OG SVG, favicon
- [x] Contributions poza wiki: `CONTRIBUTIONS.md` w repo (English only), link w stopce; brak strony `/contributions` w wiki
- [x] Opcjonalny S3-compatible asset storage + asynchroniczny worker
- [x] Tabele GFM w Markdownie i edytorze (#46, na życzenie użytkownika)
- [x] Pełne i18n EN/PL/ES UI, seedów i dokumentacji

### Poza MVP — świadomie nieimplementowane (zgodnie z konceptem)

- [ ] Współbieżna edycja (poza pojedynczą blokadą edycji)
- [ ] WebSockety
- [ ] CRDT
- [ ] Prywatne strony
- [ ] Zaawansowane role
- [ ] System komentarzy
- [ ] System lajków
- [ ] System reputacji
- [ ] Gamifikacja
- [ ] Wiele instancji wiki w jednym procesie
- [ ] Rozproszony storage
- [ ] Pełna obsługa offline (PWA cache'uje tylko statyki)
- [ ] Plugin system
- [ ] Specjalistyczne funkcje domenowe

Uwaga: S3 jako backend assetów jest zaimplementowany **opcjonalnie** (domyślny
jest filesystem), więc nie łamie filesystem-first; tabele GFM są dodatkowym
elementem treści dodanym po konkretnej potrzebie użytkownika. Oba rozszerzenia
są udokumentowane i przetestowane.

## 3. Wymagane testy (`concept.md` sekcja 23)

| Kategoria | Zakres wymagany | Pokrycie |
|---|---|---|
| Filesystem | zapis/odczyt po restarcie, brak częściowego zapisu, odporność na przerwanie, odtworzenie stanu, wykrywanie uszkodzeń, rebuild indeksów, ręczna zmiana plików, normalizacja ścieżek | `internal/storage/*_test.go`, `internal/fsutil/*_test.go`, `internal/wiki/*_test.go`, `internal/index/*_test.go`, E2E `28b-corrupt-page-500.png`/`infra…` |
| Edytor | import/eksport Markdown, round-trip, ID bloków, metadane autorstwa, wszystkie bloki (w tym tabele), undo/redo | `internal/markdown/*_test.go` (w tym `table_test.go`), `web/editor/*.test.mjs` (w tym `table.test.mjs`), E2E `editor-create-rich-page` |
| Publikowanie | poprawna publikacja, konflikt wersji, wygasły lock, zły token, spóźniony autosave, restore, brak częściowej aktualizacji indeksów | `internal/wiki/*_test.go`, `web/flow_test.go`, `web/diff_test.go`, E2E historia/diff/restore i 423 |
| Uwierzytelnianie | rejestracja/logowanie passkey, wiele passkeys, wygaśnięcie sesji, wylogowanie, CSRF, rate limiting | `internal/auth/*_test.go`, `web/auth_test.go`, `web/security_audit_test.go`, E2E auth/CSRF/rate-limit |
| Indeksy | budowa na starcie, aktualizacja po publikacji, usuwanie backlinks, zmiana tytułu/ścieżki, rebuild po usunięciu cache | `internal/index/*_test.go`, `internal/wiki/*_test.go`, `web/flow_test.go` |

Dodatkowo: OWASP Top 10 (`web/security_audit_test.go`, `docs/*/SECURITY_AUDIT.md`),
i18n UI/szacblonów/JS (`internal/i18n`, `web/i18n_test.go`, testy JS), dokumentacja
EN/PL/ES (`web/docs_i18n_test.go`), pełny E2E 21/21 i finalne artefakty w
`docs/e2e/1.0.0/`.

## 4. Świadome ograniczenia i ryzyka

1. **Brak pełnego offline** — service worker cache'uje wyłącznie statyki;
   edycja i podgląd wymagają serwera (zgodne z „Poza MVP”).
2. **Brak ról/prywatnych stron** — każdy zalogowany autor może edytować każdą
   stronę; rejestracja jest otwarta z rate-limitem (decyzja MVP).
3. **Sesje i blokady w pamięci** — restart wylogowuje i zwalnia blokady (jawny
   mechanizm, bezpieczniejszy niż przeterminowane wpisy).
4. **MCP bez TTL** — tokeny są ważne do ręcznego unieważnienia (revoke jest
   natychmiastowy i sprawdzany owner-only).
5. **S3/restic/Git/Fly** — wymagają konfiguracji operatora; nie testowano
   żywych zewnętrznych endpointów w E2E (testy jednostkowe/mocki/smoke).
6. **OG SVG** — niektóre serwisy nie renderują SVG w `og:image`; można ustawić
   `og_image` na PNG/JPEG (udokumentowane).
7. **Tabele GFM** — obsługiwane jako pojedyncze bloki najwyższego poziomu z
   jednym akapitem na komórkę; scalone komórki (`colspan`/`rowspan`) nie są
   wspierane w Markdownie (walidowane i odrzucane).
8. **Dokumentacja historyczna** — `concept.md` opisuje pierwotny koncept;
   aktualny stan i instrukcje znajdują się w README×3 i `docs/{en,pl,es}`.

## 5. Werdykt końcowy

Mobiki 1.0.0 spełnia wymagania MVP z `concept.md` (sekcja 22) i pokrywa wymagane
testy (sekcja 23), z pełnym E2E 21/21 PASS, testami Go/JS/race, audytem
bezpieczeństwa bez otwartych podatności High/Critical oraz dokumentacją i
interfejsem w EN/PL/ES. **Status: gotowe do 1.0.0.**
