# Mobiki 1.0.0 — audyt bezpieczeństwa (OWASP Top 10)

[English](../en/SECURITY_AUDIT.md) · Polski · [Español](../es/SECURITY_AUDIT.md)

**Data audytu:** 2026-12-20
**Wersja docelowa:** Mobiki 1.0.0
**Zakres:** serwer Go, szablony i zasoby statyczne, edytor i Mermaid, asset storage i worker uploadów, endpoint MCP i tokeny, WebAuthn/CSRF/rate limiting, skrypty backupu i wdrożenia, Docker/Fly.io oraz workflow release.

## 1. Podsumowanie

W audytowanym kodzie nie pozostały znane, otwarte podatności o poziomie High
lub Critical. W dodatkowym przeglądzie znaleziono i naprawiono dwa problemy
Medium dotyczące dostępności i obsługi sekretów; potwierdzono też wcześniejsze
utwardzenia i dodano testy regresji.

- Jedynym znaleziskiem zależności było sześć advisory biblioteki standardowej
  w lokalnym Go 1.27.4. Projekt przypina **Go 1.27.5** w `go.mod`, workflow
  release i `Dockerfile`; `govulncheck` na Go 1.27.5 zgłasza
  **No vulnerabilities found**.
- `npm audit` zgłasza **0 vulnerabilities** dla zależności produkcyjnych i
  pełnego drzewa.
- Parsowanie multipart jest ograniczone, pliki tymczasowe są sprzątane,
  uploady mają allowlistę MIME/rozszerzeń i są strumieniowane do prywatnego
  stagingu.
- Markdown, szablony, Mermaid i SVG OG są escapowane/sanityzowane; CSP nie
  dopuszcza `unsafe-eval` ani skryptów inline. `style-src 'unsafe-inline'`
  pozostaje celowym wyjątkiem dla stylów SVG Mermaid.
- Ścieżki przechodzą przez `fsutil.NormalizePagePath` i `fsutil.SafeJoin`;
  symlinki oraz uprawnienia katalogów danych są sprawdzane.
- WebAuthn wymaga user verification, sesje są rotowane, a ostrzeżenia
  `CloneWarning` odrzucane.
- Skrypty Git/restic/Fly nie wypisują poświadczeń; hasła restic muszą mieć
  prywatne uprawnienia. Akcje GitHub są przypięte do pełnych SHA.

## 2. Zakres, metody i wyniki

Przegląd objął routing, middleware, limity i CSRF (`web/`); Markdown, edytor,
Mermaid, SEO/OG; walidację ścieżek, filesystem, storage, assety i konfigurację;
uwierzytelnianie i MCP; procesy upload worker; skrypty backupu, przykłady Fly,
Docker/Compose i workflow CI; zależności Go/JS. Dane użytkownika w `data/` i
`config.json` nie były modyfikowane. E2E działało na świeżym katalogu
tymczasowym.

Wyszukiwania statyczne obejmowały `template.HTML`/`template.JS`, `os/exec`,
`unsafe`, `InsecureSkipVerify`, fetch URL-i, `eval`, `new Function`,
`innerHTML`, `document.write`, `srcdoc`, obsługę `href`/`src`, nagłówki
`Content-Disposition` oraz logowanie sekretów. Nie znaleziono fetchowania URL-i
użytkownika ani wykonywania treści przez shell.

Wyniki narzędzi:

```text
GOTOOLCHAIN=go1.27.5 go run golang.org/x/vuln/cmd/govulncheck@latest ./...
No vulnerabilities found.
npm audit --omit=dev  -> 0 vulnerabilities
npm audit             -> 0 vulnerabilities
npm test              -> PASS (101 tests)
npm run build         -> PASS
go test ./...         -> PASS
go vet ./...           -> PASS
go test -race ./internal/storage/... ./internal/index/... ./internal/auth/... ./internal/wiki/... ./web/... -> PASS
bash -n scripts/git-backup.sh scripts/backup-restic.sh -> PASS
sh -n examples/fly.io/*.sh -> PASS
npm run test:e2e -> PASS (20/20 steps)
podman build -t mobiki:e2e-smoke . -> PASS
```

Go 1.27.4 zgłaszał sześć advisory standard library, naprawionych w Go 1.27.5:
`GO-2026-7052`, `GO-2026-7051`, `GO-2026-7049`, `GO-2026-7039`,
`GO-2026-7038`, `GO-2026-7037`. Wymagaj Go 1.27.5 albo włącz automatyczny
wybór toolchain Go.

## 3. Macierz OWASP Top 10

| Obszar | Zakres kontroli | Wynik i zabezpieczenia |
|---|---|---|
| **A01 Broken Access Control / traversal** | Auth+CSRF mutacji, własność tokenów, blokady, walidacja ścieżek/ID, `..`, kodowanie URL, trasy zarezerwowane, `SafeJoin`, symlinki, metody HTTP i `next`. | Brak otwartego High/Medium IDOR ani traversal. Ujednolicono rezerwację `create`/`diff`, sprawdzanie symlinków i autorstwo heartbeat. Testy: `TestPathTraversalAndReservedPaths`, `TestSymlinksInPagesRejected`, `TestSafeNextOpenRedirectHardening`, `TestHeartbeatIsBoundToLockOwner`. |
| **A02 Cryptographic Failures / secrets** | RNG, haszowanie sesji/locków/tokenów, WebAuthn, cookies, logi i uprawnienia. | Sekrety MCP przechowywane jako SHA-256, ujawniane tylko raz. UV wymagane, clone warning odrzucany. Prywatne katalogi `0700`, pliki `0600`; logi zawierają wyłącznie ID. |
| **A03 Injection — XSS/Markdown/SVG/Mermaid/shell** | Treść Markdown, pola szablonów, Mermaid SVG, OG SVG, URL i quoting skryptów. | Escape/sanitizer; raw HTML nie jest wykonywany. Naprawiono niebezpieczne CSS `image-set()`/`image()`/`cross-fade()` i SVG `url(...)`. Brak wykonywania komend z treści użytkownika. |
| **A04 Insecure design** | Otwarte rejestracje, blokady/revisions, MCP scopes, seed, prywatność stron. | Nie wykryto obejścia logiki High/Medium. Brak prywatnych stron/ról, rejestracja otwarta i locki w pamięci to jawne ograniczenia 1.0.0. |
| **A05 Security misconfiguration** | CSP, nagłówki, cache, błędy, body limits, Docker non-root, PWA. | Dynamiczne HTML/JSON mają `Cache-Control: no-store`; assety sandbox CSP. Kontener działa jako UID/GID 10001. `script-src 'self'`; celowy wyjątek `style-src 'unsafe-inline'`. |
| **A06 Vulnerable and outdated components** | `govulncheck`, `npm audit`, wersje toolchain i zależności. | Sześć advisory lokalnego Go 1.27.4 usunięto przez przypięcie 1.27.5. `npm audit` czysty. Tagi bazowych obrazów są przypięte wersją, nie digestem. |
| **A07 Authentication failures** | WebAuthn, sesje, CSRF, limity, rate limiting, tokeny MCP. | UV wymagane, sesje rotowane po logowaniu/rejestracji, rate limit po TCP peer IP (XFF ignorowane), tokeny MCP losowe i porównywane stałoczasowo. |
| **A08 Integrity failures** | Atomowe zapisy i rewizje, backup, supply chain, uploady. | Zapis publikacji atomowy; Actions przypięte pełnymi SHA, checkout bez persist credentials, obrazy sidecar przypięte wersją, provenance/SBOM aktywne. |
| **A09 Logging and monitoring** | Sekrety, błędy, auth, rate-limit, operacje MCP i backupu. | Brak sekretów w logach; zdarzenia bezpieczeństwa logują metodę/ścieżkę albo ID autorów/tokenów. Błędy storage są redagowane. |
| **A10 SSRF** | URL-e treści, video, OG, favicon, MCP, storage. | Serwer nie pobiera URL-i użytkownika. YouTube/Vimeo są iframe po stronie przeglądarki; zewnętrzne `og_image` jest tylko metadanymi. Endpointy S3/restic/Git są konfiguracją operatora. |

## 4. Szczegółowa analiza

### Uploady, worker i S3

Typ i rozszerzenie są weryfikowane allowlistą oraz sniffingiem. HTML, SVG, JS,
XML i pliki wykonywalne są odrzucane; assety są serwowane z poprawnym
`Content-Type`, `nosniff`, bezpiecznym `Content-Disposition` i sandbox CSP.
Upload strumieniuje do stagingu `0600` w katalogu `0700`; body i liczba części
są ograniczone. Multipart temp files są czyszczone również po błędach.
Worker uruchamiany jest przez stałą listę argumentów `exec.Command`, bez shella.
Claim files i atomowe aktualizacje zapewniają idempotencję. S3 ma limity
metadanych, timeout 2 minuty i redakcję sekretów.

### XSS, treść, Mermaid i nagłówki

Raw HTML w Markdown nie jest renderowany. `html/template` escapuje pola;
linki, obrazki i embed video są walidowane. Mermaid działa w strict mode,
`htmlLabels: false`, a SVG jest oczyszczany przed wstawieniem do DOM. CSP:

```text
default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline';
img-src 'self'; media-src 'self'; frame-src https://www.youtube-nocookie.com
https://player.vimeo.com; connect-src 'self'; font-src 'self';
object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'
```

Pozostałe nagłówki obejmują `X-Content-Type-Options: nosniff`,
`X-Frame-Options: DENY`, `Referrer-Policy`,
`Permissions-Policy` oraz HSTS przy HTTPS. Nie ma `unsafe-eval`, inline
scripts ani zewnętrznych źródeł JS.

### Ścieżki, auth, skrypty i wdrożenie

`NormalizePagePath` odrzuca ścieżki absolutne, `..`, backslash, NUL, `%`,
nieprawidłowe segmenty i trasy zarezerwowane. `SafeJoin` sprawdza ucieczkę
poza root i istniejące symlinki. Autorzy, szkice, upload jobs mają prywatne
uprawnienia; lokalny użytkownik z prawem zapisu do `data_dir` nadal może
modyfikować dane — katalog powinien być prywatny.

WebAuthn wymaga user verification; ceremonie są jednorazowe i mają TTL
5 minut. Sesje przechowują hash tokenu w pamięci, są rotowane, a restart
wylogowuje użytkowników. Każdy POST poza `/mcp` i `/healthz` wymaga CSRF.
Rate limiter używa adresu peer TCP i celowo ignoruje `X-Forwarded-For`.
MCP używa bearer tokenów `mobiki_mcp_<id>_<secret>`, scope'ów `search`/`edit`,
hashy SHA-256 i natychmiastowego revoke.

`scripts/git-backup.sh` nie wykonuje force push ani destrukcyjnych komend.
`scripts/backup-restic.sh` wymaga prywatnego pliku hasła, używa absolutnych
celów i redaguje URL repozytorium. Fly entrypoint zapisuje sekrety w plikach
`0600`, a po bootstrapie obniża uprawnienia do UID 10001. Docker ma
multi-stage build, nie kopiuje danych/sekretów do obrazu i działa jako
non-root. Workflow release używa SHA-pinowanych Actions, ograniczonych
uprawnień, SBOM i provenance.

## 5. Znaleziska i naprawy

| ID | Poziom | Problem i naprawa |
|---|---|---|
| F-01 | High (zależność) | Go 1.27.4 miał sześć advisory (`GO-2026-7037`–`GO-2026-7052`); przypięto Go 1.27.5 i zweryfikowano `govulncheck`. |
| F-02 | Medium | Multipart temp files mogły pozostać po błędzie CSRF; dodano deferred cleanup i test `TestCSRFMultipartFormTempFilesAreCleanedUp`. |
| F-03 | Medium | WebAuthn używał `VerificationPreferred`; ustawiono wymagane UV i odrzucanie clone warning. |
| F-04 | Medium | Anonimowy multipart mógł parsować duże body przed odrzuceniem; ograniczono pamięć i odrzucono żądanie przed parsowaniem. |
| F-05 | Low/Medium | Brak limitu liczby części multipart; ustawiono limit 32. |
| F-06 | Medium | Brak `no-store` dla dynamicznych danych i CSP assetów; dodano no-store i sandbox CSP. |
| F-07 | Medium | Sanitizer Mermaid dopuszczał pośrednie CSS/SVG zewnętrzne URL; dodano lokalne-fragment checks i blokadę funkcji CSS. |
| F-08 | Medium | `next` mogło dopuścić zakodowane slash/backslash; zaostrzono walidację i dekodowanie. |
| F-09 | Medium | Symlinki/uprawnienia mogły skierować zapis poza `data_dir`; dodano `SafeJoin`, kontrolę symlinków, `0700`/`0600`. |
| F-10 | Low | Heartbeat nie wiązał locka z autorem sesji; dodano sprawdzanie właściciela. |
| F-11 | Low | Rozbieżność rezerwacji `create`/`diff` Go i JS; ujednolicono walidatory. |
| F-12 | Medium | Ryzyko sekretów/log injection i option-like ścieżek w skryptach; odrzucanie userinfo/control chars, quoting, absolutne cele i wymóg prywatnego hasła. |
| F-13 | Low | Brak bezpiecznych zdarzeń auth/rate/MCP; dodano logowanie bez sekretów. |
| F-14 | Low | Ruchome GitHub Actions, `alpine/git:latest` i kontekst Docker; przypięto SHA/tag i ograniczono kontekst. |
| F-15 | Low | Odczyt S3 `asset.json` bez limitu; limit 1 MiB. |
| F-16 | Low | Brak timeoutu klienta S3; ustawiono 2 minuty. |
| F-17 | Low | Higiena konfiguracji/zależności; odrzucanie pól sekretów w configu, lockfiles i czysty npm audit. |

## 6. Zaakceptowane ryzyka i ograniczenia

- `style-src 'unsafe-inline'` jest wymagane przez inline styles SVG Mermaid;
  `script-src` pozostaje `'self'`.
- Rejestracja jest otwarta (z rate limitingiem), wszystkie strony publiczne,
  każdy autor może edytować każdą stronę, nie ma odzyskiwania konta.
- Sesje i locki są w pamięci; restart wylogowuje autorów. Nie obsługujemy wielu
  instancji na jednym katalogu.
- Tokeny MCP nie mają TTL; użytkownik odwołuje je ręcznie i musi chronić jak
  hasła. Transport produkcyjny wymaga HTTPS.
- Endpointy S3/restic/Git/Fly są zaufaną konfiguracją operatora.
- Kontenery są przypięte tagiem wersji, ale nie digestem. Wymogi ścisłej
  reprodukowalności mogą wymagać digestów i przypięcia pakietów.
- Restore off-site, wersjonowanie bucketa i alerty nieudanego backupu trzeba
  regularnie testować po stronie operatora.
- Za reverse proxy rate limiter widzi adres proxy; skonfiguruj dodatkowe
  ograniczenia na proxy, jeśli wielu klientów dzieli jeden adres.

## 7. Testy regresji

Pełna lista testów znajduje się w [raporcie EN](../en/SECURITY_AUDIT.md),
sekcjach 4 i 8. Podstawowe komendy:

```sh
go test ./...
go vet ./...
go test -race ./internal/storage/... ./internal/index/... ./internal/auth/... ./internal/wiki/... ./web/...
npm test
npm run build
npm run test:e2e
GOTOOLCHAIN=go1.27.5 go run golang.org/x/vuln/cmd/govulncheck@latest ./...
npm audit --omit=dev
npm audit
bash -n scripts/git-backup.sh scripts/backup-restic.sh
for f in examples/fly.io/*.sh; do sh -n "$f"; done
podman build -t mobiki:e2e-smoke .
```
