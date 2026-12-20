# Opcjonalny backup Git

Git jest **opcjonalnym** mechanizmem backupu i wersjonowania danych Mobiki. Nie jest wymagany do działania aplikacji, a historia rewizji Mobiki działa niezależnie od Git. Standardowym, pełnym backupem (w tym dużych assetów i odtwarzania po awarii) pozostaje backup restic opisany w [`BACKUP.md`](BACKUP.md) — Git go nie zastępuje.

Skrypt [`scripts/git-backup.sh`](../../scripts/git-backup.sh) inicjuje repozytorium w katalogu danych (jeśli go nie ma), commituje zmiany z datą i wypycha branch do skonfigurowanego remote'u. Nie wymaga zmian w runtime ani w `config.json`.

## Kiedy Git ma sens, a kiedy nie

Git sprawdza się dobrze dla:

- małych i średnich wiki, w których dominuje tekst (Markdown + JSON w `pages/`, `authors/`),
- backupu przyrostowego z czytelną historią zmian i możliwością przywrócenia pojedynczego pliku,
- prostego off-site backupu do prywatnego repozytorium (GitHub/GitLab/Gitea/self-hosted bare repo),
- ewentualnie niewielkich assetów.

Ograniczenia i kiedy lepiej użyć restic:

- **Duże assety** (obrazy, audio, wideo, załączniki) trafiają do historii Git na zawsze — każde nowe wydanie pliku powiększa repozytorium. Dla dużych zbiorów ustaw `GIT_BACKUP_INCLUDE_ASSETS=0` i polegaj na restic (albo przechowuj assety w osobnym storage).
- **Brak szyfrowania** — Git nie szyfruje treści. Repozytorium remote musi być prywatne; jeśli dane mają być zaszyfrowane, użyj restic.
- **Sekrety** — nigdy nie commituj `.env`, kluczy, tokenów ani sesji. Skrypt domyślnie je wyklucza, ale to nie zwalnia z ostrożności przy ręcznych commitach.
- **Konflikty** — backup zakłada jednego pisarza (Mobiki + ten skrypt). Ręczne zmiany w tym samym repozytorium z innej maszyny mogą wymagać ręcznego rozwiązania konfliktu; skrypt nigdy nie robi force push ani automatycznego rebase.
- **Historia Mobiki** — Git nie zastępuje wbudowanej historii rewizji stron; to dwa niezależne mechanizmy.

## Wymagania

- `git` w `PATH` (tylko do uruchomienia skryptu — nie jest wymagany przez samą aplikację),
- `bash` (skrypt używa `set -euo pipefail`),
- katalog danych Mobiki (`MOBIKI_DATA_DIR`, domyślnie `./data`),
- remote Git (puste repozytorium/bare repo) oraz dane uwierzytelniające.

## Konfiguracja

Konfiguracja odbywa się przez zmienne środowiskowe i/lub flagi CLI (flagi mają pierwszeństwo). Skrypt nie zapisuje sekretów w repozytorium ani nie wypisuje ich w logach.

| Zmienna | Flaga | Domyślnie | Opis |
| --- | --- | --- | --- |
| `MOBIKI_DATA_DIR` | `--data-dir PATH` | `./data` | Katalog danych Mobiki. |
| `GIT_REMOTE_URL` | `--remote-url URL` | brak | URL remote'u `origin`. Wymagany, chyba że w katalogu danych istnieje już remote `origin`. |
| `GIT_BRANCH` | `--branch NAME` | `main` | Branch commitowany i wypychany. |
| `GIT_USER_NAME` | `--user-name NAME` | `Mobiki Backup` | Lokalny `user.name` w repo danych (nie globalny). |
| `GIT_USER_EMAIL` | `--user-email EMAIL` | `mobiki-backup@localhost` | Lokalny `user.email` w repo danych. |
| `GIT_SSH_KEY_FILE` | `--ssh-key-file PATH` | brak | Prywatny klucz SSH; skrypt ustawia `GIT_SSH_COMMAND="ssh -i ... -o IdentitiesOnly=yes"`. |
| `GIT_SSH_COMMAND` | — | brak | Pełne polecenie SSH (np. własne opcje/klucz). Nie jest logowane. |
| `GIT_BACKUP_INCLUDE_DRAFTS` | `--include-drafts` / `--no-drafts` | `0` | Czy commitować `drafts/` (szkice). |
| `GIT_BACKUP_INCLUDE_ASSETS` | `--include-assets` / `--no-assets` | `1` | Czy commitować `assets/`. |

Wartości logiczne akceptują `0/1`, `true/false`, `yes/no`, `on/off`.

### Co trafia do repo, a co jest wykluczone

Domyślnie commitowane są:

- `pages/` — opublikowane strony (Markdown + JSON),
- `authors/` — profile autorów z **publicznymi** credentialami WebAuthn (klucze prywatne passkeys zostają na urządzeniach użytkowników; bez `authors/` po odtworzeniu nie da się zalogować),
- `assets/` — jeśli `GIT_BACKUP_INCLUDE_ASSETS=1` (domyślnie; ustaw `0` dla dużych assetów),
- katalog danych `.gitignore` (generowany przez Mobiki).

Domyślnie **nie** są commitowane:

- `indexes/` — cache/indeksy, zawsze można odbudować,
- `drafts/` — szkice (włącz świadomie `GIT_BACKUP_INCLUDE_DRAFTS=1`),
- `assets/` — tylko gdy `GIT_BACKUP_INCLUDE_ASSETS=0`,
- sekrety i dane runtime: `.env`, `.env.*`, `secrets/`, `sessions/`,
- pliki tymczasowe i logi: `tmp/`, `temp/`, `*.tmp`, `*.log`, `*.pid`, `logs/`,
- `cache/`.

Mobiki generuje `<data>/.gitignore` w `config.InitDataDir`, obejmujący m.in. `indexes/`, `drafts/`, `.env*`, `secrets/`, `sessions/`, `tmp/`, `cache/`. Istniejący `.gitignore` użytkownika nie jest nadpisywany. Dodatkowo skrypt przy każdym uruchomieniu przepisuje zarządzany blok w `.git/info/exclude` (sekrety, cache, tmp, a także `drafts/`/`assets/`, gdy są wyłączone), więc sekrety, cache i tmp nie zostaną scommitowane nawet przy starszym/ręcznie edytowanym `.gitignore`. `drafts/` jest domyślnie wykluczany, a przy `GIT_BACKUP_INCLUDE_DRAFTS=1` dodawany przez `git add -f` (z pominięciem wpisu w `.gitignore`).

### Remote: SSH deploy key lub HTTPS token

Utwórz **prywatne**, puste repozytorium na remote (bez README/licencji, żeby historia zaczynała się od pierwszego backupu). Nazwa repozytorium/remote'u nie powinna sugerować publicznego dostępu.

**SSH (zalecane — deploy key z prawem zapisu):**

```sh
ssh-keygen -t ed25519 -N '' -f ~/.ssh/mobiki-backup -C mobiki-backup
# Dodaj ~/.ssh/mobiki-backup.pub jako deploy key z prawem zapisu w repozytorium.
chmod 600 ~/.ssh/mobiki-backup
# Zapewnij wpis znanego hosta w known_hosts (zweryfikuj odcisk palca z zaufanego źródła).
ssh-keyscan github.com >> ~/.ssh/known_hosts
```

`GIT_SSH_COMMAND` nie wyłącza weryfikacji hosta. Klucz trzymaj poza katalogiem danych, najlepiej w pliku env o prawach `600` lub w `~/.ssh`.

**HTTPS (token):**

Token trzymaj w credential helperze/pliku poza katalogiem danych (np. `~/.git-credentials` z `credential.helper store` w konfiguracji globalnej użytkownika uruchamiającego backup) albo w `GIT_ASKPASS`. Unikaj wpisywania tokenu w `GIT_REMOTE_URL`, bo URL trafi do `.git/config` w katalogu danych i może pojawić się w komunikatach błędów. Skrypt eksportuje `GIT_TERMINAL_PROMPT=0`, więc brak danych uwierzytelniających zakończy się błędem zamiast czekaniem na prompt.

## Ręczne uruchomienie

```sh
export MOBIKI_DATA_DIR=/var/lib/mobiki/data
export GIT_REMOTE_URL=git@github.com:twoje-konto/mobiki-backup.git
export GIT_BRANCH=main
export GIT_USER_NAME="Mobiki Backup"
export GIT_USER_EMAIL="backup@example.com"
export GIT_SSH_KEY_FILE="$HOME/.ssh/mobiki-backup"

./scripts/git-backup.sh
```

Albo jednym poleceniem:

```sh
MOBIKI_DATA_DIR=./data \
GIT_REMOTE_URL=git@github.com:twoje-konto/mobiki-backup.git \
GIT_SSH_KEY_FILE="$HOME/.ssh/mobiki-backup" \
./scripts/git-backup.sh
```

Pierwsze uruchomienie inicjuje repo w katalogu danych (`git init`, branch `GIT_BRANCH`), ustawia lokalne `user.name`/`user.email`, dodaje/aktualizuje remote `origin`, commituje zmiany i wykonuje `git push --set-upstream origin <branch>`. Kolejne uruchomienia bez zmian nie tworzą nowego commita (push i tak jest wykonywany, żeby ponowić wcześniejszy nieudany push). Komunikat commita to `backup: <UTC ISO-8601>`, np. `backup: 2026-12-20T10:00:00Z`.

Zachowanie przy błędach:

- brak katalogu danych, brak `git`, brak remote'u, niepoprawny branch, brak/nieczytelny klucz SSH, niepoprawna wartość logiczna — czytelny błąd na stderr i kod wyjścia ≠ 0,
- istniejące repo na innym branchu niż `GIT_BRANCH` — błąd (skrypt nie przełącza branchy w danych użytkownika),
- odrzucony push (remote wyprzedzony/rozjechany) — kod wyjścia ≠ 0, **bez force push**, bez automatycznego `pull --rebase`/`reset`,
- skrypt nigdy nie uruchamia `reset --hard`, `clean -fdx` ani innych destrukcyjnych operacji na danych.

## Harmonogram: systemd timer lub cron

Klucze/tokeny trzymaj w pliku env z prawami `600`, poza repozytorium i katalogiem danych.

Przykładowy `/etc/mobiki/git-backup.env` (`chmod 600`, właściciel użytkownika backupu):

```sh
MOBIKI_DATA_DIR=/var/lib/mobiki/data
GIT_REMOTE_URL=git@github.com:twoje-konto/mobiki-backup.git
GIT_BRANCH=main
GIT_USER_NAME=Mobiki Backup
GIT_USER_EMAIL=backup@example.com
GIT_SSH_KEY_FILE=/home/mobiki/.ssh/mobiki-backup
GIT_BACKUP_INCLUDE_DRAFTS=0
GIT_BACKUP_INCLUDE_ASSETS=1
```

### systemd (zalecane na Linuksie)

`/etc/systemd/system/mobiki-git-backup.service`:

```ini
[Unit]
Description=Mobiki Git backup
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
User=mobiki
Group=mobiki
EnvironmentFile=/etc/mobiki/git-backup.env
ExecStart=/opt/mobiki/scripts/git-backup.sh
Nice=10
```

`/etc/systemd/system/mobiki-git-backup.timer`:

```ini
[Unit]
Description=Run Mobiki Git backup every 15 minutes

[Timer]
OnBootSec=2min
OnUnitActiveSec=15min
Persistent=true

[Install]
WantedBy=timers.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now mobiki-git-backup.timer
sudo systemctl list-timers mobiki-git-backup.timer
journalctl -u mobiki-git-backup.service -n 50
```

Użytkownik `mobiki` musi mieć prawo zapisu do katalogu danych (m.in. do `.git`), a klucz SSH prawa `600`.

### cron

`crontab -e` użytkownika mającego dostęp do katalogu danych:

```cron
*/15 * * * * set -a; . /etc/mobiki/git-backup.env; set +a; /opt/mobiki/scripts/git-backup.sh >> /var/log/mobiki-git-backup.log 2>&1
```

`/var/log/mobiki-git-backup.log` nie zawiera sekretów (skrypt ich nie loguje), ale może zawierać komunikaty Git; ogranicz jego rotację.

## Docker Compose (opcjonalny sidecar)

W repozytorium jest [`docker-compose.git-backup.yml`](../../docker-compose.git-backup.yml) z profilem `git-backup`. Używa obrazu `alpine/git` (doinstalowuje `bash` przy starcie), montuje skrypt, wolumen `mobiki-data` oraz katalog `./secrets/git-backup` jako `/root/.ssh`. Kontener działa jako root (potrzebny `apk add` i zapis `.git` w wolumenie); sam katalog danych i pliki Mobiki nie są modyfikowane poza `.git`/`.gitignore`.

Przygotowanie (katalog `secrets/` jest w `.gitignore` repo — nigdy nie commituj kluczy):

```sh
mkdir -p secrets/git-backup
cp ~/.ssh/mobiki-backup secrets/git-backup/id_ed25519
chmod 600 secrets/git-backup/id_ed25519
ssh-keyscan github.com > secrets/git-backup/known_hosts
```

Ręczne uruchomienie z SSH:

```sh
GIT_REMOTE_URL=git@github.com:twoje-konto/mobiki-backup.git \
GIT_SSH_KEY_FILE=/root/.ssh/id_ed25519 \
docker compose -f docker-compose.yml -f docker-compose.git-backup.yml \
  --profile git-backup run --rm git-backup
```

Z HTTPS wystarczy `GIT_REMOTE_URL=https://...` i dane uwierzytelniające poza repo (np. `GIT_ASKPASS`); nie montuj wtedy prywatnego klucza. Harmonogram można ustawić na hoście (cron/systemd wywołujący powyższe `docker compose ... run --rm git-backup`). Zdjęcie/przebudowa wolumenu `mobiki-data` nie jest wymagana — sidecar używa tego samego wolumenu co `mobiki` z `docker-compose.yml`.

Jeśli nie chcesz sidecara w Dockerze, wystarczy cron/systemd na hoście z zainstalowanym `git` (skrypt jest zwykłym plikiem wykonywalnym).

## Sprawdzanie historii i przywracanie pojedynczego pliku

Repozytorium żyje w katalogu danych (`.git` w `MOBIKI_DATA_DIR`). Można też sklonować remote w inne miejsce (np. do przeglądania):

```sh
git clone git@github.com:twoje-konto/mobiki-backup.git /tmp/mobiki-backup-view
git -C /tmp/mobiki-backup-view log --oneline --stat
```

Historia w katalogu danych:

```sh
git -C /var/lib/mobiki/data log --oneline
git -C /var/lib/mobiki/data log --stat -- pages/
git -C /var/lib/mobiki/data status
```

Zawartość pliku z wybranej rewizji:

```sh
git -C /var/lib/mobiki/data show <commit>:pages/przyklad/page.md
```

Przywrócenie pojedynczego pliku (najlepiej przy zatrzymanej aplikacji lub skopiuj przez plik tymczasowy i podmień atomowo, żeby Mobiki nie odczytał częściowego zapisu):

```sh
git -C /var/lib/mobiki/data show <commit>:pages/przyklad/page.md > /tmp/page.md
# opcjonalnie sprawdź diff, potem:
mv /tmp/page.md /var/lib/mobiki/data/pages/przyklad/page.md
```

Można też użyć `git -C /var/lib/mobiki/data restore --source=<commit> -- pages/przyklad/page.md`, pamiętając że zapis nie jest atomowy. Po zewnętrznej zmianie zrestartuj Mobiki lub wywołaj `POST /api/reindex` (z uwierzytelnieniem). Przywrócenie pliku z backupu Git jest niezależne od przywracania rewizji wewnątrz Mobiki.

## Rozwiązywanie problemów

- **`git push failed` / `[rejected] ... (fetch first)`** — remote ma commity, których nie ma lokalne repo (np. backup z innej maszyny lub ręczna edycja). Skrypt celowo nie robi force push. Sprawdź `git -C <data> fetch origin` i `git -C <data> log --oneline --graph --all`, a następnie ręcznie uzgodnij historię (np. `git -C <data> pull --rebase origin <branch>` przy prostym przypadku) i uruchom skrypt ponownie.
- **`no git remote configured`** — ustaw `GIT_REMOTE_URL` lub dodaj remote `origin` w repo danych.
- **`existing git repository is on branch ...`** — repo ma inną gałąź niż `GIT_BRANCH`; ustaw `GIT_BRANCH` zgodnie z istniejącą gałęzią (skrypt nie przełącza branchy).
- **`Permission denied (publickey)`** — sprawdź `chmod 600` klucza, poprawność `GIT_SSH_KEY_FILE` i wpis w `known_hosts`.
- **`detected dubious ownership`** — gdy repo jest uruchamiane jako inny użytkownik niż właściciel katalogu (np. w kontenerze). Uruchamiaj skrypt jako właściciela danych lub świadomie skonfiguruj `safe.directory` w konfiguracji Git tego użytkownika.
- **Puste repo bez zmian** — jeśli w katalogu nie ma żadnych plików do commita, skrypt kończy się bez pusha (nie tworzy pustego commita).

## Bezpieczeństwo — podsumowanie

- Skrypt nie loguje wartości `GIT_REMOTE_URL`, `GIT_SSH_KEY_FILE`, `GIT_SSH_COMMAND` ani zawartości kluczy; nie używa `set -x`.
- Klucze/tokeny trzymaj poza katalogiem danych i poza repozytorium; nadawaj minimalne uprawnienia (deploy key z zapisem tylko do jednego repo).
- Remote musi być prywatny — treść wiki i `authors/` nie są szyfrowane przez Git.
- Nie commituj `.env`, `secrets/`, `sessions/`, logów, `indexes/`; domyślne `.gitignore` + `.git/info/exclude` stanowią zabezpieczenie, ale nie zastępują rozwagi przy ręcznych operacjach Git.
- Skrypt nie wykonuje `push --force`, `reset --hard`, `clean -fdx` ani przełączania branchy na danych użytkownika.
