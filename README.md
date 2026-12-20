# Mobiki

Mobiki to lekki, mobilny, self-hostowany silnik wiki ogólnego przeznaczenia napisany w Go. Jest projektowany jako pojedynczy proces z jednym katalogiem danych: bez SQLite, bez SPA, bez mikroserwisów i bez zależności od zewnętrznych usług.

- **Filesystem-first** — źródłem prawdy są zwykłe pliki (Markdown + JSON), które można czytać, kopiować, backupować i wersjonować w Git.
- **Single-process** — jedna instancja Mobiki obsługuje jeden katalog danych.
- **Serwer renderuje HTML** — strony są czytelne bez JavaScriptu; Alpine.js obsługuje tylko drobne interakcje, a Tiptap/ProseMirror jest ładowany wyłącznie na ekranie edycji.
- **Passkeys** — uwierzytelnianie przez WebAuthn, bez haseł.
- **Mobile-first + PWA** — responsywny interfejs i instalowalna aplikacja z cache wyłącznie statycznych zasobów.

Pełny koncept projektu znajduje się w [`concept.md`](concept.md).

## Wymagania

- Go **1.26+** (do uruchomienia i testów backendu),
- Node.js **20+** tylko opcjonalnie — do przebudowy edytora (`npm run build:editor`) i testów JS. Zbudowany bundle `web/static/js/editor.bundle.js` jest commitowany, więc `go run` działa bez npm.

## Szybki start

```sh
cp config.example.json config.json
go run ./cmd/mobiki -config config.json
```

Otwórz `http://localhost:8080`. Przy pierwszym uruchomieniu utwórz konto przez passkey na ekranie **Login / Register** (na `localhost` WebAuthn działa również po HTTP; w produkcji wymagane jest HTTPS). Możesz też utworzyć nową stronę przez `/create` (stary alias `/new` przekierowuje na `/create`) albo wpisując nieistniejącą ścieżkę, np. `/getting-started`.

Flagi `cmd/mobiki`:

- `-config` — ścieżka konfiguracji (domyślnie `config.json`; brak pliku oznacza wartości domyślne),
- `-addr` — nadpisuje `listen_addr`,
- `-data` — nadpisuje `data_dir`.

## Konfiguracja

Przykład: [`config.example.json`](config.example.json).

| Pole | Domyślnie | Opis |
|---|---|---|
| `site_name` | `Mobiki` | Nazwa wiki wyświetlana w UI i WebAuthn RP DisplayName. |
| `favicon` | `/static/icons/icon-192.png` | Opcjonalny lokalny URL favicona: `/assets/asset-<id>` (obraz z asset store) lub `/static/...` (obraz z wbudowanych plików statycznych, np. dodany w `web/static/icons/`). Puste = domyślna ikona. Zewnętrzne URL-e, `data:` i ścieżki z `..` są odrzucane; brakujący/nie-obrazowy cel powoduje bezpieczny powrót do ikony domyślnej. |
| `seo` | `{"mode":"auto"}` | Opcjonalne metadane SEO: `mode` (`auto`/`manual`), `title`, `description`, `keywords` (`[]string`). Puste/nieobecne = `auto`. |
| `og_image` | `""` (auto) | Opcjonalny obraz `og:image`/`twitter:image`: puste lub `"auto"` = dynamiczny generator SVG per strona (`/og/{page-path}.svg`, `/og/home.svg` dla strony głównej); lokalna ścieżka `/assets/asset-<id>` lub `/static/<obraz>` = stały obraz (URL staje się absolutny przez `base_url`); absolutny URL `http(s)://...` = używany bez zmian. Odrzucane są `javascript:`, `data:`, URL-e protokołowe `//`, `..`, query/fragment przy ścieżkach lokalnych i znaki kontrolne. |
| `sections` | `[]` | Opcjonalna lista sekcji top-level: `{"path": "wiadomosci", "title": "Wiadomości", "description": "..."}`. `path` jednosegmentowy, unikalny, nie `home`/rezerwowany; `title` (≤120) i `description` (≤200) opcjonalne. Kolejność listy wyznacza kolejność sekcji na stronie głównej i w `/index`. |
| `base_url` | `http://localhost:8080` | Publiczny adres bazowy; z niego wynikają RP ID/origin WebAuthn, domyślne `Secure` cookies (HTTPS) i kanoniczne URL-e SEO. |
| `data_dir` | `./data` | Katalog danych. |
| `listen_addr` | `:8080` | Adres nasłuchu HTTP. |
| `session_ttl` | `168h` | Czas życia sesji (duration Go). |
| `page_lock_ttl` | `15m` | TTL blokady edycji od ostatniej rzeczywistej zmiany draftu. |
| `max_asset_bytes` | `10485760` | Maksymalny rozmiar uploadu obrazów, audio i załączników (domyślnie 10 MiB). |
| `max_video_bytes` | `262144000` | Maksymalny rozmiar uploadu pliku wideo (domyślnie 250 MiB = `250 * 1024 * 1024`). Upload jest strumieniowy (bez wczytywania całego pliku do RAM); przekroczenie limitu zwraca `413`. |
| `upload_async_threshold_bytes` | `8388608` | Próg synchronizacji uploadu dla backendu filesystem (domyślnie 8 MiB); większe pliki i wszystkie uploady S3 idą przez job + worker (`202`). |
| `asset_storage` | `{"backend":"filesystem",...}` | Opcjonalny backend assetów: `filesystem` (domyślnie) lub `s3` (S3-compatible: AWS S3, R2, B2, Garage). Sekrety wyłącznie z env `MOBIKI_S3_*`; szczegóły: [`docs/OBJECT_STORAGE.md`](docs/OBJECT_STORAGE.md). |
| `cookie_secure` | auto (`true` dla https) | Opcjonalne wymuszenie flagi `Secure` cookies. |

### SEO (title, description, keywords, canonical)

Layout renderuje `<title>`, `<meta name="description">`, opcjonalne `<meta name="keywords">`, `<link rel="canonical">` (strony treści i strona główna) oraz `<meta name="robots" content="noindex">` na ekranach systemowych (logowanie, edytor, historia, wyszukiwanie, błędy). Wszystkie wartości przechodzą przez `html/template`, a treść Markdown jest redukowana do czystego tekstu (bez HTML/JS, z zachowaniem Unicode).

- **`mode: "auto"`** (domyślny): `<title>` strony treści to `Tytuł strony · site_name` (pusty tytuł → `site_name`), strona główna/landing ma `<title>` równe `site_name`; `description` to pierwsze ~155 znaków czystego tekstu treści (przycinane na granicy słowa z wielokropkiem; fallback: `seo.description`, potem tagline/site_name); `keywords` to tagi strony + słowa z tytułu i początku treści (lowercase, bez duplikatów i prostych stopwords PL/EN, limit 15; fallback: `seo.keywords`).
- **`mode: "manual"`**: niepuste `seo.title` nadpisuje globalnie `<title>`, `seo.description` i `seo.keywords` są używane globalnie zamiast wartości z treści; każde puste pole wraca do zachowania `auto`. `seo.keywords` to tablica stringów (`["wiki", "go"]`).
- **Walidacja**: `seo.mode` tylko `auto`/`manual`; `seo.title` ≤ 120 znaków, `seo.description` ≤ 160, `seo.keywords` ≤ 15 pozycji po ≤ 60 znaków; znaki kontrolne i nadmiarowe białe znaki są odrzucane/normalizowane.

### Open Graph / Twitter (`og:image`)

Strony treści i strona główna/landing otrzymują w `<head>` znaczniki `og:title`, `og:description`, `og:type` (`article`/`website`), `og:url`, `og:image`, `og:site_name` oraz `twitter:card=summary_large_image`, `twitter:title`, `twitter:description`, `twitter:image`. Wartości pochodzą z metadanych SEO i są escapowane przez `html/template`; ekrany systemowe (logowanie, historia, wyszukiwanie, błędy) nie renderują tych znaczników.

- **Dynamiczny SVG**: publiczny endpoint `GET`/`HEAD /og/{page-path}.svg` (np. `/og/docs/getting-started.svg`; `/og/home.svg` dla strony głównej/landingu) generuje deterministyczny obraz 1200×630 z nazwą wiki, tytułem, ścieżką i tagami, bez zewnętrznych fontów, obrazów i skryptów. Odpowiedź ma `Content-Type: image/svg+xml; charset=utf-8`, `Cache-Control: public, max-age=300` i `X-Content-Type-Options: nosniff`. Nieistniejąca strona zwraca `404`, uszkodzona `500`, a ścieżka `og` jest zarezerwowana na najwyższym poziomie (podobnie jak `api`, `static` itd.). Inne metody niż `GET`/`HEAD` zwracają `405`.
- **Override**: `og_image` ustawia stały obraz dla wszystkich stron. Zewnętrzny URL `http(s)` jest tylko renderowany w metadanych (serwer nigdy go nie pobiera) — bezpieczeństwo opiera się na zaufaniu do konfiguracji operatora i walidacji schematu. Lokalne ścieżki `/static/...` i `/assets/asset-...` są zamieniane na absolutne przez `base_url`.
- **Ograniczenie MVP**: niektóre serwisy (Facebook, X/Twitter) nie renderują SVG jako `og:image`. W takim przypadku ustaw `og_image` na własny PNG/JPG (np. `/static/og.png`) lub poczekaj na przyszły generator PNG.

### Struktura i sekcje stron

Sekcje wynikają z hierarchii ścieżek opublikowanych stron — nie ma osobnych plików sekcji. Strony `wiadomosci/...` tworzą sekcję `wiadomosci`, a `lokale/knajpy/...` podsekcję `lokale/knajpy`. Nazwy (`wiadomosci`, `lokale`, `knajpy`, `spotted` itd.) są zwykłą treścią/konfiguracją, nie pojęciami wbudowanymi w kod.

```json
{
  "sections": [
    {"path": "wiadomosci", "title": "Wiadomości", "description": "Najnowsze informacje"},
    {"path": "lokale", "title": "Lokale"},
    {"path": "knajpy", "title": "Knajpy"}
  ]
}
```

- **Strona główna `/`** jest zawsze systemowym indeksem: karty sekcji top-level (w kolejności z `sections`, potem pozostałe alfabetycznie; z fallbackiem tytułu z segmentu ścieżki) oraz blok „Recently changed”. Strona o ścieżce `home`, jeśli istnieje, pozostaje zwykłą stroną pod `/home` i nie jest renderowana na `/`.
- **Automatyczne indeksy**: `GET /{prefix}` renderuje stronę, jeśli istnieje; gdy strony brak, ale są potomkowie, zwraca indeks sekcji (200) z dziećmi, podsekcjami, licznikami i akcją utworzenia strony. Brak strony i potomków to dotychczasowe 404. GET nigdy nie tworzy stron ani katalogów.
- **Breadcrumbs**: `Home / Sekcja / Podsekcja / ...`; etykieta prefiksu to tytuł strony pod prefiksem, inaczej skonfigurowany tytuł top-level, inaczej czytelna nazwa z segmentu. Bieżący element nie jest linkiem.
- **Globalny indeks `/index`**: publiczna lista wszystkich opublikowanych stron pogrupowana po sekcjach top-level (kolejność jak wyżej), z linkami i licznikami; działa bez JavaScriptu. Segment `index` jest zarezerwowany i nie może być ścieżką strony (podobnie jak `api`, `static`, `og`).
- **On this day `/on-this-day`**: publiczna strona systemowa (GET/HEAD, bez JavaScriptu), która grupuje po latach strony edytowane tego samego dnia i miesiąca co dziś, ale w poprzednich latach. Źródłem są wyłącznie opublikowane rewizje (drafty i autosave są pomijane), czytane z metadanych `page.json` bez parsowania treści. Dopasowanie kalendarzowe odbywa się w lokalnej strefie czasowej serwera (`UpdatedAt` konwertowane do strefy bieżącego czasu); dla tej samej strony, dnia i roku pokazywana jest najnowsza rewizja (z jej numerem, datą, autorem i tytułem z tej rewizji), a różne lata to osobne pozycje. Uszkodzone strony są pomijane z wpisem w logu. Segment `on-this-day` jest zarezerwowany i nie może być ścieżką strony.
- **Contributions `/contributions`**: publiczna strona systemowa (GET/HEAD, bez JavaScriptu, 405 dla innych metod) w stopce; wyjaśnia zgłaszanie tasków przez GitHub Issues, brak zewnętrznych PR-ów i różnicę między treścią wiki a kodem. Segment `contributions` jest zarezerwowany i nie może być ścieżką strony. Treść jest początkowo po angielsku i zostanie przetłumaczona w #40/#41; szablony zgłoszeń znajdują się w `.github/ISSUE_TEMPLATE/`, a skrótowy [`CONTRIBUTING.md`](CONTRIBUTING.md) w katalogu głównym.

## Układ danych

```text
data/
├── .gitignore
├── authors/<author_id>.json
├── pages/<page-path>/
│   ├── current.json                 # manifest wskazujący aktywną rewizję
│   └── revisions/NNNNNN/
│       ├── page.md                  # treść w kanonicznym Markdown
│       └── page.json                # metadane strony i bloków
├── drafts/<page_id>.json            # niepublikowane szkice (nie są indeksowane)
├── assets/<kind>/<asset-id>/
│   ├── content                      # surowe bajty
│   └── asset.json                   # metadane assetu
└── indexes/                         # odbudowywalny cache (pages/search/backlinks/authors)
```

- Opublikowana rewizja jest niezmiennym snapshotem. `current.json` jest atomowo podmieniany (temp + fsync + rename + fsync katalogu), więc nigdy nie powstaje mieszanka `page.md` z jednej rewizji i `page.json` z innej.
- `indexes/` nie jest źródłem prawdy — można go usunąć; start aplikacji zawsze odbudowuje indeksy z plików stron i rewizji.
- `drafts/` nie jest widoczne publicznie, nie trafia do wyszukiwarki ani indeksów.
- `authors/` zawiera wyłącznie publiczne credentiale WebAuthn oraz hashe tokenów MCP (nigdy plaintext); sesje i ulotne blokady są przechowywane tylko w pamięci procesu.

## Format treści

`page.md` używa standardowego, czytelnego Markdownu z jawnymi rozszerzeniami:

- każdy blok top-level poprzedzony markerem `<!-- block:<id> -->` (stabilne ID bloków),
- nagłówki H1–H3, akapity, listy wypunktowane/numerowane, cytaty, bloki kodu, linia pozioma,
- obrazy `![alt](/assets/<asset-id>)`, wideo w dyrektywie `:::video ... :::`,
- inline: `**bold**`, `*italic*`, linki `[tekst](url)`, wiki-linki `[[page-path]]`,
- linki wyłącznie `http`, `https`, `mailto` lub ścieżki lokalne; assety wyłącznie z lokalnego store.

`page.json` przechowuje metadane strony (stabilny `page_id`, ścieżkę, tytuł, daty, autorów, numer rewizji, tagi, listę assetów) oraz metadane bloków (ID, typ, autor utworzenia/edycji, daty). Format jest testowany pod kątem bezstratnego round-tripu między edytorem Tiptap/ProseMirror a Markdownem (wspólne fixture `internal/markdown/testdata/roundtrip.json` dla Go i JS).

Renderowanie treści po stronie serwera jest bezpieczne: treść użytkownika nigdy nie jest traktowana jako zaufany HTML, surowy HTML/JS nie jest interpretowany, niebezpieczne URL-e są odrzucane, a wszystkie teksty i atrybuty są escapowane.

## Edycja, blokady, publikowanie i rewizje

1. Otwarcie edytora (`/{path}/edit`) wymaga zalogowania i zakłada blokadę strony powiązaną z autorem oraz losowym tokenem (serwer przechowuje tylko hash tokenu).
2. Blokada ma TTL `page_lock_ttl` od ostatniej rzeczywistej zmiany draftu. Heartbeat co 60 s nie przedłuża TTL. Po restarcie procesu blokady są unieważniane.
3. Autosave zapisuje wyłącznie draft (debounce ~1,5 s) i wymaga poprawnego tokenu oraz wersji draftu. Spóźnione autosave'y i zapisy po wygaśnięciu blokady są odrzucane.
4. Publikacja jest jawna: sprawdza autora, ważność blokady i tokenu, wersję draftu oraz oczekiwaną wersję strony, waliduje dokument, tworzy nową niezmienną rewizję przez atomowy snapshot, aktualizuje indeksy, usuwa draft i zwalnia blokadę.
5. Historia (`/{path}/history`) pozwala oglądać i przywracać rewizje. Restore nie usuwa nowszych rewizji — tworzy nową rewizję opartą na wybranym stanie (i jest odrzucany, gdy strona ma aktywną blokadę lub zmieniła się wersja).

## Konta i bezpieczeństwo

- Uwierzytelnianie wyłącznie przez WebAuthn/passkeys (rejestracja nowego autora, logowanie discoverable, dodawanie kolejnych passkeys na profilu). Brak haseł i brak „odzyskiwania” konta po pseudonimie — utrata wszystkich passkeys oznacza utratę konta.
- Sesje w pamięci procesu, token w cookie `HttpOnly`, `SameSite=Lax`, `Secure` dla HTTPS; w mapie serwera przechowywany jest tylko hash tokenu. Wylogowanie unieważnia sesję.
- CSRF: wszystkie mutujące żądania (formularze i API) wymagają tokenu sesyjnego lub anonimowego cookie (nagłówek `X-CSRF-Token` / pole `csrf_token`), porównywanego stałoczasowo.
- Rate limiting endpointów uwierzytelniania per IP.
- Nagłówki bezpieczeństwa: CSP bez inline scriptów, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy`, `Permissions-Policy`.
- Ścieżki stron przechodzą przez centralną normalizację (`internal/fsutil`), z ochroną przed path traversal, separatorami, rezerwowanymi ścieżkami i symlinkami.
- Assety: ścisła allowlista typów MIME i rozszerzeń, odrzucanie HTML/SVG/JS/XML/plików wykonywalnych, limit rozmiaru, losowe ID, serwowanie z `nosniff` i bezpiecznym `Content-Disposition`.

W produkcji ustaw `base_url` na adres HTTPS (np. `https://wiki.example.com`) i uruchamiaj za reverse proxy z TLS.

### Zmiana nazwy autora (okres 30 dni)

Zalogowany autor może zmienić własne imię i nazwisko w sekcji **Account** swojego profilu (`POST /author/{id}/display-name`, z CSRF; identyfikator autora pochodzi wyłącznie z sesji). Nowa nazwa przechodzi tę samą walidację pełnego imienia i nazwiska co rejestracja (`NormalizeFullName`); jeśli koliduje z bieżącą lub nadal aktywną historyczną nazwą innego autora, serwer automatycznie nadaje sufiks `#2`, `#3`, ....

- Poprzednia nazwa trafia do opcjonalnej historii `display_name_history` w `authors/<author_id>.json` (z czasem `retired_at`) i przez **30 dni** od zmiany jest renderowana publicznie w nawiasie: np. `Nowe Imię Nazwisko (Stare Imię Nazwisko)`. Po 30 dniach stara nazwa znika z publicznego renderowania (wszystkie widoki: profil, metadane stron, historia, rewizje, diff, ostatnie zmiany, listy i indeksy).
- Powrót do własnej aktywnej historycznej nazwy usuwa jej stary wpis historii, więc nazwa nie pojawia się podwójnie w nawiasach. Wygasłe wpisy historii są usuwane leniwie przy okazji zmiany nazwy; zwykły odczyt nie modyfikuje plików autora.
- `author_id`, passkeys, autorstwo stron i rewizji, statystyki oraz linki `/author/{id}` pozostają bez zmian. Inicjały awatara liczone są wyłącznie z bieżącej nazwy.
- Ograniczenie RODO/prywatności: 30-dniowy okres dotyczy publicznego renderowania przez Mobiki. Kopie zapasowe, logi, snapshoty i historia Git mogą nadal zawierać starą nazwę — trzeba je usunąć lub wygasnąć osobno.

## MCP (Model Context Protocol)

Mobiki udostępnia zdalny serwer MCP dla agentów i klientów AI pod tym samym adresem co wiki:

- **Endpoint**: `POST {base_url}/mcp` (Streamable HTTP, JSON-RPC 2.0, bezstanowy — każdy request autoryzowany nagłówkiem `Authorization: Bearer <token>`; bez cookies i CSRF; `Cache-Control: no-store`; `GET`/`DELETE` zwracają `405`).
- **Tokeny**: zalogowany autor generuje osobne tokeny w profilu w sekcji **MCP access** (`/author/{id}`). Format `mobiki_mcp_<id>_<secret>`; plaintext jest pokazywany tylko raz (wraz z przykładowym configiem klienta), a na dysku w `authors/<author_id>.json` (`mcp_tokens`) zapisywany jest wyłącznie SHA-256 (`token_hash`) i metadane. Tokeny przeżywają restart, nie mają TTL — unieważnia się je ręcznie przyciskiem **Revoke** (`POST /api/mcp/tokens/{id}/revoke`), co działa natychmiast. Tokeny działają jak hasła: chroń je, nie commituj i nie udostępniaj.
- **API tokenów** (sesja autora + CSRF dla POST):
  - `GET /api/mcp/tokens` — lista metadanych tokenów (`id`, `name`, `prefix`, `scopes`, `created_at`, `last_used_at`) bez hashy i plaintextu,
  - `POST /api/mcp/tokens` JSON `{"name": "opcjonalna etykieta", "scopes": ["search", "edit"]}` → `201` z jednorazowym `token`, metadanymi i `config_snippet` (URL `{base_url}/mcp` + `Authorization: Bearer <token>`),
  - `POST /api/mcp/tokens/{id}/revoke` — trwałe unieważnienie; cudzy lub nieistniejący token → `404`.
- **Scope'y**: `search` (odczyt) i `edit` (edycja). `tools/list` zwraca tylko narzędzia dozwolone przez scope'y tokenu, a `tools/call` egzekwuje scope po stronie serwera.

| Narzędzie | Scope | Argumenty | Działanie |
|---|---|---|---|
| `get_page` | `search` | `{path}` | Tytuł, ścieżka, rewizja, daty, autor (widoczna nazwa), tagi, treść Markdown, URL. |
| `search_page` | `search` | `{query, limit?}` | Wyniki `wiki.Search` (path, title, excerpt, revision, score). |
| `index` | `search` | `{prefix?}` | Sekcje i opublikowane strony (path, title, revision, updated_at). |
| `create_page` | `edit` | `{path, title, content?, tags?}` | Tworzy i publikuje nową stronę jako autor tokenu; waliduje ścieżkę/Markdown, nadaje stabilne block ID, respektuje blokady i czyści draft/blokadę przy błędzie. |
| `edit_page` | `edit` | `{path, content, title?, tags?, expected_revision?}` | Publikuje nową rewizję pełnej treści jako autor tokenu; `expected_revision` zapobiega nadpisaniu cudzych zmian, aktywna blokada innego autora zwraca błąd. |

Narzędzia nie modyfikują autorów, tokenów ani konfiguracji i nie renderują treści jako HTML. Błędy domenowe narzędzi (np. konflikt rewizji, blokada, brak scope'a) wracają jako wynik MCP `isError: true` z czytelnym komunikatem. Profil renderuje listę tokenów serwerowo; generowanie i revoke działają także bez JavaScriptu przez formularz POST z CSRF, a `mcp.js` dodaje wywołania fetch, przycisk kopiowania i potwierdzenie revoke.

Przykładowy config klienta MCP (generowany też automatycznie w profilu):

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

Przykładowe wywołanie JSON-RPC (`initialize` / `tools/list` / `tools/call`):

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

**Wytyczne dla agentów**: `initialize.instructions` (niezależne od tokenu/scope'ów, bez sekretów) oraz opisy narzędzi przekazują modelom zasady „value over volume” — pisz zwięźle i wartościowo, bez waty i powtórzeń; przed edycją wywołaj `get_page` i zachowaj głos, ton, terminologię, język, strukturę nagłówków i formatowanie autora; zmieniaj tylko to, co konieczne; unikaj duplikacji, sprawdzaj konwencje wiki przez `search_page`/`index`/`get_page`, używaj wiki-linków, nie wymyślaj faktów i używaj `expected_revision`.

W produkcji używaj HTTPS (token w nagłówku nie jest szyfrowany bez TLS). Backup katalogu danych (w tym `authors/`) zachowuje hashe tokenów, ale nie odzyska plaintextu — zgubiony token trzeba unieważnić i wygenerować nowy. Ścieżka top-level `mcp` jest zarezerwowana i nie może być ścieżką strony.

## Wyszukiwanie, backlinks i statystyki

Indeksy w pamięci RAM są budowane przy starcie z plików stron i rewizji oraz aktualizowane po każdej publikacji/restore:

- wyszukiwanie pełnotekstowe (tokeny Unicode, ranking tytuł > treść, AND),
- backlinks (wiki-linki i linki wewnętrzne, w tym usuwanie nieaktualnych linków),
- lista ostatnio zmienionych i losowa strona,
- statystyki wkładu autorów liczone tylko z opublikowanych rewizji: utworzone bloki, unikalne edytowane bloki, opublikowane zmiany bloków, aktualnie obecne bloki; puste zmiany są pomijane, a usunięte bloki pozostają w historii wkładu.

## Zmiany poza aplikacją i backup

Pliki można edytować ręcznie, ale Mobiki nie monitoruje ich w czasie rzeczywistym. Po zmianach zewnętrznych zrestartuj aplikację lub wywołaj uwierzytelniony `POST /api/reindex` (ręczne odświeżenie indeksów). Uszkodzone strony są raportowane jako błąd danych zamiast po cichu nadpisywane lub traktowane jak nieistniejące.

Git jest opcjonalnym mechanizmem backupu i nie jest wymagany do działania. Historia rewizji Mobiki działa niezależnie od Git. Nie commituj sekretów, sesji ani katalogu `indexes/` (cache), jeśli nie chcesz go w historii; `indexes/` można zawsze odbudować. Katalog `drafts/` zawiera niepublikowane szkice — zdecyduj świadomie, czy chcesz go backupować.

## PWA

Aplikacja dostarcza manifest i service worker, które cache'ują wyłącznie statyczne zasoby (`/static/...`, ikony, manifest). Service worker nie cache'uje HTML stron, API, assetów, draftów ani odpowiedzi zależnych od sesji. Pełny offline editing nie jest częścią MVP.

## Testy i rozwój

```sh
go test ./...
go test -race ./internal/storage/... ./internal/index/... ./internal/auth/... ./internal/wiki/... ./web/...
go vet ./...
npm test
npm run build:editor
```

lub `make test`, `make test-race`, `make vet`, `make build-editor`.

## Architektura

```text
cmd/mobiki/          punkt wejścia, konfiguracja, graceful shutdown
internal/config/     konfiguracja (w tym SEO) i inicjalizacja katalogu danych
internal/seo/        czysta logika metadanych SEO (tekst z Markdown, description, keywords, canonical)
internal/og/         deterministyczny generator SVG kart Open Graph (1200×630)
internal/model/      wspólny model danych (strony, rewizje, drafty, dokument)
internal/fsutil/     normalizacja ścieżek, SafeJoin, atomowy zapis + fsync
internal/markdown/   parser/serializer kanonicznego Markdownu, bezpieczny renderer
internal/storage/    snapshoty stron, manifesty, rewizje, drafty
internal/assets/     walidowany lokalny store assetów
internal/index/      indeksy RAM: strony, search, backlinks, statystyki
internal/auth/       autorzy, WebAuthn/passkeys, sesje, CSRF, rate limiting
internal/wiki/       blokady, autosave, publikowanie, restore, spójność indeksów
web/                 handlery HTTP, szablony html/template, statyki/PWA, edytor
```

## Zakres MVP i świadome decyzje

Zaimplementowano funkcje z sekcji 22 `concept.md`: serwer HTTP w Go i `html/template`, responsywny layout, Alpine.js, PWA, filesystem-first storage, strukturę stron, Markdown + JSON, tworzenie/odczyt/edycję/publikowanie stron, historię i restore rewizji, WebAuthn/passkeys, autorów, blokady edycji, autosave draftów, wyszukiwanie, backlinks, recent, random, statystyki autorów, assety, bezpieczne renderowanie treści, serwer MCP z tokenami per autor i odbudowę indeksów po restarcie.

Świadome decyzje/ograniczenia MVP:

- brak współbieżnej edycji, WebSocketów, CRDT, prywatnych stron, ról, komentarzy, lajków, reputacji, gamifikacji, wielu instancji w procesie, S3, pełnego offline, pluginów i funkcji domenowych;
- blokady edycji są ulotne (in-memory), zgodnie z `concept.md`;
- sesje są ulotne (restart wylogowuje), a sekrety nie są zapisywane na dysku;
- edytor obsługuje podstawowy zestaw bloków z sekcji 7.1; cytaty i elementy listy są ograniczone do jednego akapitu, aby zagwarantować bezstratny round-trip.
