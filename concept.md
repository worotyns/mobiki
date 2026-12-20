# Mobiki — pełny koncept projektu

> **Status (1.0 RC / MVP):** Ten dokument opisuje pierwotny koncept projektu (po polsku). Aktualny stan funkcji, konfigurację i instrukcję uruchomienia opisuje angielski [`README.md`](README.md); licencja: [`LICENSE`](LICENSE) (MIT).

## 1. Cel projektu

Mobiki to lekkie, mobilne, self-hostowane oprogramowanie do tworzenia i prowadzenia wiki ogólnego przeznaczenia.

Ma być prostym silnikiem wiki, który można wykorzystać do różnych celów: dokumentacji, bazy wiedzy, wiki społeczności, wiki miejskiego, katalogu informacji czy prywatnego projektu dokumentacyjnego.

Mobiki nie powinno być przywiązane do żadnej konkretnej dziedziny. Nie może mieć w swoim core pojęć takich jak miasto, dzielnica, ulica, miejsce czy wydarzenie. Takie funkcjonalności mogą w przyszłości powstawać jako rozszerzenia.

Najważniejsze założenia:

- prostota,
- mobilność,
- szybkość działania,
- łatwe self-hostowanie,
- czytelne i trwałe dane,
- brak zbędnej infrastruktury,
- łatwa możliwość backupu,
- otwarty model edycji treści,
- minimalna liczba zależności,
- długoterminowa utrzymywalność projektu.

Mobiki powinno być małym, samodzielnym serwerem, który można uruchomić na VPS-ie, domowym serwerze, Raspberry Pi lub podobnym urządzeniu.

## 2. Filozofia produktu

Mobiki jest przede wszystkim silnikiem wiki, a nie platformą społecznościową.

Nie należy dodawać funkcji tylko dlatego, że występują w popularnych serwisach społecznościowych lub rozbudowanych systemach CMS.

Nie planujemy:

- prywatnych stron,
- prywatnych workspace'ów,
- rozbudowanego systemu ról i uprawnień,
- lajków,
- followersów,
- komentarzy jako osobnego systemu społecznościowego,
- streaków,
- reputacji,
- punktów za aktywność,
- mechanizmów gamifikacji,
- rozbudowanego workflow redakcyjnego,
- edycji wielu użytkowników w czasie rzeczywistym,
- współdzielenia kursora,
- CRDT,
- WebSocketów jako podstawy działania aplikacji.

Wiki ma być otwartym zbiorem stron, które można czytać i rozwijać.

### Podstawowy model dostępu

- Każdy może czytać publiczne strony.
- Każdy uwierzytelniony autor może tworzyć nowe strony.
- Każdy uwierzytelniony autor może edytować dowolną istniejącą stronę.
- Edycja strony jest chroniona prostym mechanizmem blokady.
- Nie ma prywatnych stron ani własności stron przypisanej do konkretnego autora.

Autorstwo służy identyfikacji wkładu w treść i historii zmian, a nie ograniczaniu dostępu.

## 3. Główne założenia techniczne

Preferowany stack:

| Obszar | Technologia |
|---|---|
| Backend | Go |
| HTTP | `net/http` lub bardzo lekki router |
| Renderowanie HTML | `html/template` |
| Interakcje frontendowe | Alpine.js |
| Edytor treści | Tiptap / ProseMirror |
| Format treści | Markdown |
| Metadane | JSON |
| Storage | lokalny filesystem |
| Uwierzytelnianie | WebAuthn / Passkeys |
| Frontend | HTML, CSS, Alpine.js |
| Aplikacja mobilna | PWA |
| Wyszukiwanie | indeks w pamięci RAM |
| Backup | opcjonalnie Git |
| Assety | lokalny filesystem |

Nie należy stosować ciężkiego frameworka frontendowego.

Nie używać React, Next.js ani architektury SPA.

Aplikacja powinna korzystać z klasycznego modelu:

1. Użytkownik otwiera URL.
2. Serwer Go obsługuje żądanie.
3. Serwer pobiera dane.
4. Serwer renderuje HTML.
5. Przeglądarka otrzymuje gotową stronę.
6. Alpine.js obsługuje niewielkie interakcje.

Strony muszą być czytelne bez JavaScriptu.

JavaScript jest ulepszeniem doświadczenia użytkownika, a nie warunkiem dostępu do treści.

## 4. Architektura aplikacji

Mobiki powinno być jedną aplikacją uruchamianą jako pojedynczy proces.

Podstawowe komponenty:

- HTTP server,
- router,
- renderer HTML,
- system uwierzytelniania,
- system autorów,
- system stron,
- system edycji,
- system blokad,
- system rewizji,
- filesystem storage,
- indeksy wyszukiwania,
- indeksy linków wewnętrznych,
- system assetów,
- PWA.

W pierwszej wersji nie budować mikroserwisów ani rozproszonej architektury.

### Podstawowy przepływ

```text
Browser
   |
   v
HTTP Server (Go)
   |
   +-- Router
   |
   +-- Authentication
   |
   +-- Page Service
   |      |
   |      +-- Filesystem Storage
   |      +-- Page Index
   |      +-- Search Index
   |      +-- Backlinks Index
   |
   +-- Editor Service
   |      |
   |      +-- Drafts
   |      +-- Page Locks
   |      +-- Publishing
   |      +-- Revisions
   |
   +-- Author Service
   |
   +-- HTML Templates
```

Warstwa HTTP nie powinna bezpośrednio zarządzać plikami. Operacje na danych powinny przechodzić przez odpowiednie serwisy i warstwę storage.

## 5. Model danych i przechowywanie

### Główna decyzja architektoniczna

Mobiki jest filesystem-first.

Filesystem jest podstawowym i autorytatywnym źródłem danych.

Nie używać SQLite jako podstawowej bazy danych.

Dane mają być przechowywane w zwykłych plikach, które można:

- przeglądać bez specjalnego oprogramowania,
- kopiować,
- archiwizować,
- wersjonować w Git,
- edytować zewnętrznymi narzędziami,
- odtwarzać po awarii aplikacji.

Aplikacja może utrzymywać indeksy w RAM oraz cache na dysku, ale indeksy nie są źródłem prawdy.

### Proponowana struktura katalogów

```text
/data/
├── config.json
│
├── authors/
│   ├── author-abc.json
│   ├── author-def.json
│   └── ...
│
├── pages/
│   ├── getting-started/
│   │   ├── page.md
│   │   ├── page.json
│   │   └── revisions/
│   │       ├── 000001/
│   │       │   ├── page.md
│   │       │   └── page.json
│   │       └── 000002/
│   │           ├── page.md
│   │           └── page.json
│   │
│   ├── topics/
│   │   └── example/
│   │       ├── page.md
│   │       ├── page.json
│   │       └── revisions/
│   │
│   └── ...
│
├── assets/
│   ├── images/
│   ├── audio/
│   ├── video/
│   └── attachments/
│
├── drafts/
│
├── indexes/
│   ├── pages.json
│   ├── search.json
│   ├── backlinks.json
│   └── authors.json
│
└── .gitignore
```

Każda strona ma swój katalog.

Nie należy budować całej aplikacji na podstawie jednego dużego pliku JSON.

### 5.1. Plik `page.md`

Zawiera treść strony w Markdown.

Markdown powinien być możliwie standardowy i czytelny dla człowieka.

Przykład:

```markdown
# Getting started

This is an example wiki page.

## Introduction

Mobiki is a lightweight wiki engine.

You can link to another page using [[another-page]].

## Features

- Simple
- Fast
- Self-hosted
```

Treść nie powinna zawierać binarnych assetów ani dużych zakodowanych danych.

Obrazy i inne pliki są przechowywane osobno i wskazywane przez referencje.

### 5.2. Plik `page.json`

Zawiera metadane strony.

Przykładowy model:

```json
{
  "schema_version": 1,
  "page_id": "page-unique-id",
  "path": "getting-started",
  "title": "Getting started",
  "created_at": "2026-01-01T12:00:00Z",
  "updated_at": "2026-01-02T12:00:00Z",
  "created_by": "author-abc",
  "updated_by": "author-def",
  "published_revision": 2,
  "tags": [],
  "blocks": [
    {
      "id": "block-001",
      "type": "heading",
      "created_by": "author-abc",
      "created_at": "2026-01-01T12:00:00Z",
      "updated_by": "author-abc",
      "updated_at": "2026-01-01T12:00:00Z"
    }
  ],
  "assets": []
}
```

To przykład koncepcyjny. Dokładny schemat powinien być dostosowany do faktycznego modelu edytora.

Metadane powinny obejmować:

- stabilny identyfikator strony,
- aktualną ścieżkę URL,
- tytuł,
- datę utworzenia,
- datę ostatniej aktualizacji,
- autora utworzenia,
- autora ostatniej aktualizacji,
- numer opublikowanej rewizji,
- tagi,
- identyfikatory bloków,
- autorstwo bloków,
- referencje do assetów,
- wersję schematu danych.

### 5.3. Relacja Markdown i JSON

Preferowany kierunek:

- `page.md` przechowuje treść strony,
- `page.json` przechowuje metadane i informacje strukturalne.

Markdown jest przeznaczony do ręcznego czytania, Git diffów i edycji poza aplikacją.

JSON jest przeznaczony do danych, których nie da się wygodnie lub jednoznacznie przechowywać w Markdown.

Istotne wymaganie: edytor Tiptap/ProseMirror musi zachowywać pełną zgodność pomiędzy importem i eksportem.

Nie może wystąpić sytuacja, w której:

1. Dokument zostaje otwarty w edytorze.
2. Edytor importuje Markdown.
3. Użytkownik niczego nie zmienia.
4. Dokument zostaje zapisany.
5. Część danych znika lub zmienia znaczenie.

Należy zapewnić round-trip fidelity.

Jeżeli standardowy Markdown nie wystarcza do zapisania konkretnego elementu, należy zastosować jawne rozszerzenie Markdown lub dyrektywę.

Przed ostatecznym wyborem formatu należy przygotować testy round-trip obejmujące wszystkie wspierane typy bloków.

Jeżeli nie da się zapewnić bezstratnego round-tripu, należy rozważyć JSON jako kanoniczny format dokumentu, a Markdown jako format eksportowy.

Nie wolno poświęcać integralności danych dla wygody ręcznej edycji.

## 6. System stron

Każda strona ma:

- stabilny `page_id`,
- unikalną ścieżkę,
- tytuł,
- treść,
- metadane,
- historię rewizji,
- listę autorów zmian,
- opcjonalne tagi,
- linki do innych stron.

Strona jest identyfikowana przez swoją ścieżkę URL, ale jej `page_id` pozostaje stabilny także po zmianie ścieżki.

Zmiana URL nie powinna oznaczać utworzenia nowej strony.

### 6.1. Routing

Przykładowe adresy:

```text
/
/getting-started
/topics/example
/recent
/random
/search?q=example
/author/author-abc
```

Jeden host i ścieżki URL.

Jedna instancja Mobiki obsługuje jedno wiki w pierwszej wersji.

Architektura nie powinna jednak uniemożliwiać przyszłego wprowadzenia wielu przestrzeni lub instancji wiki.

### 6.2. Nieistniejące strony

Każdy URL może potencjalnie reprezentować stronę.

Jeżeli użytkownik otworzy nieistniejący URL, aplikacja powinna pokazać ekran:

**Create this page**

GET nigdy nie tworzy strony automatycznie.

Strona powstaje dopiero po świadomej akcji użytkownika.

Należy odróżniać:

- stronę istniejącą,
- stronę nieistniejącą,
- stronę istniejącą, ale niedostępną z powodu błędu,
- nieprawidłowy URL.

## 7. Edytor treści

Edytor powinien korzystać z Tiptap/ProseMirror.

Nie należy tworzyć własnego edytora tekstu ani własnego silnika historii edycji.

Tiptap/ProseMirror ma obsługiwać:

- edycję treści,
- zaznaczanie,
- formatowanie,
- undo,
- redo,
- obsługę bloków,
- podstawowe operacje tekstowe.

Edytor powinien być ładowany tylko na ekranie edycji.

Pozostała część aplikacji nie potrzebuje ciężkiego JavaScriptu.

### 7.1. Wspierane elementy treści

Podstawowy zestaw:

- paragraph,
- heading H1,
- heading H2,
- heading H3,
- bold,
- italic,
- links,
- ordered list,
- unordered list,
- blockquote,
- image,
- video embed,
- divider,
- code block.

Nie należy od razu tworzyć rozbudowanego systemu bloków.

Nowe typy elementów powinny być dodawane dopiero wtedy, gdy istnieje konkretna potrzeba.

### 7.2. Bloki

Każdy blok powinien mieć stabilny identyfikator.

Przykładowe metadane bloku:

```json
{
  "id": "block-001",
  "type": "paragraph",
  "created_by": "author-abc",
  "created_at": "2026-01-01T12:00:00Z",
  "updated_by": "author-def",
  "updated_at": "2026-01-02T12:00:00Z"
}
```

Identyfikatory bloków są istotne dla:

- historii zmian,
- autorstwa,
- statystyk wkładu,
- porównywania rewizji,
- potencjalnego przyszłego rozwoju systemu.

Usunięcie bloku nie powinno powodować usunięcia jego historii z wcześniejszych rewizji.

### 7.3. Bezpieczeństwo renderowania

Treść użytkownika nigdy nie może być traktowana jako zaufany HTML.

Serwer musi:

- walidować strukturę dokumentu,
- sanitizować dane,
- bezpiecznie renderować HTML,
- blokować dowolny JavaScript,
- blokować niebezpieczne SVG,
- kontrolować dozwolone typy embedów,
- kontrolować adresy URL,
- uniemożliwiać wstrzykiwanie skryptów.

Nie wolno umożliwiać publikowania dowolnego HTML lub JavaScriptu.

## 8. Drafty, autosave i publikowanie

Należy wyraźnie oddzielić:

1. historię edycji w edytorze,
2. roboczy draft,
3. opublikowaną treść,
4. immutable revisions.

### 8.1. Autosave

Autosave zapisuje draft, a nie publiczną wersję strony.

Proponowane zachowanie:

- debounce 1–2 sekundy,
- zapis po rzeczywistej zmianie dokumentu,
- możliwość odzyskania draftu po odświeżeniu strony,
- draft nie jest widoczny publicznie,
- publikacja następuje dopiero po jawnej akcji użytkownika.

### 8.2. Publikowanie

Publikowanie jest świadomą operacją.

Przy publikacji należy:

1. Sprawdzić autora i ważność blokady.
2. Sprawdzić token blokady.
3. Sprawdzić oczekiwaną wersję strony.
4. Zweryfikować draft.
5. Utworzyć immutable revision.
6. Zaktualizować opublikowaną treść.
7. Zwiększyć numer rewizji.
8. Zaktualizować indeksy.
9. Zwolnić blokadę.

Operacja publikowania musi być odporna na konflikt wersji i nie może częściowo opublikować dokumentu.

### 8.3. Historia rewizji

Każda opublikowana wersja strony jest niezmiennym snapshotem.

Rewizje powinny zawierać kompletny stan strony, w tym odpowiednie metadane.

Przykład:

```text
revisions/
├── 000001/
│   ├── page.md
│   └── page.json
├── 000002/
│   ├── page.md
│   └── page.json
└── 000003/
    ├── page.md
    └── page.json
```

Przywrócenie starej rewizji nie usuwa nowszych rewizji.

Restore tworzy nową rewizję opartą na wybranym wcześniejszym stanie.

## 9. Bezpieczny zapis danych na filesystemie

Zapis dwóch plików (`page.md` i `page.json`) nie może być traktowany jako atomowa operacja.

Samo wykonanie `rename` dla jednego pliku nie gwarantuje spójności całej strony.

Należy zastosować mechanizm publikowania całego snapshotu.

Preferowany schemat:

1. Przygotować kompletny nowy stan strony.
2. Zweryfikować dane.
3. Zapisać je do katalogu tymczasowego.
4. Wykonać flush i fsync odpowiednich plików.
5. Zapisać komplet metadanych.
6. Atomowo przełączyć aktywną wersję strony przez wersjonowany katalog lub manifest.
7. Zaktualizować indeksy RAM.

Możliwe rozwiązanie:

```text
pages/
└── getting-started/
    ├── versions/
    │   ├── version-000001/
    │   ├── version-000002/
    │   └── version-000003/
    │
    └── current.json
```

`current.json` wskazuje aktywną wersję.

Alternatywnie można zastosować odpowiednio zaprojektowaną strukturę katalogów, która umożliwia atomową podmianę aktywnego snapshotu.

Dokładny mechanizm powinien być dobrany z uwzględnieniem zachowania `rename`, fsync i katalogów na wspieranych systemach plików.

### Wymagania

- Brak częściowo zapisanych stron.
- Brak sytuacji, w której Markdown pochodzi z jednej rewizji, a JSON z innej.
- Zapis strony serializowany per page.
- Obsługa awarii procesu w trakcie publikowania.
- Możliwość odzyskania poprzedniego poprawnego stanu.
- Indeksy aktualizowane dopiero po zatwierdzeniu publikacji.

## 10. System blokad edycji

Nie implementować współbieżnej edycji w czasie rzeczywistym.

Jedna strona może mieć jednego aktywnego edytora.

### Założenia

- Lock przypisany do strony i autora.
- Lock posiada losowy token.
- Serwer przechowuje hash tokenu.
- Lock ma TTL 15 minut od ostatniej rzeczywistej zmiany dokumentu.
- Heartbeat co około 60 sekund.
- Sam heartbeat nie powinien bezwarunkowo przedłużać TTL.
- Odrzucone muszą być zapisy po wygaśnięciu locka.
- Odrzucone muszą być spóźnione autosave'y ze starej sesji.
- Zapis wymaga poprawnego tokenu i wersji draftu.

Lock powinien zabezpieczać przed sytuacją, w której dwóch autorów przypadkowo nadpisuje sobie zmiany.

### Zachowanie po restarcie

W pierwszej wersji można unieważniać wszystkie aktywne locki po restarcie aplikacji.

Nie trzeba persystować blokad w plikach.

To prostsze rozwiązanie dla pojedynczej instancji Mobiki.

Locki aplikacyjne są niezależne od mechanizmu blokowania plików.

## 11. Autorzy i uwierzytelnianie

Uwierzytelnianie powinno korzystać z WebAuthn / Passkeys.

Nie budować systemu haseł, jeśli nie jest to konieczne.

### Model autora

Przykładowy plik:

```json
{
  "author_id": "author-abc",
  "display_name": "Example Author",
  "created_at": "2026-01-01T12:00:00Z",
  "credentials": []
}
```

`author_id` jest stabilnym, losowym identyfikatorem.

`display_name` jest publicznym pseudonimem.

Nazwa wyświetlana nie jest identyfikatorem konta.

Jeden autor może mieć wiele passkeys.

### Bezpieczeństwo

- WebAuthn,
- secure cookies,
- HttpOnly,
- SameSite,
- ochrona CSRF,
- rate limiting,
- walidacja origin i RP ID,
- bezpieczne zarządzanie sesjami,
- rotacja tokenów sesyjnych,
- unieważnianie sesji.

Utrata wszystkich passkeys może oznaczać utratę konta.

Nie należy tworzyć pozornego systemu odzyskiwania konta opartego wyłącznie na publicznym pseudonimie.

Dane public key credential nie są prywatnym kluczem użytkownika, ale sesje, tokeny i sekrety aplikacji muszą być traktowane jako poufne.

## 12. Wkład autorów i statystyki

Mobiki może prezentować statystyki wkładu autorów.

Nie ma to być system reputacji ani ranking popularności.

Statystyki powinny mierzyć rzeczywisty wkład w opublikowaną treść.

Proponowane metryki:

1. Utworzone bloki — liczba bloków po raz pierwszy utworzonych i opublikowanych przez autora.
2. Unikalne edytowane bloki — liczba różnych bloków, w których autor opublikował istotną zmianę.
3. Opublikowane zmiany bloków — liczba zaakceptowanych publikacją zmian.
4. Opcjonalny łączny wskaźnik wkładu, zawsze z możliwością zobaczenia składowych.

### Zasady liczenia

- Liczyć tylko opublikowane zmiany.
- Nie liczyć autosave i draftów.
- Nie liczyć pustych i trywialnych zmian.
- Wielokrotna edycja tego samego bloku przez jednego autora może zwiększać liczbę zmian, ale nie liczbę unikalnych bloków.
- Usunięte bloki mogą nadal liczyć się do historycznego wkładu.
- Usunięte bloki nie są częścią aktualnej liczby bloków strony.
- Nie utożsamiać obecnego autora bloku z autorem całej jego historii.

Agregaty statystyk mogą być cache'owane, ale muszą być możliwe do odbudowania na podstawie źródłowych danych i rewizji.

## 13. Indeksy i wyszukiwanie

Nie potrzebujemy SQLite tylko po to, aby realizować wyszukiwanie.

W pierwszej wersji indeksy powinny być przechowywane w pamięci RAM.

Podczas startu aplikacji:

1. Skanowanie katalogu `pages`.
2. Odczyt metadanych.
3. Odczyt treści lub odpowiednich fragmentów.
4. Budowa indeksu stron.
5. Budowa indeksu tytułów.
6. Budowa indeksu wyszukiwania.
7. Budowa indeksu backlinks.
8. Budowa statystyk autorów.

Przykładowa struktura:

```go
type WikiIndex struct {
    Pages      map[string]*Page
    Titles     map[string][]string
    Search     map[string][]string
    Backlinks  map[string][]string
    Authors    map[string]*AuthorStats
    Categories map[string][]string
}
```

To model koncepcyjny. Implementacja powinna być dostosowana do faktycznej struktury danych.

### Aktualizacja indeksów

Po publikacji strony:

- zaktualizować indeks tej strony,
- zaktualizować jej linki wychodzące,
- zaktualizować backlinks stron, do których prowadzą linki,
- zaktualizować statystyki autora,
- zaktualizować indeks wyszukiwania.

Nie należy przebudowywać wszystkich indeksów po każdej edycji.

### Cache na dysku

Indeksy mogą być opcjonalnie zapisywane w katalogu `indexes`.

Przy starcie aplikacja może spróbować wykorzystać istniejące indeksy, jeżeli są aktualne.

W przeciwnym wypadku odbudowuje je ze źródłowych plików.

Usunięcie całego katalogu `indexes` nie może powodować utraty danych.

### Duże wiki

Nie zakładać, że cała treść wszystkich stron zawsze musi być trzymana w RAM.

Dla większych zbiorów można przechowywać w pamięci:

- identyfikatory,
- ścieżki,
- tytuły,
- metadane,
- tokeny indeksu,
- informacje o linkach.

Pełną treść można doczytywać z filesystemu na żądanie.

## 14. Zmiany poza aplikacją

Ponieważ filesystem jest źródłem prawdy, użytkownik może ręcznie edytować pliki poza aplikacją.

Należy jednak zdefiniować zachowanie aplikacji w takiej sytuacji.

W pierwszej wersji:

- aplikacja nie musi monitorować każdego pliku w czasie rzeczywistym,
- zmiany zewnętrzne powinny być wykrywane podczas restartu,
- można udostępnić ręczną procedurę odświeżenia indeksów,
- nie wolno bez ostrzeżenia nadpisywać zewnętrznych zmian,
- przy wykryciu niespójności aplikacja powinna zgłosić problem zamiast zgadywać poprawny stan.

W przyszłości można dodać filesystem watcher.

Nie należy uzależniać poprawności systemu od jego działania.

## 15. Assety

Obrazy, pliki audio, video i załączniki powinny być przechowywane osobno od treści strony.

Dokument zawiera tylko referencje do assetów.

Przykładowa struktura:

```text
assets/
├── images/
├── audio/
├── video/
└── attachments/
```

Ważne wymagania:

- stabilne identyfikatory assetów,
- walidacja typów plików,
- ograniczenia rozmiaru,
- bezpieczne nazwy,
- kontrola MIME type,
- brak wykonywania przesłanych plików,
- brak base64 w treści Markdown,
- możliwość przyszłego użycia S3-compatible storage.

Pierwsza wersja powinna korzystać z lokalnego filesystemu.

Nie implementować abstrakcji wielu backendów storage bez konkretnej potrzeby.

## 16. Git i backup

Git jest opcjonalnym mechanizmem backupu i wersjonowania plików.

Nie jest częścią runtime aplikacji.

Mobiki nie powinno wymagać Git do działania.

Zalety Git:

- czytelna historia zmian,
- możliwość backupu,
- łatwe porównywanie Markdown,
- możliwość synchronizacji repozytorium,
- łatwy eksport danych.

Nie należy jednak traktować Git jako jedynego systemu historii rewizji.

Historia rewizji w Mobiki musi działać niezależnie od Git.

### Ważne zasady

- Nie commitować tokenów sesyjnych.
- Nie commitować sekretów aplikacji.
- Nie commitować tymczasowych danych.
- Nie commitować niepotrzebnych cache.
- Rozważyć osobne traktowanie dużych assetów.
- Backup powinien być spójny z aktualnie opublikowanymi danymi.

Przykładowy `.gitignore`:

```gitignore
# Runtime
*.log
*.pid

# Secrets
.env
secrets/
sessions/

# Temporary data
tmp/
temp/
*.tmp

# Cache
cache/
```

Należy dostosować `.gitignore` do faktycznej struktury danych.

## 17. PWA i mobile-first

Mobiki powinno być projektowane przede wszystkim z myślą o urządzeniach mobilnych.

Wymagania:

- responsywny layout,
- czytelna typografia,
- odpowiednie odstępy,
- wygodne przyciski,
- prosty formularz edycji,
- dobra obsługa klawiatury ekranowej,
- niewielka liczba interakcji,
- szybkie ładowanie,
- dostępność bez JavaScriptu.

PWA powinno umożliwiać:

- instalację aplikacji,
- ikonę na ekranie głównym,
- odpowiednie zachowanie na urządzeniach mobilnych,
- podstawowe cache zasobów statycznych.

Nie implementować pełnego offline editing w MVP.

Nie cache'ować bezrefleksyjnie prywatnych danych sesyjnych ani draftów w service workerze.

## 18. Interfejs użytkownika

Interfejs ma być minimalistyczny i funkcjonalny.

Najważniejsze ekrany:

- strona główna,
- strona wiki,
- ekran nieistniejącej strony,
- ekran edycji,
- historia rewizji,
- wyszukiwarka,
- lista ostatnio zmienionych stron,
- losowa strona,
- profil autora,
- ekran logowania / rejestracji passkey.

Nie należy tworzyć rozbudowanego dashboardu.

Nie dodawać niepotrzebnych paneli i wykresów.

Podstawowe akcje powinny być łatwo dostępne:

- edytuj,
- utwórz stronę,
- opublikuj,
- zobacz historię,
- wyszukaj,
- przejdź do autora.

## 19. Podstawowe URL-e

Proponowana struktura:

```text
/                       Strona główna
/{page-path}            Strona wiki
/{page-path}/edit       Edycja strony
/{page-path}/history    Historia rewizji
/{page-path}/revisions/{revision}
/recent                 Ostatnio zmienione
/random                 Losowa strona
/search?q=              Wyszukiwanie
/author/{author_id}     Profil autora
/login                  Logowanie
/logout                 Wylogowanie
```

Należy uważać na konflikty pomiędzy zarezerwowanymi ścieżkami systemowymi a ścieżkami stron.

## 20. Bezpieczeństwo filesystemu

Ścieżki URL nie mogą być bezpośrednio łączone z katalogiem danych bez walidacji.

Należy zabezpieczyć aplikację przed:

- path traversal,
- `../`,
- nieprawidłowymi separatorami,
- kolizjami ścieżek,
- nadpisywaniem plików poza katalogiem danych,
- symlink attacks,
- nieprawidłowymi nazwami plików.

Identyfikatory stron i autorów powinny być generowane przez aplikację.

Ścieżka strony musi przechodzić przez jedną, centralną funkcję normalizacji i walidacji.

Nie wolno polegać na walidacji wykonywanej wyłącznie w frontendzie.

## 21. Operacje i konfiguracja

Aplikacja powinna być łatwa do uruchomienia.

Przykładowa konfiguracja:

```json
{
  "site_name": "Mobiki",
  "base_url": "https://example.com",
  "data_dir": "./data",
  "session_ttl": "168h",
  "page_lock_ttl": "15m"
}
```

Dokładny format konfiguracji może się zmienić.

Wymagania:

- jeden katalog danych,
- proste uruchomienie,
- czytelne logi,
- przewidywalne zachowanie po restarcie,
- możliwość wykonania backupu,
- brak konieczności instalowania osobnej bazy danych.

W pierwszej wersji należy założyć jeden aktywny proces aplikacji na katalog danych.

Nie należy wspierać wielu procesów zapisujących jednocześnie do tego samego katalogu.

## 22. MVP — zakres pierwszej wersji

Pierwsza wersja powinna zawierać wyłącznie funkcje potrzebne do działania podstawowego wiki.

### Core

- [ ] Serwer HTTP w Go.
- [ ] Renderowanie HTML przez `html/template`.
- [ ] Minimalny frontend.
- [ ] Alpine.js.
- [ ] Responsywny layout.
- [ ] PWA.
- [ ] Filesystem storage.
- [ ] Struktura katalogów stron.
- [ ] Markdown jako format treści, jeśli przejdzie testy round-trip.
- [ ] JSON jako format metadanych.
- [ ] System tworzenia stron.
- [ ] System odczytu stron.
- [ ] System edycji stron.
- [ ] System publikowania.
- [ ] Historia rewizji.
- [ ] Przywracanie rewizji.
- [ ] Passkeys / WebAuthn.
- [ ] System autorów.
- [ ] Blokady edycji.
- [ ] Autosave draftów.
- [ ] Wyszukiwanie.
- [ ] Indeks backlinks.
- [ ] Lista ostatnio zmienionych stron.
- [ ] Losowa strona.
- [ ] Statystyki autorów.
- [ ] Obsługa assetów.
- [ ] Bezpieczne renderowanie treści.
- [ ] Odbudowa indeksów po restarcie.

### Poza MVP

- [ ] Współbieżna edycja.
- [ ] WebSockety.
- [ ] CRDT.
- [ ] Prywatne strony.
- [ ] Zaawansowane role.
- [ ] System komentarzy.
- [ ] System lajków.
- [ ] System reputacji.
- [ ] Gamifikacja.
- [ ] Wiele instancji wiki w jednym procesie.
- [ ] Rozproszony storage.
- [ ] S3 jako backend assetów.
- [ ] Pełna obsługa offline.
- [ ] Plugin system.
- [ ] Specjalistyczne funkcje domenowe.

## 23. Wymagane testy

Agent powinien zaprojektować testy nie tylko dla funkcji aplikacji, ale przede wszystkim dla integralności danych.

### Filesystem

- [ ] Poprawny zapis strony.
- [ ] Odczyt strony po restarcie.
- [ ] Brak częściowego zapisu Markdown i JSON.
- [ ] Odporność na przerwanie procesu podczas publikowania.
- [ ] Odtworzenie poprzedniego stanu po awarii.
- [ ] Wykrywanie uszkodzonych metadanych.
- [ ] Odbudowa indeksów bez cache.
- [ ] Obsługa ręcznej zmiany plików.
- [ ] Bezpieczna normalizacja ścieżek.

### Edytor

- [ ] Import Markdown.
- [ ] Eksport Markdown.
- [ ] Round-trip bez utraty danych.
- [ ] Zachowanie ID bloków.
- [ ] Zachowanie metadanych autorstwa.
- [ ] Obsługa wszystkich wspieranych bloków.
- [ ] Undo i redo.

### Publikowanie

- [ ] Poprawna publikacja.
- [ ] Konflikt wersji.
- [ ] Wygasły lock.
- [ ] Niepoprawny token locka.
- [ ] Spóźniony autosave.
- [ ] Restore wcześniejszej rewizji.
- [ ] Publikowanie bez częściowej aktualizacji indeksów.

### Uwierzytelnianie

- [ ] Rejestracja passkey.
- [ ] Logowanie passkey.
- [ ] Wiele passkeys dla jednego autora.
- [ ] Wygaśnięcie sesji.
- [ ] Wylogowanie.
- [ ] Ochrona CSRF.
- [ ] Rate limiting.

### Indeksy

- [ ] Budowa indeksów podczas startu.
- [ ] Aktualizacja indeksów po publikacji.
- [ ] Usuwanie linków z backlinks.
- [ ] Zmiana tytułu strony.
- [ ] Zmiana ścieżki strony.
- [ ] Odbudowa indeksów po usunięciu cache.

## 24. Najważniejsze decyzje architektoniczne

Agent powinien traktować poniższe punkty jako podstawowe ograniczenia projektu:

1. **Filesystem-first.** Dane źródłowe znajdują się w plikach. Nie wprowadzaj SQLite jako domyślnej bazy.
2. **Single-process.** Jedna instancja aplikacji zarządza jednym katalogiem danych.
3. **In-memory indexes.** Indeksy są budowane podczas startu i aktualizowane po publikacji.
4. **Rebuildable cache.** Wszystkie indeksy i cache muszą być możliwe do usunięcia i odbudowania.
5. **Markdown + JSON.** Treść i metadane są rozdzielone.
6. **Round-trip fidelity.** Edytor nie może gubić danych przy imporcie i eksporcie.
7. **Atomic publishing.** Publikowanie musi zapewniać spójność całego snapshotu strony.
8. **Immutable revisions.** Opublikowane rewizje nie są nadpisywane.
9. **Simple locks.** Jedna osoba edytuje stronę w danym momencie.
10. **Explicit publishing.** Autosave nie publikuje zmian.
11. **Passkeys.** Uwierzytelnianie przez WebAuthn.
12. **No SPA.** Serwer renderuje HTML.
13. **Mobile-first.** Interfejs jest projektowany z myślą o urządzeniach mobilnych.
14. **No domain assumptions.** Core pozostaje uniwersalnym silnikiem wiki.
15. **Git optional.** Git może służyć do backupu, ale nie jest wymagany do działania.

## 25. Instrukcje dla agenta programistycznego

Nie implementuj całego systemu od razu.

Najpierw zaprojektuj strukturę projektu i model danych.

Następnie przygotuj minimalny działający szkielet aplikacji.

Zalecana kolejność prac:

1. Struktura projektu Go.
2. Konfiguracja i katalog danych.
3. Filesystem storage.
4. Model strony i metadanych.
5. Odczyt i renderowanie stron.
6. Routing i obsługa nieistniejących stron.
7. Tworzenie stron.
8. Edytor i format dokumentu.
9. Drafty i autosave.
10. Blokady edycji.
11. Publikowanie i rewizje.
12. Passkeys i autorzy.
13. Indeksy RAM.
14. Wyszukiwanie i backlinks.
15. Assety.
16. Statystyki autorów.
17. PWA.
18. Testy odporności i bezpieczeństwa.

Przed implementacją edytora należy przygotować testy round-trip dla formatu dokumentu.

Przed implementacją publikowania należy zaprojektować i przetestować mechanizm atomowej aktualizacji strony.

Nie dodawaj abstrakcji i warstw na zapas.

Nie implementuj funkcji spoza MVP bez wyraźnej potrzeby.

W przypadku wątpliwości wybieraj rozwiązanie:

- prostsze,
- łatwiejsze do utrzymania,
- możliwe do debugowania,
- odporne na awarie,
- oparte na standardowych technologiach,
- niewymagające dodatkowej infrastruktury.

**Główny cel:** stworzyć małe, szybkie, niezależne wiki, którego dane są zwykłymi plikami, które można łatwo zbackupować, przenieść, odczytać i zachować przez wiele lat.
