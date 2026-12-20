# Mobiki na Fly.io

[English](README.md) | Polski | [Español](README.es.md)

Kompletny przykład wdrożenia Mobiki na [Fly.io](https://fly.io/): jedna Maszyna z trwałym wolumenem `/data`, HTTPS/passkeys, konfiguracja przez obraz + zmienne środowiskowe oraz wbudowany scheduler backupów (**restic** i opcjonalnie **Git**) działający w tym samym kontenerze co Mobiki.

To przykład dla użytkownika zewnętrznego: skopiuj/zmień kilka wartości i wykonaj `fly deploy`.

## Zawartość katalogu

| Plik | Rola |
|---|---|
| `fly.toml` | Konfiguracja aplikacji Fly.io: `http_service` na porcie 8080, `force_https`, healthcheck `/healthz`, wolumen `mobiki_data` → `/data`, pojedyncza Maszyna bez scale-to-zero, brak sekretów. |
| `Dockerfile` | Wrapper na obraz Mobiki (`ghcr.io/worotyns/mobiki:1.0.0`, konfigurowalny przez `ARG BASE_IMAGE`). Dodaje `git`, `openssh-client`, `restic` 0.20.0, `supervisord`, `supercronic`, `su-exec`, `jq`. |
| `config.fly.example.json` | Przykładowa konfiguracja kopiowana do `/app/config.json` w obrazie (`data_dir: "/data"`, `listen_addr: ":8080"`, `base_url` do ustawienia). |
| `entrypoint.sh` | Startuje jako root tylko po to, by przygotować wolumen `/data`, wyrenderować efektywny config i zdekodować sekrety do plików `600`; potem `su-exec` obniża uprawnienia do `mobiki` (10001:10001) i uruchamia `supervisord`. |
| `supervisord.conf` | Nadzoruje dwa procesy non-root: `mobiki` i scheduler (`supercronic`). Logi obu trafiają do stdout (`fly logs`), obsługa SIGTERM jest graceful. |
| `crontab` | Harmonogram `supercronic`: co godzinę o minutach `17` uruchamia `/usr/local/bin/backup-cron.sh`. |
| `run-scheduler.sh` | Uruchamia `supercronic`; jeśli `BACKUP_SCHEDULER=off`, scheduler nie jest autostartowany. |
| `backup-cron.sh` | Uruchamia skonfigurowane backupy (restic i/lub Git), izoluje błędy (nie zatrzymuje Mobiki), blokuje nakładające się uruchomienia. |
| `restic-ctl.sh` | Wrapper na `scripts/backup-restic.sh` z domyślnymi ścieżkami/passfilem (przydatny w `fly ssh console`). |
| `restic-raw.sh` | Wrapper na `restic` z tym samym hasłem (restore, dump, ls). |
| `git-ctl.sh` | Wrapper na `scripts/git-backup.sh` z kluczem SSH/known_hosts/askpass z `/run/mobiki/secrets`. |

Skrypty `scripts/git-backup.sh` i `scripts/backup-restic.sh` są kopiowane z repozytorium do `/opt/mobiki/scripts/` w obrazie; nie są modyfikowane.

## Jak to działa i ważne założenia

- **Jedna Maszyna = jeden wolumen = jeden proces Mobiki.** Mobiki jest single-process, a blokady edycji i sesje żyją w RAM. Wolumen Fly jest przypięty do jednej Maszyny i nie jest współdzielony między Maszynami. Nie skaluj horyzontalnie (`fly scale count` > 1) i nie włączaj autoscalingu.
- **Maszyna działa cały czas** (`auto_stop_machines = "off"`, `min_machines_running = 1`), żeby scheduler backupów odpalał się regularnie, a sesje/blokady zachowywały się przewidywalnie.
- **Kontener uruchamia się jako root tylko na moment.** Fly montuje wolumen `/data` z właścicielem root. `entrypoint.sh` robi `chown -R 10001:10001 /data`, przygotowuje config i sekrety, a następnie `su-exec mobiki:mobiki` uruchamia `supervisord`. Sam `supervisord`, Mobiki, scheduler i backupy działają już jako UID/GID 10001. Kompromis: `chown -R` przy starcie może wydłużyć boot przy bardzo dużym wolumenie (healthcheck ma `grace_period = "30s"`).
- **Supervisord + supercronic (decyzja).** Fly.io nie uruchamia kilku kontenerów w jednej Maszynie z tym samym wolumenem; „sidecar” jest tu drugim procesem w kontenerze. `supervisord` jest PID 1, pilnuje obu procesów, przekazuje sygnały (`stopasgroup`/`killasgroup`) i obsługuje graceful shutdown Mobiki (do 10 s, `kill_timeout = 30`). `supercronic` dostarcza cron działający jako non-root, z logami na stdout i walidacją crontabu (zamiast `crond` + syslog). `supervisord` ma lokalny socket `supervisorctl` w `/run/mobiki/supervisor.sock` (`0700`, tylko wewnątrz kontenera) — w logach może pojawić się ostrzeżenie o braku autoryzacji tego lokalnego socketu; nie jest on wystawiany na zewnątrz.
- **Efektywny config** trafia do `/run/mobiki/config.json` (właściciel `mobiki`, mode `600`). Powstaje z `/app/config.json` (z obrazu) i opcjonalnych nadpisań `MOBIKI_BASE_URL` / `MOBIKI_SITE_NAME`. Placeholder `https://REPLACE_ME.fly.dev` lub schemat inny niż `https://` zatrzymuje start z czytelnym błędem — passkeys wymagają HTTPS. Efektywny config jest uwzględniany w backupie restic.
- **Sekrety tylko przez `fly secrets`/env.** Entrypoint dekoduje sekrety base64 do plików w `/run/mobiki/secrets` (katalog `0700`, pliki `600`, właściciel 10001). Wartości sekretów nie są logowane, nie trafiają do repo, `fly.toml` ani obrazu.
- **Standard backupu to restic** (szyfrowane repozytorium off-site: S3/B2 itd.) + **snapshoty wolumenu Fly** jako dodatkowa warstwa. Git jest opcjonalnym uzupełnieniem dla tekstu (nie szyfruje i nie zastępuje restic). Szczegóły standardu i restore: [`docs/pl/BACKUP.md`](../../docs/pl/BACKUP.md) i [`docs/pl/GIT_BACKUP.md`](../../docs/pl/GIT_BACKUP.md).
- **restic jest pinowany do 0.20.0** (pobierany z releases GitHub z weryfikacją `SHA256SUMS`), a nie z pakietu Alpine 3.22 (0.18.0), ponieważ `scripts/backup-restic.sh` używa `restic check --host ... --tag ...`, którego starsza wersja nie obsługuje. To ta sama wersja co w `docker-compose.backup.yml`.

## Wymagania

- konto Fly.io i zainstalowany [`flyctl`](https://fly.io/docs/flyctl/install/),
- sklonowane repozytorium Mobiki (komendy wykonuj z **katalogu głównego repozytorium**, bo tam jest kontekst builda Docker),
- opublikowany obraz `ghcr.io/worotyns/mobiki:1.0.0` albo własny obraz/zbudowany lokalnie `mobiki:local` (patrz „Build lokalny”),
- repozytorium restic (np. bucket S3/B2) i/lub prywatne repozytorium Git, jeśli chcesz backupy.

## Krok 1: konfiguracja

1. W `examples/fly.io/fly.toml` ustaw unikalną nazwę `app` i `primary_region` (np. `fra`; listę regionów pokaże `fly platform regions`).

2. Ustaw publiczny adres HTTPS, z którego będą wynikać RP ID/origin WebAuthn. Masz dwie opcje:

   **A. Edycja configu przed deployem** — w `examples/fly.io/config.fly.example.json` ustaw co najmniej:

   ```json
   {
     "site_name": "Moja Wiki",
     "base_url": "https://mobiki-example.fly.dev",
     ...
   }
   ```

   Plik jest kopiowany do `/app/config.json` w obrazie, więc zmiana wymaga ponownego `fly deploy`.

   **B. Nadpisanie przez env (bez przebudowy)** — zostaw config z placeholderem i ustaw w `fly.toml` w sekcji `[env]` (albo przez `fly secrets set`, choć to nie jest sekret):

   ```toml
   [env]
   BACKUP_SCHEDULER = "on"
   MOBIKI_BASE_URL = "https://mobiki-example.fly.dev"
   MOBIKI_SITE_NAME = "Moja Wiki"
   ```

   Entrypoint nadpisze te pola w `/run/mobiki/config.json`. Jeśli `base_url` nadal zawiera `REPLACE_ME`, kontener zakończy start z komunikatem o błędzie.

> **Uwaga o domenie i passkeys:** `base_url` jest powiązany z WebAuthn (RP ID/origin). Ustaw docelowy adres (`.fly.dev` lub własna domena) **przed utworzeniem pierwszego autora**. Późniejsza zmiana domeny wymaga ponownej rejestracji passkeys. Dla własnej domeny dodaj certyfikat (`fly certs add <domena> -a <app>`) i ustaw `base_url` na `https://<domena>`.

Pozostałe pola `fly.toml` (port 8080, `force_https`, healthcheck `/healthz`, wolumen, brak scale-to-zero) są już gotowe. Nie dodawaj do `fly.toml` sekretów.

## Krok 2: aplikacja i wolumen

Z katalogu głównego repozytorium:

```sh
fly apps create mobiki-example
fly volumes create mobiki_data --region fra --size 1 --snapshot-retention 7 -a mobiki-example
```

- `mobiki_data` musi być w tym samym regionie co `primary_region` i mieć nazwę zgodną z `[mounts].source` w `fly.toml`.
- Utwórz **jeden** wolumen i jedną Maszynę. Nie zwiększaj liczby Maszyn.
- Alternatywnie możesz użyć `fly launch --no-deploy --copy-config -c examples/fly.io/fly.toml --ha=false --auto-stop=off --name mobiki-example`; wtedy sprawdź, czy `fly.toml` nie został nadpisany, i i tak utwórz wolumen powyższą komendą, jeśli `fly launch` go nie utworzył.

## Krok 3: sekrety

Sekrety ustawiaj przez `fly secrets set` (lista nazw i digestów: `fly secrets list -a mobiki-example`). `fly secrets set` na istniejącej aplikacji restartuje Maszynę.

### Adres bazowy (jeśli nie edytujesz configu)

```sh
fly secrets set -a mobiki-example MOBIKI_BASE_URL="https://mobiki-example.fly.dev"
```

### Restic (zalecany standard backupu)

Wygeneruj długie losowe hasło i zapisz je **tylko** w menedżerze haseł oraz lokalnie jako plik (bez końcowego newline), bo bez niego backup jest nie do odzyskania:

```sh
umask 077
openssl rand -base64 48 | tr -d '\n' > restic-password.txt
```

Przykład dla S3 (podmień `REPLACE_ME` na własne wartości; bucket musi istnieć):

```sh
fly secrets set -a mobiki-example \
  RESTIC_REPOSITORY="s3:s3.eu-central-1.amazonaws.com/mobiki-backups" \
  AWS_ACCESS_KEY_ID="REPLACE_ME" \
  AWS_SECRET_ACCESS_KEY="REPLACE_ME" \
  AWS_DEFAULT_REGION="eu-central-1" \
  RESTIC_PASSWORD_B64="$(base64 < restic-password.txt | tr -d '\n')"
```

Dla Backblaze B2 użyj `RESTIC_REPOSITORY="b2:mobiki-backups"`, `B2_ACCOUNT_ID` i `B2_ACCOUNT_KEY` zamiast zmiennych AWS. Inne backendy restic działają przez te same zmienne środowiskowe co `restic` (np. SFTP wymaga własnej konfiguracji klucza — najprościej S3/B2).

- `RESTIC_PASSWORD_B64` jest dekodowane przez entrypoint do `/run/mobiki/secrets/restic-password` (`600`, właściciel 10001) i eksportowane jako `RESTIC_PASSWORD_FILE`. Obsługiwane jest też `RESTIC_PASSWORD` (bez base64), ale plik jest zgodny z zaleceniem z `docs/pl/BACKUP.md`.
- Opcjonalne zmienne (można ustawić w `[env]` w `fly.toml`): `MOBIKI_BACKUP_DRAFTS=0` (domyślnie 1 — szkice są backupowane), `RESTIC_CHECK_AFTER_BACKUP=0`, `RESTIC_HOST`, `RESTIC_TAG`, `RESTIC_KEEP_DAILY`/`WEEKLY`/`MONTHLY`.
- **Jednorazowa inicjalizacja repozytorium** po pierwszym deployu:

  ```sh
  fly ssh console -C "/usr/local/bin/restic-ctl.sh init" -a mobiki-example
  ```

  Oczekiwany komunikat: `Repository initialized`. Jeśli repozytorium już istnieje, pomiń ten krok.

### Git (opcjonalny backup tekstu)

Utwórz **prywatne, puste** repozytorium na remote (bez README/licencji). Wariant SSH z deploy key (zalecany):

```sh
ssh-keygen -t ed25519 -N '' -C mobiki-backup-fly -f ./mobiki-backup-key
# Dodaj ./mobiki-backup-key.pub jako deploy key z prawem zapisu w repozytorium.
ssh-keyscan -t ed25519 github.com > ./mobiki-known-hosts
# Zweryfikuj odcisk palca z oficjalną listą GitHub przed zaufaniem.
fly secrets set -a mobiki-example \
  GIT_REMOTE_URL="git@github.com:REPLACE_ME/mobiki-backup.git" \
  GIT_SSH_PRIVATE_KEY_B64="$(base64 < ./mobiki-backup-key | tr -d '\n')" \
  GIT_KNOWN_HOSTS_B64="$(base64 < ./mobiki-known-hosts | tr -d '\n')"
rm -f ./mobiki-backup-key ./mobiki-known-hosts
```

Entrypoint dekoduje klucz do `/run/mobiki/secrets/git_ssh_key` i `known_hosts` do `git_known_hosts` (`600`), ustawia `GIT_SSH_KEY_FILE` oraz `GIT_SSH_COMMAND` z `StrictHostKeyChecking=yes`. Brak `GIT_KNOWN_HOSTS_B64` oznacza, że weryfikacja hosta nie ma znanych kluczy i push SSH się nie powiedzie.

Wariant HTTPS z tokenem (token nie trafia do URL-a, tylko do env i askpass):

```sh
fly secrets set -a mobiki-example \
  GIT_REMOTE_URL="https://github.com/REPLACE_ME/mobiki-backup.git" \
  GIT_HTTPS_TOKEN="REPLACE_ME" \
  GIT_HTTPS_USER="x-access-token"
```

Dla GitLab zwykle `GIT_HTTPS_USER="oauth2"`. Skrypt Git nie loguje tokenu ani klucza, nie robi force push ani destrukcyjnych operacji. Pamiętaj o ograniczeniach z `docs/pl/GIT_BACKUP.md`: duże assety trafiają do historii Git na zawsze — dla nich ustaw w `fly.toml` `[env]` `GIT_BACKUP_INCLUDE_ASSETS="0"` i polegaj na restic. `GIT_BACKUP_INCLUDE_DRAFTS` domyślnie `0`; `GIT_BRANCH` domyślnie `main`.

## Krok 4: deploy

Z katalogu głównego repozytorium (ważny jest kontekst builda — `Dockerfile` w `examples/fly.io/Dockerfile` kopiuje `scripts/*.sh` z roota repo):

```sh
fly deploy -c examples/fly.io/fly.toml
```

Domyślnie wrapper bazuje na `ghcr.io/worotyns/mobiki:1.0.0`. Inny tag/obraz możesz podać przez `--build-arg BASE_IMAGE=ghcr.io/worotyns/mobiki:<tag>` lub zmienić `ARG BASE_IMAGE` w `examples/fly.io/Dockerfile`. Pierwszy deploy może zapytać o adresy IP — domyślne/istniejące opcje wystarczą (dedykowany IPv4 nie jest wymagany).

Build lokalny (do testów lub gdy obrazu z GHCR nie ma jeszcze w rejestrze):

```sh
docker build -t mobiki:local .
docker build -f examples/fly.io/Dockerfile --build-arg BASE_IMAGE=mobiki:local -t mobiki-fly:local .
# opcjonalnie lokalny test kontenera:
docker run --rm -p 18080:8080 \
  -e MOBIKI_BASE_URL=https://mobiki-example.fly.dev \
  -e BACKUP_SCHEDULER=off \
  -v mobiki-fly-data:/data mobiki-fly:local
```

Build na Fly z lokalnego obrazu bazowego wymaga lokalnego daemona Dockera i `fly deploy --local-only -c examples/fly.io/fly.toml --build-arg BASE_IMAGE=mobiki:local` (obraz `mobiki:local` musi być dostępny lokalnie).

Po deployu sprawdź logi:

```sh
fly logs -a mobiki-example
```

Oczekiwane linie: `[mobiki-fly] configuration ready (base_url=...)`, `supervisord started`, `mobiki starting`, `[scheduler] starting supercronic` (albo `backup scheduler disabled`).

## Krok 5: weryfikacja, pierwszy autor i test backupu

```sh
curl -fsS https://mobiki-example.fly.dev/healthz   # oczekiwane: ok
```

1. Otwórz `https://mobiki-example.fly.dev/register` i utwórz pierwszego autora passkey (na Fly jest HTTPS, więc WebAuthn działa). Na `localhost` passkey działa też po HTTP, ale w produkcji wymagane jest HTTPS.
2. Utwórz testową stronę przez `/create` i sprawdź, że pojawia się na stronie głównej.
3. Sprawdź status procesów i wolumen:

   ```sh
   fly ssh console -C "supervisorctl -c /etc/mobiki/supervisord.conf status" -a mobiki-example
   fly ssh console -C "ls -la /data && df -h /data" -a mobiki-example
   ```

   `mobiki` powinien być `RUNNING`, a `scheduler` `RUNNING` (lub `STOPPED`, jeśli scheduler wyłączono).
4. Ręczny test backupu (wykorzystuje te same zmienne/sekrety co cron):

   ```sh
   fly ssh console -C "/usr/local/bin/backup-cron.sh" -a mobiki-example
   ```

   Sprawdź wynik:
   - restic: `fly ssh console -C "/usr/local/bin/restic-ctl.sh snapshots" -a mobiki-example` — powinien pojawić się snapshot z hostem/tagiem `mobiki`.
   - Git: `fly ssh console -C "git -C /data log --oneline -5" -a mobiki-example` lub sklonuj remote i sprawdź commit `backup: <UTC>`.
5. Harmonogram: cron z `examples/fly.io/crontab` uruchamia backup co godzinę o minutach `17` czasu UTC. Logi zadań (`[backup-cron]`, `[backup-restic]`, `[git-backup]`) widać w `fly logs -a mobiki-example`. Błąd backupu kończy tylko zadanie crona z błędem — Mobiki działa dalej. Aby zmienić harmonogram, edytuj `crontab` i zrób ponowny deploy.

## Restore

### Warstwa 1: snapshoty wolumenu Fly

Fly automatycznie robi dzienne snapshoty wolumenu; w `fly.toml` ustawiono retencję 7 dni (`snapshot_retention = 7`). Możesz też utworzyć snapshot ręcznie:

```sh
fly volumes list -a mobiki-example                 # skopiuj ID wolumenu
fly volumes snapshots create <volume-id>
fly volumes snapshots list <volume-id>
```

Snapshot można odtworzyć do **nowego** wolumenu (`fly volumes create <nowa_nazwa> --snapshot-id <snapshot-id> -s 1 -a mobiki-example`), a następnie podpiąć go w `fly.toml`/użyć do odzyskania plików. To warstwa wygody i szybkiego rollbacku — nie zastępuje backupu off-site (znajduje się u tego samego dostawcy, w tym samym regionie, a między snapshotami dane mogą zostać utracone).

### Warstwa 2: restore z restic (pełny, wg `docs/pl/BACKUP.md`)

Zawsze przywracaj najpierw do katalogu staging i rób kopię obecnych danych. W example ścieżki w snapshocie to `/data/...` oraz `/run/mobiki/config.json`.

1. Zatrzymaj procesy (supervisord zostaje, więc nadal możesz się łączyć po SSH):

   ```sh
   fly ssh console -C "supervisorctl -c /etc/mobiki/supervisord.conf stop all" -a mobiki-example
   ```

2. Przywróć najnowszy snapshot do staging w `/tmp/mobiki-restore` (upewnij się, że na rootfs jest miejsce; dla dużych wolumenów rozważ restore przez `fly ssh sftp`/snapshot Fly):

   ```sh
   fly ssh console -C "/usr/local/bin/restic-raw.sh restore latest --host mobiki --target /tmp/mobiki-restore" -a mobiki-example
   ```

   Możesz wybrać konkretny snapshot: `restic-raw.sh snapshots --host mobiki`, a potem podmień `latest` na ID.

3. Sprawdź staging (`ls /tmp/mobiki-restore/data`, `ls /tmp/mobiki-restore/run/mobiki/config.json`). Następnie w interaktywnej sesji `fly ssh console -a mobiki-example` podmień dane (fallback zostaje na wolumenie do weryfikacji):

   ```sh
   TS="$(date +%Y%m%d-%H%M%S)"
   for d in pages authors assets drafts; do
     [ -e "/data/$d" ] && mv "/data/$d" "/data/$d.before-restore-$TS"
   done
   cp -a /tmp/mobiki-restore/data/. /data/
   chown -R 10001:10001 /data
   rm -rf /data/indexes
   ```

   `/run/mobiki/config.json` nie jest nadpisywany z backupu — entrypoint odtwarza go z `/app/config.json` i env. Jeśli w snapshocie config miał inne `base_url`/`site_name`, ustaw je w `fly.toml`/sekretach lub configu obrazu przed startem (pamiętaj, że zmiana `base_url` wpływa na passkeys).

4. Uruchom Mobiki (i scheduler, jeśli jest włączony):

   ```sh
   fly ssh console -C "supervisorctl -c /etc/mobiki/supervisord.conf start mobiki" -a mobiki-example
   fly ssh console -C "supervisorctl -c /etc/mobiki/supervisord.conf start scheduler" -a mobiki-example
   ```

   Alternatywnie zrestartuj Maszynę (`fly machine list -a mobiki-example`, `fly machine restart <machine-id> -a mobiki-example`).

5. Zweryfikuj `https://<app>.fly.dev/healthz` (`ok`), kilka stron/assetów, historię i logowanie passkey (sesje są ulotne — po restarcie trzeba zalogować się ponownie). Po potwierdzeniu usuń `/data/*.before-restore-*` oraz `/tmp/mobiki-restore`.

### Restore pojedynczego pliku z Git

Jak w `docs/pl/GIT_BACKUP.md`: `git -C /data show <commit>:pages/.../page.md`; przy podmianie plików w działającej aplikacji użyj pliku tymczasowego i atomowego `mv` (albo zatrzymaj Mobiki przez `supervisorctl stop mobiki`), a po zmianie zrestartuj Mobiki lub wywołaj uwierzytelniony `POST /api/reindex`.

## Aktualizacja

- Nowy obraz Mobiki: zmień `ARG BASE_IMAGE` w `examples/fly.io/Dockerfile` albo użyj `fly deploy -c examples/fly.io/fly.toml --build-arg BASE_IMAGE=ghcr.io/worotyns/mobiki:<tag>`. Deploy jest rolling: stara Maszyna dostaje SIGTERM (graceful shutdown Mobiki i schedulera), nowa startuje z tym samym wolumenem `/data`.
- Zmiana wersji restic: `--build-arg RESTIC_VERSION=...` (pin jest w `Dockerfile`); po zmianie wykonaj test restore.
- Po deployu: `fly logs -a mobiki-example`, `curl -fsS https://<app>.fly.dev/healthz`, test backupu. Unikaj deployu w trakcie trwającego backupu (choć przerwany job nie uszkadza danych — restic nie zatwierdza niepełnego snapshotu).
- Sekrety i konfiguracja pozostają bez zmian; wolumen przetrwa aktualizację.

## Wyłączenie schedulera

Jeśli nie chcesz backupów w kontenerze:

- ustaw w `fly.toml` `[env]` `BACKUP_SCHEDULER = "off"` (albo `fly secrets set BACKUP_SCHEDULER=off -a mobiki-example`) i zrób `fly deploy` (lub restart Maszyny po zmianie sekretu); przy starcie zobaczysz `backup scheduler disabled`, a `scheduler` będzie w stanie `STOPPED`;
- alternatywnie usuń/komentuj `[program:scheduler]` w `examples/fly.io/supervisord.conf` i przebuduj obraz.

Ręczne backupy przez `fly ssh console -C "/usr/local/bin/backup-cron.sh"` nadal działają, nawet gdy scheduler jest wyłączony.

## Ograniczenia, bezpieczeństwo i koszty

- **Brak skalowania poziomego:** jedna Maszyna, jeden wolumen, jeden proces Mobiki. Nie ustawiaj `fly scale count` > 1 ani autoscalingu; wolumen Fly nie jest współdzielony między Maszynami, a blokady/sesje Mobiki żyją w RAM.
- **Koszt:** `auto_stop_machines = "off"` i `min_machines_running = 1` oznaczają Maszynę działającą 24/7; do tego dochodzi wolumen (min. 1 GB) i snapshoty. Sprawdź aktualny cennik Fly.io przed wdrożeniem.
- **HTTPS i passkeys:** Fly-terminated TLS + `force_https = true`; `base_url` musi być `https://`. Zmiana `base_url`/domeny zmienia origin WebAuthn — istniejące passkeys przestaną pasować do nowej domeny; ustal docelowy adres przed rejestracją kont.
- **Wolumen i snapshoty:** snapshoty Fly są automatyczne (tutaj 7 dni) i wygodne do szybkiego restore, ale nie są pełnym backupem off-site (3-2-1). Standardem pozostaje restic do zewnętrznego repozytorium; regularnie testuj restore.
- **Git:** nie szyfruje danych, duże assety zostają w historii na zawsze; używaj prywatnego repo i rozważ `GIT_BACKUP_INCLUDE_ASSETS=0` + restic. Nigdy nie commituj sekretów.
- **Uprawnienia:** `entrypoint.sh` startuje jako root tylko na czas przygotowania `/data`/sekretów i od razu dropuje do UID/GID 10001 (`su-exec`); Mobiki, scheduler i supervisord nie działają jako root. Jeśli wolisz brak fazy root, musisz zapewnić właściciela wolumenu 10001:10001 innym mechanizmem (np. własny init wolumenu) — Fly montuje świeży wolumen jako root, więc ten przykład robi `chown -R` przy starcie.
- **`supervisorctl`:** lokalny socket w `/run/mobiki/supervisor.sock` (`0700`) nie jest wystawiany publicznie; `fly ssh console` ma dostęp administracyjny do Maszyny, więc traktuj go jak dostęp root do kontenera.
