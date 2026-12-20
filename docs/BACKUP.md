# Backup i restore

Standardem backupu Mobiki jest **[restic](https://restic.net/)** — szyfrowane, deduplikowane repozytorium plików, które można trzymać lokalnie lub zdalnie (S3, Backblaze B2, SFTP i inne). Mobiki jest filesystem-first: źródłem prawdy są pliki w katalogu danych, a nie baza SQLite, więc backup sprowadza się do spójnego skopiowania tych plików i konfiguracji.

Ten dokument opisuje:

- co backupować, a czego nie,
- spójność danych podczas backupu na żywo,
- konfigurację repozytorium restic i hasła,
- backup przez `docker-compose.backup.yml` oraz opcjonalny skrypt `scripts/backup-restic.sh`,
- retencję i weryfikację (`forget`, `check`, `snapshots`),
- krok po kroku restore pełny oraz pojedynczej strony/rewizji,
- test restore na osobnym katalogu bez dotykania produkcji.

Opcjonalny backup z użyciem Git (auto-commit/push, zasady bezpieczeństwa) opisuje [`docs/GIT_BACKUP.md`](GIT_BACKUP.md). Git nie zastępuje backupu dużych assetów ani zaszyfrowanego repozytorium restic — to uzupełniające się opcje.

## Co backupować, a czego nie

Źródłem prawdy Mobiki jest katalog `data_dir` (domyślnie `./data`) oraz plik konfiguracji (domyślnie `config.json`, ścieżka przekazywana przez `-config`).

### Backupuj

| Ścieżka | Dlaczego |
|---|---|
| `data/pages/` | Opublikowane strony: manifesty `current.json`, niezmienne rewizje `revisions/NNNNNN/page.md` i `page.json`. To główna treść wiki. |
| `data/authors/` | Autorzy i **publiczne** credentiale WebAuthn/passkeys (`author-*.json`). Potrzebne, aby po restore użytkownicy mogli nadal logować się swoimi passkeys. Klucze prywatne nigdy nie opuszczają urządzeń użytkowników. |
| `data/assets/` | Assety: `images/`, `audio/`, `video/`, `attachments/` (pary `content` + `asset.json`). |
| `data/drafts/` | Niepublikowane szkice (`<page_id>.json`). **Opcjonalnie** — to świadoma decyzja użytkownika. Przykłady w tym dokumencie domyślnie je uwzględniają, żeby nie tracić pracy w toku; jeśli nie chcesz ich backupować, wyklucz `drafts/` (patrz niżej). |
| `config.json` (lub ścieżka z `-config`) | Konfiguracja aplikacji, w tym `base_url`, z którego wynikają RP ID/origin WebAuthn oraz domyślne `Secure` cookies. Backupuj razem z danymi lub osobno. Jeśli plik konfiguracyjny leży wewnątrz `data/`, zostanie objęty backupem katalogu danych. |

| `data/upload-jobs/` | Robocze pliki staging i statusy asynchronicznych uploadów (krótkotrwałe, wykluczone z backupu). |

Dodatkowe uwagi:

- **Opcjonalny object storage (`asset_storage.backend: "s3"`):** jeśli assety są w S3-compatible (AWS S3/R2/B2/Garage), `data/assets/` nie zawiera treści ani metadanych assetów — backupuj je mechanizmami bucketu (versioning, replikacja, lifecycle) lub osobnym backupem obiektów. Resticy nadal obejmuje strony, rewizje, autorów, szkice i `config.json`. Szczegóły, konfiguracja, worker i ograniczenia: [`docs/OBJECT_STORAGE.md`](OBJECT_STORAGE.md).
- `data/.gitignore` jest nieszkodliwy — może zostać w snapshocie.
- `data/indexes/` nie jest potrzebny w backupie; patrz niżej.
- Jeśli używasz własnej ścieżki `-config` lub `data_dir` innej niż `./data`, odpowiednio ustaw montowania w `docker-compose.backup.yml` albo zmienne `MOBIKI_CONFIG_FILE` / `MOBIKI_DATA_DIR` skryptu.

### Nie backupuj (wykluczaj)

| Ścieżka / wzorzec | Powód |
|---|---|
| `data/indexes/` | Cache indeksów (`pages.json`, `search.json`, `backlinks.json`, `authors.json`) — w pełni odbudowywalny z plików stron przy starcie (oraz przez uwierzytelniony `POST /api/reindex`). |
| `data/upload-jobs/` | Krótkotrwałe joby/staging asynchronicznych uploadów (`data/upload-jobs/staging/<job-id>.part`, statusy `ready`/`error` do 24 h). Nie backupuj; przy S3 treść assetów jest w bucketcie. |
| `data/tmp/`, `data/temp/`, `data/cache/`, `*.tmp`, `.tmp-*` | Pliki tymczasowe, staging i pozostałości zapisów. Są wykluczane z backupu. |
| `data/.env`, `data/.env.*`, `.env` w repo, `secrets/` | Sekrety i konfiguracja środowiska. Nie commituj ich i nie umieszczaj w backupie, chyba że świadomie szyfrujesz je razem z danymi w restic. |
| `data/sessions/`, `sessions/` | Sesje Mobiki żyją wyłącznie w pamięci procesu i nie są zapisywane na dysku; ewentualne katalogi to pozostałość `.gitignore`. Po restore i tak trzeba zalogować się ponownie. |
| `*.log`, `*.pid` | Logi i pliki PID. |
| Katalog repozytorium restic, `.git`, `node_modules`, źródła | Nie są częścią danych runtime Mobiki. Kod źródłowy trzymaj w Git, obraz w rejestrze, a repozytorium backupu poza repozytorium kodu. |

Nie przechowuj w repo backupu haseł restic, kluczy API S3/B2 ani hasła do SFTP. Hasło restic jest jedynym kluczem do odszyfrowania backupu — jego utrata oznacza bezpowrotną utratę danych.

## Spójność backupu

- Publikowanie strony w Mobiki jest atomowe: nowa rewizja jest przygotowywana w katalogu tymczasowym, zapisywana z `fsync`, a następnie manifest `current.json` jest podmieniany przez rename. Dzięki temu pojedyncza strona nigdy nie jest mieszanką `page.md` z jednej rewizji i `page.json` z innej.
- Backup wykonywany na żywo jest więc **crash-consistent per strona** (pomijając pliki tymczasowe `.tmp-*`/`*.tmp`). Nie jest to jednak transakcyjny snapshot całego zbioru stron: publikacje i autosave draftów zachodzące w trakcie backupu mogą znaleźć się w snapshocie w różnym stanie.
- Dla pełnej spójności całego zbioru zatrzymaj Mobiki na czas backupu (np. `docker compose stop` / `systemctl stop mobiki`, backup, start) albo uruchamiaj backup w oknie niskiego ruchu i bez równoległego publikowania/edycji.
- `drafts/` są zapisywane przez autosave; przy zatrzymanej aplikacji backup draftów jest w pełni spójny. Przy backupie na żywo traktuj szkice jako best-effort.
- Restore nie wymaga backupu `indexes/`: po starcie Mobiki indeksy są odbudowywane z plików stron i rewizji. Po restore warto usunąć `data/indexes/` (jeśli istnieje) przed startem, żeby wymusić czystą odbudowę.

## Repozytorium restic i hasło

- Restic przechowuje dane w **zaszyfrowanym** repozytorium (AES-256, treść i nazwy plików). Bez hasła repozytorium jest bezużyteczne, także dla właściciela kopii.
- Hasło restic trzymaj **poza repozytorium kodu** i poza serwerem produkcyjnym, np. w menedżerze haseł lub sejfie. Na hoście użyj pliku z uprawnieniami `600`, np. `secrets/restic-password` (katalog `secrets/` jest w `.gitignore`) lub `/etc/mobiki-restic-password`. Nie zapisuj hasła w `docker-compose.backup.yml` ani w `.env`.
- `RESTIC_PASSWORD_FILE` wskazuje plik z hasłem; skrypt dodatkowo ostrzega, gdy uprawnienia pliku nie są `600`. Alternatywnie restic akceptuje `RESTIC_PASSWORD` w środowisku lub `RESTIC_PASSWORD_COMMAND`; plik jest jednak wygodniejszy i bezpieczniejszy w systemd/cron.
- Snapshoty oznaczaj stałymi etykietami `--host mobiki --tag mobiki`. Dzięki temu `snapshots`, `forget` i `restore` można filtrować i nie pomieszać ich z innymi snapshotami w tym samym repozytorium.
- Repozytorium może być:
  - **lokalne** — katalog na innym dysku/NAS, poza katalogiem repozytorium kodu (w przykładzie compose `${RESTIC_LOCAL_PATH:-../mobiki-restic}` jest montowany jako `/repository`; skrypt przyjmuje `RESTIC_REPOSITORY=/sciezka/do/repo`),
  - **S3** — `RESTIC_REPOSITORY=s3:s3.eu-central-1.amazonaws.com/mobiki-backups` z `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_DEFAULT_REGION`,
  - **Backblaze B2** — `RESTIC_REPOSITORY=b2:mobiki-backups` z `B2_ACCOUNT_ID`, `B2_ACCOUNT_KEY`,
  - **SFTP** — `RESTIC_REPOSITORY=sftp:user@backup.example.com:/srv/restic/mobiki` z kluczem SSH i `known_hosts`.
- Dla repozytorium zdalnego używaj kluczy o minimalnych uprawnieniach (tylko dany bucket/katalog) i włącz szyfrowanie po stronie dostawcy jako dodatkową warstwę. Nie ustawiaj polityki lifecycle usuwającej obiekty szybciej niż retencja restic.
- Stosuj zasadę 3-2-1: co najmniej jedna kopia poza serwerem produkcyjnym i regularnie testowany restore.

Przykładowe dane dla repozytorium zdalnego w `.env` (skopiuj z `.env.example`, nie commituj `.env`):

```dotenv
RESTIC_REPOSITORY=s3:s3.eu-central-1.amazonaws.com/mobiki-backups
AWS_ACCESS_KEY_ID=
AWS_SECRET_ACCESS_KEY=
AWS_DEFAULT_REGION=eu-central-1
# albo B2:
# RESTIC_REPOSITORY=b2:mobiki-backups
# B2_ACCOUNT_ID=
# B2_ACCOUNT_KEY=
```

Dla SFTP w compose dodaj override montujący klucz SSH i `known_hosts` (obraz restic zawiera `openssh-client`):

```yaml
# docker-compose.backup.remote.yml — przykład, trzymaj poza repo lub bez sekretów
services:
  restic:
    environment:
      RESTIC_REPOSITORY: "sftp:user@backup.example.com:/srv/restic/mobiki"
    volumes:
      - "${HOME}/.ssh/id_ed25519:/root/.ssh/id_ed25519:ro"
      - "${HOME}/.ssh/known_hosts:/root/.ssh/known_hosts:ro"
```

Uruchamiaj z oboma plikami: `docker compose -f docker-compose.backup.yml -f docker-compose.backup.remote.yml run --rm restic ...`.

## Backup przez docker-compose

Plik `docker-compose.backup.yml` definiuje jednorazowy serwis `restic` (obraz pinowany `restic/restic:0.20.0`) z montowaniami:

- `./data` → `/data` (tylko do odczytu),
- `./config.json` → `/config.json` (tylko do odczytu; plik musi istnieć),
- `./secrets/restic-password` → `/run/secrets/restic-password` (tylko do odczytu),
- `${RESTIC_LOCAL_PATH:-../mobiki-restic}` → `/repository` (lokalne repozytorium restic),
- `${RESTIC_RESTORE_PATH:-../mobiki-restore}` → `/restore` (katalog roboczy restore).

Nie uruchamiaj tego pliku przez `up -d` — to zestaw komend jednorazowych `run --rm`.

### Przygotowanie (raz)

```sh
cp .env.example .env
cp config.example.json config.json   # jeśli jeszcze nie masz config.json
mkdir -p secrets
chmod 700 secrets
# Wygeneruj długie, losowe hasło i zapisz je TYLKO w pliku 600 + menedżerze haseł:
umask 077
openssl rand -base64 48 > secrets/restic-password
chmod 600 secrets/restic-password
```

Edytuj `.env` (domyślnie lokalne repozytorium `../mobiki-restic` lub zdalne `RESTIC_REPOSITORY`). Upewnij się, że `config.json` istnieje — `create_host_path: false` w compose sprawi, że brak pliku zakończy się czytelnym błędem zamiast utworzenia katalogu.

### Inicjalizacja repozytorium

```sh
docker compose -f docker-compose.backup.yml run --rm restic init
```

### Backup

```sh
docker compose -f docker-compose.backup.yml run --rm restic backup \
  --host mobiki --tag mobiki \
  --exclude '*.tmp' --exclude '.tmp-*' \
  --exclude /data/indexes --exclude /data/tmp --exclude /data/temp \
  --exclude /data/cache --exclude /data/sessions --exclude /data/secrets \
  --exclude /data/upload-jobs \
  --exclude /data/.env --exclude '/data/.env.*' \
  /data /config.json
```

Wzorce `/data/...` są zakotwiczone do ścieżki w kontenerze i wykluczają tylko cache/pliki tymczasowe w katalogu głównym danych — nie wykluczą przypadkiem strony o ścieżce `pages/indexes` ani `pages/tmp`. Dla porównania `--exclude indexes` bez ukośnika wykluczyłby każdy katalog o nazwie `indexes` w całym snapshocie.

Jeśli świadomie **nie** chcesz backupować szkiców, dodaj `--exclude /data/drafts` do komendy `backup`. Domyślnie `drafts/` są uwzględniane.

Wskazówka: przy dłuższych komendach możesz zdefiniować na czas sesji funkcję:

```sh
dcb() { docker compose -f docker-compose.backup.yml "$@"; }
```

### Retencja, przegląd i weryfikacja

```sh
# Retencja: 7 dziennych, 4 tygodniowe, 6 miesięcznych; prune usuwa nieużywane pakiety.
docker compose -f docker-compose.backup.yml run --rm restic forget \
  --host mobiki --tag mobiki \
  --keep-daily 7 --keep-weekly 4 --keep-monthly 6 --prune

# Lista snapshotów.
docker compose -f docker-compose.backup.yml run --rm restic snapshots --host mobiki

# Weryfikacja struktury repozytorium (szybka).
docker compose -f docker-compose.backup.yml run --rm restic check --host mobiki --tag mobiki

# Okresowo mocniejsza weryfikacja: odczyt 10% pakietów danych (lub --read-data dla 100%).
docker compose -f docker-compose.backup.yml run --rm restic check --host mobiki --tag mobiki --read-data-subset=10%
```

`forget` bez `--prune` usuwa tylko snapshoty; `--prune` zwalnia miejsce. Uruchamiaj retencję regularnie (skrypt robi to po każdym backupie).

## Backup skryptem `scripts/backup-restic.sh`

Skrypt jest opcjonalną alternatywą dla compose, gdy restic jest zainstalowany na hoście (albo w kontenerze z dostępem do danych). Wymaga `bash` i `restic` w `PATH` (lub `RESTIC_BIN`). Konfiguracja odbywa się wyłącznie przez zmienne środowiskowe — hasło nigdy nie jest przekazywane w argumentach ani logowane.

```sh
# Przykładowe środowisko (w produkcji trzymaj w pliku 600 poza repo, np. /etc/mobiki-backup.env):
export RESTIC_REPOSITORY=/srv/backups/mobiki-restic
export RESTIC_PASSWORD_FILE=/etc/mobiki-restic-password
export MOBIKI_ROOT=/srv/mobiki
export MOBIKI_DATA_DIR=data
export MOBIKI_CONFIG_FILE=config.json
export MOBIKI_BACKUP_DRAFTS=1

scripts/backup-restic.sh init       # raz, tworzy repozytorium
scripts/backup-restic.sh backup     # backup + forget/prune + check
scripts/backup-restic.sh snapshots  # lista snapshotów (dodatkowe argumenty trafiają do restic)
scripts/backup-restic.sh check      # restic check (opcjonalnie RESTIC_CHECK_READ_DATA_SUBSET=10%)
```

Domyślnie `backup`:

1. sprawdza obecność `restic`, danych, hasła i repozytorium (czytelne błędy),
2. wykonuje `restic backup --host mobiki --tag mobiki` z wykluczeniami: `indexes/`, `tmp/`, `temp/`, `cache/`, `sessions/`, `secrets/`, `.env`, `.env.*`, `*.tmp`, `.tmp-*` (ścieżki danych zakotwiczone, więc nie wykluczają stron o takich nazwach),
3. uwzględnia `drafts/` tylko gdy `MOBIKI_BACKUP_DRAFTS` nie jest wyłączone (`0`/`false`/`no`),
4. dołącza plik konfiguracyjny, jeśli istnieje (brak pliku daje ostrzeżenie, nie blokuje backupu danych; `MOBIKI_CONFIG_FILE=` wyłącza go całkowicie),
5. wykonuje `forget --host mobiki --tag mobiki --keep-daily 7 --keep-weekly 4 --keep-monthly 6 --prune`,
6. domyślnie uruchamia `restic check` (wyłącz przez `RESTIC_CHECK_AFTER_BACKUP=0`).

Ważniejsze zmienne:

| Zmienna | Domyślnie | Opis |
|---|---|---|
| `RESTIC_REPOSITORY` / `RESTIC_REPOSITORY_FILE` | — (wymagane) | Repozytorium lokalne lub URL zdalny. |
| `RESTIC_PASSWORD_FILE` (lub `RESTIC_PASSWORD`) | — (wymagane) | Hasło restic; zalecany plik `600`. |
| `MOBIKI_ROOT` | katalog nadrzędny skryptu | Katalog zawierający `data/`. |
| `MOBIKI_DATA_DIR` | `data` | Katalog danych względem `MOBIKI_ROOT` lub ścieżka absolutna. |
| `MOBIKI_CONFIG_FILE` | `config.json` | Konfiguracja względem `MOBIKI_ROOT` lub absolutna; pusty string = pomiń. |
| `MOBIKI_BACKUP_DRAFTS` | `1` | `0` wyklucza `drafts/`. |
| `RESTIC_HOST` / `RESTIC_TAG` | `mobiki` | Etykiety snapshotów. |
| `RESTIC_KEEP_DAILY` / `WEEKLY` / `MONTHLY` | `7` / `4` / `6` | Retencja. |
| `RESTIC_CHECK_AFTER_BACKUP` | `1` | `0` pomija `check` po backupie. |
| `RESTIC_CHECK_READ_DATA_SUBSET` | — | Np. `10%` do mocniejszego `check`. |
| `RESTIC_BIN` | `restic` | Ścieżka do binarki restic. |

### Cron / systemd timer na hoście

Cron (przykład: codziennie 03:15, z blokadą przed nakładaniem się backupów i logiem poza repo):

```cron
15 3 * * * cd /srv/mobiki && flock -n /run/lock/mobiki-backup.lock sh -c 'set -a; . /etc/mobiki-backup.env; set +a; exec ./scripts/backup-restic.sh backup' >> /var/log/mobiki-backup.log 2>&1
```

Plik `/etc/mobiki-backup.env` powinien mieć uprawnienia `600` i zawierać np.:

```sh
RESTIC_REPOSITORY=/srv/backups/mobiki-restic
RESTIC_PASSWORD_FILE=/etc/mobiki-restic-password
MOBIKI_ROOT=/srv/mobiki
MOBIKI_DATA_DIR=data
MOBIKI_CONFIG_FILE=config.json
MOBIKI_BACKUP_DRAFTS=1
```

Systemd timer (przykład dla użytkownika/systemu uruchamiającego Mobiki):

```ini
# /etc/systemd/system/mobiki-backup.service
[Unit]
Description=Mobiki restic backup
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
User=mobiki
Group=mobiki
EnvironmentFile=/etc/mobiki-backup.env
ExecStart=/srv/mobiki/scripts/backup-restic.sh backup
```

```ini
# /etc/systemd/system/mobiki-backup.timer
[Unit]
Description=Daily Mobiki restic backup

[Timer]
OnCalendar=*-*-* 03:15:00
Persistent=true
RandomizedDelaySec=15m

[Install]
WantedBy=timers.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now mobiki-backup.timer
systemctl list-timers mobiki-backup.timer
```

Upewnij się, że ewentualne powiadomienia o błędach (np. `OnFailure=`) trafiają do administratora — nieudany backup bez alertu jest gorszy niż jego brak.

## Retencja i weryfikacja — zasady

- Polityka retencji: `forget --keep-daily 7 --keep-weekly 4 --keep-monthly 6 --prune` (7 dziennych, 4 tygodniowe, 6 miesięcznych; `--prune` czyści nieużywane dane). Dla większej historii zwiększ wartości, ale pamiętaj o miejscu w repozytorium.
- `restic snapshots --host mobiki` pokazuje snapshoty z hosta `mobiki`; `restic stats latest` pokazuje rozmiar najnowszego.
- `restic check` weryfikuje strukturę i integralność metadanych. Okresowo (np. raz w miesiącu) uruchamiaj `restic check --read-data-subset=10%`, a jeszcze rzadziej `restic check --read-data` (pełny odczyt danych).
- Testuj restore regularnie (np. raz w miesiącu i po każdej zmianie konfiguracji/aktualizacji restic) — patrz sekcja „Test restore bez dotykania produkcji”.

## Restore

Zawsze przywracaj najpierw do **osobnego, pustego katalogu** (staging), nigdy bezpośrednio na produkcyjne `./data`. Nigdy nie nadpisuj danych, których nie masz aktualnej kopii awaryjnej.

Domyślnie snapshoty tworzone przez compose oraz skrypt mają w drzewie ścieżki `/data/...` i `/config.json`. Restore z `--target <katalog>` odtworzy więc `<katalog>/data/...` oraz `<katalog>/config.json`. Jeśli używasz niestandardowych ścieżek poza wspólnym katalogiem (`MOBIKI_DATA_DIR`/`MOBIKI_CONFIG_FILE` jako ścieżki absolutne), restic może zapisać pełną hierarchię ścieżek — sprawdź `restic ls latest` przed restore.

### Pełny restore krok po kroku

1. **Zatrzymaj Mobiki** (najlepiej także nie edytuj stron w trakcie restore):

   ```sh
   docker compose stop          # albo: systemctl stop mobiki
   ```

2. **Przygotuj pusty katalog staging** poza repozytorium kodu. Przykład dla compose z osobnym katalogiem na ten restore:

   ```sh
   export RESTIC_RESTORE_PATH="$(pwd)/../mobiki-restore-$(date +%Y%m%d-%H%M%S)"
   mkdir -p "$RESTIC_RESTORE_PATH"

   docker compose -f docker-compose.backup.yml run --rm restic restore latest \
     --host mobiki --target /restore
   ```

   Aby wybrać konkretny snapshot, podmień `latest` na ID snapshotu z `restic snapshots --host mobiki`:

   ```sh
   docker compose -f docker-compose.backup.yml run --rm restic restore <snapshot-id> \
     --host mobiki --target /restore
   ```

   Jeśli używasz restic bezpośrednio na hoście (np. po skrypcie), te same argumenty podaj do `restic restore`:

   ```sh
   RESTIC_REPOSITORY=/srv/backups/mobiki-restic RESTIC_PASSWORD_FILE=/etc/mobiki-restic-password \
     restic restore latest --host mobiki --target /tmp/mobiki-restore
   ```

3. **Sprawdź staging** przed podmianą: czy istnieją `data/pages/`, `data/authors/`, `data/assets/` (oraz `data/drafts/`, jeśli je backupujesz) i `config.json`; zajrzyj do kilku `current.json` i `revisions/*/page.md`. Możesz też uruchomić tymczasową instancję Mobiki na staging (patrz „Test restore bez dotykania produkcji”).

4. **Zachowaj obecne dane** (fallback) i odtwórz na produkcji z zachowaniem uprawnień:

   ```sh
   TS="$(date +%Y%m%d-%H%M%S)"
   mv data "data.before-restore-${TS}"
   mkdir -p data
   cp -a "$RESTIC_RESTORE_PATH/data/." data/
   if [ -f "$RESTIC_RESTORE_PATH/config.json" ]; then
     cp -a "$RESTIC_RESTORE_PATH/config.json" config.json
   fi
   rm -rf data/indexes
   ```

   - `cp -a` zachowuje uprawnienia i czasy plików. Na Linuksie pliki odtworzone przez kontener (domyślnie root) mogą wymagać zmiany właściciela na użytkownika, jako który działa Mobiki: sprawdź `ls -ld data` i `docker compose config` / `USER` w `Dockerfile` i użyj `chown -R <uid>:<gid> data`. Na hostowym uruchomieniu pliki powinny należeć do użytkownika uruchamiającego proces.
   - Usunięcie `data/indexes/` przed startem wymusza czystą odbudowę indeksów z plików stron.
   - Jeśli `config.json` nie był w backupie (np. `MOBIKI_CONFIG_FILE=`), zachowaj istniejący plik konfiguracyjny — ale upewnij się, że jego `base_url` odpowiada wartości z czasu backupu, inaczej passkeys przestaną działać.

5. **Uruchom Mobiki** i sprawdź logi, czy nie ma komunikatów o uszkodzonych stronach (`corrupt page data detected at startup`).

6. **Zweryfikuj działanie**:

   ```sh
   curl -fsS http://localhost:8080/healthz
   # oczekiwane: ok
   ```

   - Otwórz stronę główną, `/recent`, wyszukiwanie i kilka przywróconych stron (również podstrony i assety — obrazy/załączniki).
   - Sprawdź liczbę i zawartość rewizji w historii wybranej strony.
   - Sprawdź logowanie passkey istniejącym kontem: `data/authors/` musi być przywrócone, a `base_url` niezmieniony (RP ID/origin). Sesje są tylko w pamięci, więc po restarcie/restore trzeba zalogować się ponownie — to oczekiwane.
   - Jeśli przywracasz szkice, sprawdź je w edytorze.
   - W razie potrzeby (np. po ręcznych zmianach plików) użyj uwierzytelnionego `POST /api/reindex` lub zrestartuj aplikację.

7. Po potwierdzeniu działania usuń lub przenieś `data.before-restore-*` oraz staging dopiero po przechowaniu ewentualnych potrzebnych fragmentów.

### Restore pojedynczej strony lub rewizji

Zamiast pełnego restore możesz wyciągnąć tylko wybrany fragment. Zawsze rób to do staging i przy zatrzymanej aplikacji, jeśli podmieniasz pliki w `data/pages/`.

**Cała strona** (manifest `current.json` + wszystkie rewizje) z najnowszego snapshotu:

```sh
docker compose -f docker-compose.backup.yml run --rm restic restore latest \
  --host mobiki --target /restore \
  --include '/data/pages/<page-path>'
```

Konkretny snapshot (np. przed błędną edycją):

```sh
docker compose -f docker-compose.backup.yml run --rm restic restore <snapshot-id> \
  --host mobiki --target /restore \
  --include '/data/pages/<page-path>'
```

Wynik znajdziesz w `$RESTIC_RESTORE_PATH/data/pages/<page-path>`. Sprawdź `current.json` i rewizje, po czym przy zatrzymanej aplikacji:

- jeśli strony brakuje — skopiuj katalog strony do `data/pages/` (`cp -a ...`),
- jeśli chcesz przywrócić całą stronę do stanu ze snapshotu — przenieś obecny katalog strony do kopii awaryjnej i podmień na odtworzony, z zachowaniem właściciela/uprawnień.

**Pojedyncza rewizja** (`revisions/NNNNNN`):

```sh
docker compose -f docker-compose.backup.yml run --rm restic restore <snapshot-id> \
  --host mobiki --target /restore \
  --include '/data/pages/<page-path>/revisions/000002'
```

- Jeśli katalog `data/pages/<page-path>/revisions/000002` nie istnieje w produkcji, możesz skopiować odtworzoną rewizję w to miejsce, zrestartować Mobiki i (opcjonalnie) użyć przycisku przywracania w historii strony, aby utworzyć z niej nową aktywną rewizję.
- Jeśli rewizja o tym numerze już istnieje, **nie nadpisuj jej bezmyślnie** — przywróć cały katalog strony z wybranego snapshotu do staging albo skopiuj treść przez edytor/historię, żeby zachować spójność manifestu i historii.

**Pojedynczy plik** (np. treść Markdown) można wyciągnąć bez pełnego restore:

```sh
docker compose -f docker-compose.backup.yml run --rm restic dump latest \
  /data/pages/<page-path>/revisions/000002/page.md > page.md
```

(Ścieżka w `dump`/`--include` jest ścieżką w snapshocie — sprawdź ją przez `restic ls latest`.)

## Test restore bez dotykania produkcji

Wykonuj regularnie, na osobnym katalogu i osobnym porcie; nie wskazuj tymczasowej instancji na produkcyjne `data/`.

```sh
# 1. Restore do osobnego katalogu testowego.
export RESTIC_RESTORE_PATH="$(pwd)/../mobiki-restore-test-$(date +%Y%m%d-%H%M%S)"
mkdir -p "$RESTIC_RESTORE_PATH"
docker compose -f docker-compose.backup.yml run --rm restic restore latest \
  --host mobiki --target /restore

# 2. Uruchom tymczasową instancję Mobiki na stagingu i innym porcie.
go run ./cmd/mobiki \
  -config "$RESTIC_RESTORE_PATH/config.json" \
  -data "$RESTIC_RESTORE_PATH/data" \
  -addr 127.0.0.1:8081

# 3. W drugim terminalu sprawdź healthz i strony.
curl -fsS http://127.0.0.1:8081/healthz   # ok
# Otwórz http://127.0.0.1:8081/ , /recent, /search, wybrane strony i assety.
```

Uwagi do testu:

- Tymczasowa instancja na `127.0.0.1:8081` z oryginalnym `config.json` ma inne origin niż `base_url` (np. `https://wiki.example.com`), więc **test logowania passkey** na tymczasowym porcie może nie przejść z powodu WebAuthn. Do testu paskeys użyj tego samego originu (np. reverse proxy z tym samym hostem i HTTPS) albo zweryfikuj logowanie po restore produkcyjnym na właściwej domenie. Nie zmieniaj `base_url` w produkcyjnym `config.json` przy restore.
- Tymczasowa instancja może utworzyć `data/indexes/` i `.gitignore` wyłącznie w katalogu staging.
- Test porównawczy po skopiowaniu danych (przed usunięciem źródła) możesz wykonać np. `diff -ru` na katalogach staging i kopii testowej (pomijając `indexes/`).
- Test na osobnym katalogu możesz też wykonać bez uruchamiania Mobiki, jeśli chcesz tylko sprawdzić zawartość i sumy kontrolne plików.

## Bezpieczeństwo i typowe pułapki

- **Hasło restic**: nigdy w repo, `.env`, compose ani logach; plik `600` + kopia w menedżerze haseł. Utrata hasła = utrata backupu.
- **Brak sekretów w repo**: `.env.example` zawiera tylko placeholdery; prawdziwe `.env`, `secrets/`, repozytorium restic i katalogi restore trzymaj poza Git (root `.gitignore` ignoruje `.env` i `secrets/`, ale repozytorium backupu i katalog restore wybieraj świadomie poza repo).
- **Nie kopiuj `indexes/`**: to cache; po restore i tak zostanie odbudowany.
- **Nie przywracaj na ścieżkę produkcyjną bez staging**: zawsze testuj i zachowaj kopię `data.before-restore-*`.
- **`base_url` i passkeys**: WebAuthn jest powiązany z domeną/originem z `config.json`; backupuj konfigurację razem z `authors/` i po restore nie zmieniaj `base_url` bez świadomej decyzji (zmiana wymaga ponownej rejestracji passkeys).
- **`drafts/`**: domyślnie uwzględniane w przykładach; to niepublikowane treści — zdecyduj świadomie, czy chcesz je backupować i gdzie trzymasz repozytorium.
- **Wersja obrazu**: `docker-compose.backup.yml` pinuje `restic/restic:0.20.0`; przy aktualizacji zmieniaj tag świadomie i po zmianie wykonaj test restore.
- **Git jako uzupełnienie**: [`docs/GIT_BACKUP.md`](GIT_BACKUP.md) opisuje opcjonalny backup Git (auto-commit/push). Nie commituj do Git sekretów, sesji ani `indexes/`, a `drafts/` traktuj jako świadomą decyzję.
