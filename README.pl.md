# Mobiki

[English](README.md) | Polski | [Español](README.es.md)

Mobiki to lekki, samo-hostowany silnik wiki w Go, zaprojektowany z myślą o
telefonach. Działa jako **jeden proces z jednym katalogiem danych**: bez SQLite,
SPA, mikrousług i wymaganych usług zewnętrznych. Strony to zwykłe pliki
Markdown z metadanymi JSON, które można czytać, kopiować, backupować i
wersjonować w Git.

**Status: 1.0.0 (MVP).** Zakres jest stabilny; świadome ograniczenia opisuje
[sekcja ograniczeń](#ograniczenia-i-zakres-mvp).

## Spis treści

- [Funkcje](#funkcje)
- [Szybki start](#szybki-start)
- [Docker, GHCR i Fly.io](#docker-ghcr-i-flyio)
- [Konfiguracja](#konfiguracja)
- [Dane i backup](#dane-i-backup)
- [Markdown, storage i rewizje](#markdown-storage-i-rewizje)
- [Bezpieczeństwo](#bezpieczeństwo)
- [MCP](#mcp-model-context-protocol)
- [Strony startowe](#strony-startowe)
- [Rozwój i testy](#rozwój-i-testy)
- [Licencja](#licencja)
- [Ograniczenia i zakres MVP](#ograniczenia-i-zakres-mvp)

## Funkcje

- **Pliki jako źródło prawdy:** czysty Markdown (`page.md`) i JSON (`page.json`);
  baza danych nie jest potrzebna. Indeksy wyszukiwania, linków zwrotnych,
  stron i autorów są odbudowywane z plików.
- **HTML renderowany po stronie serwera:** czytanie wiki nie wymaga JavaScript.
  Alpine.js obsługuje drobne interakcje, a Tiptap/ProseMirror ładuje się tylko
  w edytorze.
- **Strony i nawigacja:** czytelne ścieżki, hierarchiczne sekcje, breadcrumbs,
  `/index`, `/recent`, `/random`, `/search`, `/on-this-day` i backlinks.
  `/create` otwiera formularz nowej strony; `GET` nigdy nie tworzy stron.
- **Edytor, wersje i szkice:** autosave tworzy szkic, publikacja jest jawna,
  atomowa i tworzy niezmienną rewizję. Historię można porównywać i przywracać
  (restore tworzy nową rewizję). Blokada edycji jest przypisana do autora.
  Edytor obsługuje też tabele GFM (wstawianie, dodawanie/usuwanie wierszy
  i kolumn, wyrównanie kolumn).
- **Passkeys/WebAuthn:** logowanie bez hasła; można dodać kilka passkeys.
  Nie ma odzyskiwania konta po utracie wszystkich kluczy.
- **Mobile-first PWA:** responsywny interfejs i instalowalna aplikacja.
  Service worker buforuje wyłącznie statyczne zasoby.
- **Assety:** obrazy, audio, wideo i załączniki z walidacją MIME, sniffingiem i
  limitami uploadu. Opcjonalny S3-compatible storage oraz kolejka asynchroniczna.
- **Mermaid:** diagramy w fenced code blockach `mermaid`; źródło pozostaje
  dostępne, a przeglądarka renderuje bezpieczne SVG.
- **SEO i Open Graph:** metadane automatyczne lub ręczne, dynamiczna karta SVG,
  opcjonalny `og_image` oraz favicon hostowany lokalnie.
- **Licencja open source:** MIT, zob. [LICENSE](LICENSE).

## Szybki start

### Wymagania

- Go 1.26+ (repozytorium przypina toolchain Go 1.27.5).
- Node.js 20+ tylko do budowania bundle edytora/Mermaid lub testów JS.
- Docker/Podman opcjonalnie.

### Lokalnie

```sh
cp config.example.json config.json
go run ./cmd/mobiki -config config.json
```

Otwórz `http://localhost:8080`, wybierz **Login / Register** i utwórz autora
z passkey. WebAuthn działa po HTTP na `localhost`; produkcyjnie wymagane jest
HTTPS i `base_url` zgodny z publicznym originem.

Binarkę można zbudować poleceniami:

```sh
go build -o bin/mobiki ./cmd/mobiki
./bin/mobiki -config config.json
```

CLI: `mobiki [flags]` uruchamia serwer, `mobiki seed [flags]` publikuje strony
startowe, a `mobiki worker assets [--once] [flags]` obsługuje asynchroniczne
uploady. Wspólne flagi to `-config`, `-data`; serwer obsługuje też `-addr`,
`-version`, seed: `-lang en|pl|es|all` (domyślnie `en`) i `-dry-run`.

## Docker, GHCR i Fly.io

### Docker Compose

```sh
cp config.docker.example.json config.json
# Ustaw site_name i base_url, np. https://wiki.example.com
docker compose up -d --build
curl -fsS http://localhost:8080/healthz
```

Oczekiwana odpowiedź healthchecka: `ok`. Obraz buduje statyczną binarkę i
uruchamia ją jako non-root UID/GID `10001`; wolumen danych to `/data`, port
`8080`. Nazwany wolumen dziedziczy właściciela z obrazu. Przy bind mouncie:

```sh
mkdir -p data
sudo chown -R 10001:10001 data
```

Szczegóły HTTPS, uprawnień, aktualizacji i diagnostyki:
[przewodnik wdrożenia](docs/pl/DEPLOYMENT.md).

### Gotowy obraz GHCR

Obraz wieloarchitekturowy: `ghcr.io/worotyns/mobiki:<tag>` (`linux/amd64`,
`linux/arm64`). Ustaw konfigurację, a potem:

```sh
docker compose -f docker-compose.ghcr.yml pull
docker compose -f docker-compose.ghcr.yml up -d
```

W produkcji przypnij tag, np. `1.0.0`. Jeśli pakiet GHCR jest prywatny,
właściciel musi zmienić jego widoczność na publiczną w **GitHub → Packages →
worotyns/mobiki → Package settings**.

### Fly.io

Pełna instrukcja po polsku: [examples/fly.io/README.pl.md](examples/fly.io/README.pl.md).
Utrzymuj jedną Maszynę, jeden wolumen i jeden proces Mobiki; nie włączaj
scale-to-zero ani skalowania poziomego.

## Konfiguracja

Konfiguracja JSON może nie istnieć — wtedy używane są wartości domyślne.
Punktem wyjścia jest `config.example.json` albo
`config.docker.example.json`. Nieznane lub niepoprawne wartości zatrzymują
start z błędem.

| Pole | Domyślnie | Opis |
|---|---|---|
| `site_name` | `"Mobiki"` | Nazwa wiki i wyświetlana nazwa RP WebAuthn. |
| `lang` | `"en"` | Język interfejsu: `en`, `pl` lub `es`. Niezależny od języka seedów i treści stron. |
| `base_url` | `"http://localhost:8080"` | Publiczny origin `http(s)://host`; określa RP ID/origin WebAuthn, domyślne Secure cookies i URL-e canonical/OG. |
| `data_dir` | `"./data"` | Strony, rewizje, autorzy, assety, szkice, joby i indeksy. |
| `listen_addr` | `":8080"` | Adres nasłuchu HTTP. |
| `session_ttl` | `"168h"` | Czas życia sesji jako dodatni Go duration; sesje są w RAM. |
| `page_lock_ttl` | `"15m"` | TTL blokady od ostatniej realnej zmiany szkicu; heartbeat go nie przedłuża. |
| `max_asset_bytes` | `10485760` (10 MiB) | Limit obrazów, audio i załączników; maksimum 1 GiB. |
| `max_video_bytes` | `262144000` (250 MiB) | Limit wideo; maksimum 4 GiB. |
| `upload_async_threshold_bytes` | `8388608` (8 MiB) | Większe uploady filesystem i wszystkie uploady S3 są asynchroniczne. |
| `cookie_secure` | auto | Domyślnie `true` dla HTTPS; opcjonalny override flagi Secure cookie. |
| `favicon` | `""` | Lokalny `/assets/asset-<id>` lub `/static/<image>`; domyślnie `/static/icons/icon-192.png`. |
| `seo.mode` | `"auto"` | `auto` wylicza pola ze strony, `manual` używa ustawień globalnych, a puste pola wracają do auto. |
| `seo.title` | `""` | Ręczny tytuł globalny (maks. 120 znaków). |
| `seo.description` | `""` | Ręczny opis (maks. 160 znaków). |
| `seo.keywords` | `[]` | Maks. 15 słów kluczowych, po 60 znaków; normalizowane i deduplikowane. |
| `og_image` | `""` / `"auto"` | Dynamiczne SVG albo lokalny obraz `/assets/...`, `/static/...` lub absolutny URL `http(s)` używany wyłącznie jako metadane. |
| `sections` | `[]` | Lista sekcji `{"path":"...","title":"...","description":"..."}`; unikalny segment ścieżki, kolejność wyświetlania na stronie głównej i `/index`. |
| `asset_storage.backend` | `"filesystem"` | `filesystem` lub `s3`. |
| `asset_storage.s3.endpoint` | `""` | Endpoint `http(s)://host[:port]`; pusty oznacza AWS S3. |
| `asset_storage.s3.bucket` | `""` | Nazwa bucketa, wymagana dla S3. |
| `asset_storage.s3.region` | `""` | Region podpisu, np. `eu-central-1` albo `auto` dla R2. |
| `asset_storage.s3.prefix` | `""` | Opcjonalny prefiks kluczy; `..`, ścieżki absolutne i białe znaki są odrzucane. |
| `asset_storage.s3.path_style` | `true` | Adresowanie `endpoint/bucket/key`; `false` dla AWS virtual-hosted. |

Przykład:

```json
{
  "site_name": "Moja Wiki",
  "lang": "pl",
  "base_url": "https://wiki.example.com",
  "data_dir": "./data",
  "listen_addr": ":8080"
}
```

### Ustawianie własnego favicona

Pole `favicon` przyjmuje wyłącznie lokalne, hostowane przez Mobiki ścieżki do obrazków; zewnętrzne URL-e i URL-e `data:` są odrzucane. Aby ustawić własną ikonkę bez przebudowy binarki:

1. Wgraj kwadratowy PNG, SVG, ICO lub inny obrazek w edytorze albo przez `POST /api/assets`.
2. Skopiuj zwróconą ścieżkę `/assets/asset-<id>`.
3. Ustaw ją w `config.json` i zrestartuj Mobiki:

```json
{
  "site_name": "Moja wiki",
  "favicon": "/assets/asset-0123456789abcdef"
}
```

Asset musi być obrazkiem (`image/*`) i trafia do `data_dir/assets/images`, więc przetrwa restart. Jeśli asset zniknie lub nie jest obrazkiem, Mobiki wróci do domyślnego `/static/icons/icon-192.png`. Alternatywnie `/static/<image>` wskazuje plik wbudowany w binarkę z `web/static/`, co wymaga dodania pliku do repozytorium i przebudowy. `/favicon.ico` przekierowuje na wybraną ikonkę.

**Nie przechowuj sekretów w `config.json`.** Dane dostępowe S3 przekazuj przez
`MOBIKI_S3_ACCESS_KEY_ID`, `MOBIKI_S3_SECRET_ACCESS_KEY` i opcjonalnie
`MOBIKI_S3_SESSION_TOKEN` lub standardowy łańcuch AWS. Pełny opis SEO, walidacji
i storage znajduje się w [README EN](README.md#configuration) oraz
[dokumentacji storage](docs/pl/OBJECT_STORAGE.md).

## Dane i backup

Źródłem prawdy są `pages/` i `authors/`, backend assetów (`assets/` lokalnie
lub bucket S3), opcjonalnie `drafts/` oraz konfiguracja. `indexes/` to cache,
`upload-jobs/` stan krótkotrwały; sesje i blokady istnieją tylko w pamięci.
Zatrzymaj jedną instancję przed operacjami plikowymi; nie współdziel
`data_dir` między procesami.

- Standard backupu to szyfrowany restic: [backup i odtwarzanie](docs/pl/BACKUP.md),
  [`docker-compose.backup.yml`](docker-compose.backup.yml) i
  [`scripts/backup-restic.sh`](scripts/backup-restic.sh).
- Opcjonalny auto-commit/push tekstu: [backup Git](docs/pl/GIT_BACKUP.md).
  Nie szyfruje danych ani nie zastępuje restic.
- Assety S3: zabezpiecz bucket osobno przez versioning/replikację:
  [Object storage](docs/pl/OBJECT_STORAGE.md).

Backup powinien zawierać `authors/` oraz właściwy `base_url`; bez autorów
logowanie nie zadziała, a zmiana domeny unieważnia passkeys. Backup na żywo
jest spójny pojedynczo dla strony, ale nie jest transakcyjnym snapshotem całej
wiki. Szczegóły restore i testowania opisuje [przewodnik backupu](docs/pl/BACKUP.md).

## Markdown, storage i rewizje

`page.md` to zwykły Markdown: nagłówki H1–H3, akapity, listy, cytaty, fenced
code, poziome linie, obrazy, załączniki, linki wiki `[[page-path]]`, tabele GFM
(`| A | B |` z wierszem separatora `| --- | :---: |`) oraz dyrektywa
`:::video ... :::`. Obsługiwane są pogrubienie, kursywa i bezpieczne linki
(`http`, `https`, `mailto`, lokalne ścieżki). Tabele są renderowane w
responsywnym kontenerze `.table-wrap` (poziomy scroll na wąskich ekranach) i
serializowane z powrotem do kanonicznego pipe Markdown; komórki obsługują
formatowanie inline i escapowany pipe (`\|`). Raw HTML ani skrypty nie są
obsługiwane.

`page.json` przechowuje metadane i stabilne ID bloków/autorów. Publikacja
zapisuje kompletną niezmienną rewizję atomowo; przywrócenie starszej wersji
tworzy nową rewizję. Stare znaczniki `<!-- block:<id> -->` są odczytywane dla
zgodności, ale nowe serializacje są czystym Markdownem.

## Bezpieczeństwo

Raport OWASP Top 10 1.0.0: [audyt po polsku](docs/pl/SECURITY_AUDIT.md),
[EN](docs/en/SECURITY_AUDIT.md), [ES](docs/es/SECURITY_AUDIT.md).

- Passkeys/WebAuthn, brak haseł; rejestracja i logowanie wymagają user
  verification. Utrata wszystkich passkeys oznacza utratę konta.
- Produkcyjnie używaj HTTPS i nie zmieniaj `base_url` po rejestracji autorów.
- Sesje przechowywane są w RAM; cookies są `HttpOnly`, `SameSite=Lax` i domyślnie
  `Secure` przy HTTPS. Wszystkie mutacje wymagają CSRF.
- CSP i nagłówki bezpieczeństwa ograniczają skrypty, iframe i typy treści;
  uploady są walidowane i nie wykonują HTML/SVG/JS.
- MCP tokeny przechowywane są jako hash, scope'owane (`search`, `edit`) i
  pokazywane tylko raz. Traktuj je jak hasła, używaj HTTPS.
- Wszystkie opublikowane strony są publiczne; każdy zalogowany autor może
  edytować każdą stronę. Nie ma prywatnych stron ani ról.

## MCP (Model Context Protocol)

Serwer MCP działa pod `POST {base_url}/mcp` jako stateless Streamable HTTP i
JSON-RPC 2.0. Autoryzacja: `Authorization: Bearer <token>`; cookies/CSRF nie
są używane. Autor tworzy tokeny w sekcji **MCP access** profilu. Token w
formacie `mobiki_mcp_<id>_<secret>` i gotowy snippet klienta są widoczne raz;
na dysku zostaje tylko SHA-256 hash.

Scope'y: `search` (odczyt) i `edit` (zapis). Narzędzia: `get_page`,
`search_page`, `index`, `create_page`, `edit_page`. API tokenów:
`GET /api/mcp/tokens`, `POST /api/mcp/tokens` z JSON `{"name":"label",
"scopes":["search","edit"]}` oraz
`POST /api/mcp/tokens/{id}/revoke` (sesja autora + CSRF).

| Narzędzie | Scope | Argumenty | Działanie |
|---|---|---|---|
| `get_page` | `search` | `{path}` | Zwraca metadane, autora, tagi i treść Markdown strony. |
| `search_page` | `search` | `{query, limit?}` | Zwraca wyniki wyszukiwania z fragmentami. |
| `index` | `search` | `{prefix?}` | Zwraca sekcje i opublikowane strony. |
| `create_page` | `edit` | `{path, title, content?, tags?}` | Tworzy i publikuje stronę jako autora tokenu. |
| `edit_page` | `edit` | `{path, content, title?, tags?, expected_revision?}` | Publikuje nową rewizję; expected revision chroni przed nadpisaniem zmian. |

Przykładowa konfiguracja klienta:

```json
{
  "mcpServers": {
    "mobiki": {
      "type": "http",
      "url": "https://wiki.example.com/mcp",
      "headers": {"Authorization": "Bearer mobiki_mcp_<id>_<secret>"}
    }
  }
}
```

Narzędzia zapisu walidują treść, respektują blokady i rewizje. Wysyłaj
`expected_revision`, by uniknąć nadpisania równoległych zmian. Tokeny nie mają
TTL; unieważniaj nieużywane.

## Współtworzenie

Zgłoszenia zadań, błędów, treści i tłumaczeń są mile widziane, natomiast
zewnętrzne pull requesty z kodem nie są przyjmowane. Zobacz
[CONTRIBUTIONS.md](CONTRIBUTIONS.md) (po angielsku; link także w stopce wiki) i szablony zgłoszeń w
[`.github/ISSUE_TEMPLATE/`](.github/ISSUE_TEMPLATE/). Nie umieszczaj w issue
sekretów, tokenów, danych osobowych ani prywatnych logów. Edycja stron na
instancji Mobiki jest niezależna od współtworzenia oprogramowania.

## Strony startowe

Seed uruchamiaj przy zatrzymanym serwerze:

```sh
go run ./cmd/mobiki seed -config config.json -lang pl
```

Obsługiwane języki `en`, `pl`, `es`, `all`; domyślnie `en`. Treść seeda jest
niezależna od języka UI `config.lang`. Angielski: `terms`, `how-to-use`;
polski: `warunki`, `jak-korzystac`; hiszpański: `terminos`, `como-usar`.
Seed tworzy strony jako systemowy autor Mobiki, jest idempotentny i nie
nadpisuje istniejących stron. `-dry-run` pokazuje plan bez zapisu.

## Rozwój i testy

Taskfile (Task: `brew install go-task`) jest oficjalnym runnerem:

```sh
task run
task build
task test
task test-race
task vet
task build-editor
task test-editor
task e2e
```

Można też użyć `go test ./...`, `go vet ./...`, `npm test`,
`npm run build:editor`, `npm run build:mermaid`. Node jest potrzebny tylko do
budowy assetów JS/testów; gotowe bundle są commitowane.

## Licencja

Mobiki jest dostępne na licencji **MIT** — zobacz [LICENSE](LICENSE).

```text
Copyright (c) 2026 worotyns
```

Źródła i wydania: [github.com/worotyns/mobiki](https://github.com/worotyns/mobiki).
Interfejs zawiera atrybucję „Powered by Mobiki”; biblioteki zewnętrzne zachowują
własne licencje.

## Ograniczenia i zakres MVP

- Brak współpracy w czasie rzeczywistym, prywatnych stron, workspace'ów i ról.
- Jedna instancja/proces na katalog danych; sesje i blokady znikają po restarcie.
- Brak pełnego trybu offline, pluginów i ciężkiego SPA.
- Brak odzyskiwania konta; zmiana `base_url` wymaga ponownego zarejestrowania
  passkeys.
- Brak HTTP Range, API usuwania assetów i automatycznej migracji filesystem/S3.
- Kolejka uploadu używa lokalnego dysku; jeśli proces nie może uruchamiać
  workerów potomnych, uruchamiaj `mobiki worker assets --once` z crona/sidecara.
- Tokeny MCP nie wygasają automatycznie. Dynamiczna karta OG jest SVG; część
  serwisów wymaga PNG/JPEG w `og_image`.
- Git backup jest opcjonalny i nie zastępuje wbudowanych rewizji ani szyfrowanego
  backupu restic.

Historyczny dokument projektu: [`concept.md`](concept.md) (po polsku).
