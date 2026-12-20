## Po co jest ta wiki

Mobiki to wspólna baza wiedzy. Wszystkie opublikowane strony są publiczne, a zalogowani autorzy mogą je współtworzyć. Autorstwo i statystyki pokazują wkład poszczególnych osób, dlatego szanuj pracę innych: nie kasuj cudzych fragmentów bez powodu, rozwijaj istniejące treści i sprawdzaj historię zmian.

Zasady współpracy, konto i zmianę nicku opisuje strona [[warunki]].

## Poruszanie się po wiki

- **Wyszukiwarka** — pole w nagłówku lub strona [wyszukiwania](/search) przeszukuje tytuły i treść opublikowanych stron.
- **[Indeks](/index)** — pełna lista stron pogrupowana w sekcje.
- **[Ostatnie zmiany](/recent)** — strony uporządkowane według czasu ostatniej publikacji.
- **[Losowa strona](/random)** — szybki skok do przypadkowej strony.
- **[On this day](/on-this-day)** — strony związane z dzisiejszą datą.
- **Sekcje i breadcrumbs** — strony są grupowane po prefiksach ścieżek, a okruszki pokazują drogę do bieżącej strony.
- **Backlinki „Linked from”** — na dole strony widać, które strony linkują do bieżącej.
- **Profil autora** — link przy autorze prowadzi do `/author/<id>` ze statystykami wkładu i ostatnio zmienionymi stronami.

## Edytor i format Markdown

Edytor obsługuje czytelny Markdown z ograniczonym, bezpiecznym zestawem bloków. Pasek narzędzi zawiera ikony najczęstszych operacji, a renderowanie nigdy nie interpretuje surowego HTML ani skryptów.

Dostępne elementy to nagłówki H1–H3, akapity, **pogrubienie**, *kursywa*, linki zewnętrzne i wewnętrzne, linki wiki, listy wypunktowane i numerowane, cytaty, bloki kodu, linia pozioma, obrazy i załączniki oraz wideo (adres URL lub osadzenie obsługiwanego dostawcy albo zwykły link zewnętrzny).

Przykład składni:

```markdown
# Nagłówek H1
## Nagłówek H2
### Nagłówek H3

Akapit z **pogrubieniem**, *kursywą* i [linkiem](https://example.com).

Link do innej strony: [[jak-korzystac]]

- element listy
1. element listy numerowanej

> Cytat
```

Blok kodu zapiszesz trzema backtickami, opcjonalnie z nazwą języka:

```go
fmt.Println("Blok kodu")
```

Linia pozioma to osobna linia z trzema myślnikami:

---

## Praca nad stroną

- **Autosave** — edytor regularnie zapisuje draft; niepublikowane zmiany nie są widoczne publicznie.
- **Blokada edycji** — w danym momencie stronę może edytować jedna osoba; blokada wygasa po bezczynności i jest zwalniana po publikacji.
- **Świadome publikowanie** — dopiero publikacja tworzy nową rewizję i aktualizuje indeksy; przed publikacją warto sprawdzić podgląd.
- **Historia rewizji i diff** — każdą zmianę można obejrzeć i porównać z inną wersją.
- **Przywracanie** — restore tworzy nową rewizję na podstawie starszej wersji; nie usuwa nowszych rewizji ani historii.

## Funkcje wiki

- wyszukiwanie pełnotekstowe i backlinki,
- ostatnie zmiany, losowa strona i strona „on this day”,
- statystyki wkładu autorów (utworzone i edytowane bloki),
- konto oparte na passkeyach (WebAuthn) z możliwością dodania kolejnych kluczy,
- MCP: tokeny dostępu per autor z uprawnieniami search i edit, które można unieważnić w profilu,
- PWA: instalowalna aplikacja i cache statycznych zasobów.

Więcej o zasadach i zmianie nicku przeczytasz w [[warunki]].

## Wersjonowanie i backupy

Każda publikacja to niezmienna rewizja z zachowanym autorstwem i stabilnymi identyfikatorami bloków. Starsze wersje można oglądać, porównywać (diff) i przywracać; przywrócenie tworzy nową rewizję, dzięki czemu nic nie znika z historii.

Opcjonalnie administrator może prowadzić kopie zapasowe danych, np. przez Git lub restic. Szczegóły opisuje dokumentacja w repozytorium: [backup](https://github.com/worotyns/mobiki/blob/main/docs/pl/BACKUP.md) oraz [Git backup](https://github.com/worotyns/mobiki/blob/main/docs/pl/GIT_BACKUP.md). Pamiętaj, że kopie zapasowe i logi mogą przechowywać starsze wersje treści i nazw.
