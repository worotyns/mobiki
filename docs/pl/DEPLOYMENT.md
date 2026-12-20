# Przewodnik wdrożenia

[English](../en/DEPLOYMENT.md) | Polski | [Español](../es/DEPLOYMENT.md)

Ten przewodnik opisuje pojedynczą instancję Mobiki uruchamianą przez Docker
Compose lub gotowy obraz GitHub Container Registry (GHCR). Instrukcję dla
Fly.io zawiera kompletny [przykład Fly.io](../../examples/fly.io/README.pl.md).
Mobiki działa jako jeden proces i musi korzystać z jednego katalogu danych.

## Wymagania i konfiguracja

Przed utworzeniem pierwszego autora ustal docelowy adres HTTPS. Ustaw
`base_url` na dokładny origin, np. `https://wiki.example.com`. Passkeys
WebAuthn są powiązane z RP ID i originem wynikającym z `base_url`; późniejsza
zmiana hosta wymaga ponownej rejestracji passkeys.

Jako punkt wyjścia dla kontenerów skopiuj `config.docker.example.json`.
Plik konfiguracyjny musi istnieć i jest montowany tylko do odczytu jako
`/app/config.json`; osobno montowany jest katalog danych `/data`. Ustaw
`site_name`, `base_url`, `data_dir` (w kontenerze `/data`) oraz opcjonalne
pola `lang`, `favicon`, `seo`, `og_image`, `sections`, `asset_storage` i limity
uploadów. Nie zapisuj poświadczeń w JSON. Dane dostępowe S3 przekazuj przez
`MOBIKI_S3_*` lub standardowy łańcuch poświadczeń AWS.

## Uruchomienie przez Docker Compose

```sh
cp config.docker.example.json config.json
# Przed utworzeniem autora ustaw site_name i base_url.
docker compose up -d --build
curl -fsS http://localhost:8080/healthz
```

Oczekiwana odpowiedź healthchecka to `ok`. Główny [Dockerfile](../../Dockerfile)
buduje statyczny plik wykonywalny w `golang:1.27.5-alpine`, a uruchamia go w
`alpine:3.22` jako UID/GID `10001`. Kontener udostępnia port `8080`, deklaruje
wolumen `/data` i sprawdza `/healthz`. Compose używa wolumenu nazwanego, który
dziedziczy właściciela z obrazu. Dla montowania katalogu hosta:

```sh
mkdir -p data
sudo chown -R 10001:10001 data
```

Proces musi móc zapisywać do `/data`. Nie uruchamiaj wielu instancji na tym
samym katalogu. Compose daje 15 sekund na graceful shutdown.

## Gotowy obraz GHCR

Obraz wieloarchitekturowy (`linux/amd64`, `linux/arm64`) ma adres
`ghcr.io/worotyns/mobiki:<tag>`. Użyj [pliku Compose](../../docker-compose.ghcr.yml):

```sh
cp config.docker.example.json config.json
# Ustaw site_name i base_url w config.json.
docker compose -f docker-compose.ghcr.yml pull
docker compose -f docker-compose.ghcr.yml up -d
```

W produkcji przypnij wydanie, np. `1.0.0`. Dostępne są też ruchome tagi `1.0`,
`1` i `latest` dla stabilnych wydań. Jeśli nowy pakiet GHCR jest prywatny,
właściciel musi wybrać **GitHub → Packages → worotyns/mobiki → Package
settings → Change visibility → Public**. Dostęp anonimowy sprawdzisz przez
`docker pull ghcr.io/worotyns/mobiki:1.0.0`.

Aby zaktualizować obraz, zmień tag, wykonaj `docker compose -f
docker-compose.ghcr.yml pull`, a potem `docker compose -f
docker-compose.ghcr.yml up -d`. Przed aktualizacją sprawdź kopię zapasową.

## HTTPS i reverse proxy

Zakończ TLS na zaufanym reverse proxy, np. Caddy, nginx, Traefik lub Fly.io,
i ustaw `base_url` na publiczny adres `https://`. Nie wystawiaj produkcyjnej
instancji do Internetu bez szyfrowania. Proxy powinno przekazywać ruch do
Mobiki na porcie 8080. Mobiki nie ustala originu WebAuthn z nagłówków
forwarded — źródłem prawdy jest `base_url`.

`cookie_secure` domyślnie ma wartość `true`, gdy `base_url` używa HTTPS.
Zmieniaj to ustawienie wyłącznie w uzasadnionej konfiguracji proxy.
`/healthz` zwraca `ok` i nadaje się do kontroli zdrowia kontenera/usługi.

## Backup, aktualizacje i diagnostyka

- [Backup i odtwarzanie](BACKUP.md) opisuje restic, retencję, weryfikację,
  testy restore i spójność danych.
- [Backup Git](GIT_BACKUP.md) jest opcjonalny; nie szyfruje danych ani nie
  zastępuje restic, szczególnie przy dużych assetach.
- Dla assetów w S3 zabezpiecz osobno bucket: [Object storage](OBJECT_STORAGE.md).
- Przy problemach sprawdź `docker compose logs mobiki`, prawa zapisu UID 10001
  do `/data`, obecność `config.json` oraz poprawność HTTPS w `base_url`.
  Po zmianie domeny passkeys zwykle trzeba zarejestrować ponownie.
- Jeśli upload assetu pozostaje w toku, sprawdź miejsce na dysku i logi.
  Serwer wznawia oczekujące joby po starcie; worker można uruchomić poleceniem
  `mobiki worker assets --once -config config.json -data /data`.

## Bezpieczeństwo wdrożenia

Ogranicz dostęp do wolumenu danych, konfiguracji i zmiennych sekretów.
Korzystaj z prywatnego bucketa S3 i uprawnień minimalnych. Backupuj
`data_dir` oraz konfigurację, ale nie umieszczaj `.env`, haseł restic ani
poświadczeń chmurowych w repozytorium. Mobiki nie ma prywatnych stron ani ról:
opublikowane strony są publiczne, a każdy zalogowany autor może je edytować.
Zobacz [audyt bezpieczeństwa](SECURITY_AUDIT.md) i
[ograniczenia MVP](../../README.pl.md#ograniczenia-i-zakres-mvp).
