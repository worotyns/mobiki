# Opcjonalny S3-compatible object storage i asynchroniczne uploady assetów

[English](../en/OBJECT_STORAGE.md) · Polski · [Español](../es/OBJECT_STORAGE.md)

Strony, rewizje, autorzy i szkice Mobiki pozostają w lokalnym systemie plików.
Opcjonalnie treści i metadane assetów mogą być przechowywane w usłudze zgodnej
z S3, np. AWS S3, Cloudflare R2, Backblaze B2 lub Garage. Backend korzysta z
AWS SDK for Go v2; obsługuje własny endpoint i adresowanie path-style.

## Konfiguracja

Domyślny backend to `filesystem`. Ustaw `asset_storage.backend` na `s3` i
uzupełnij konfigurację:

```json
{
  "max_asset_bytes": 10485760,
  "max_video_bytes": 262144000,
  "upload_async_threshold_bytes": 8388608,
  "asset_storage": {
    "backend": "s3",
    "s3": {
      "endpoint": "https://<ACCOUNT_ID>.r2.cloudflarestorage.com",
      "bucket": "mobiki-assets",
      "region": "auto",
      "prefix": "assets/",
      "path_style": true
    }
  }
}
```

| Pole | Znaczenie |
|---|---|
| `asset_storage.backend` | `filesystem` (domyślnie) lub `s3`. |
| `s3.endpoint` | Bazowy URL `http(s)://host[:port]`; pusty wybiera AWS S3. Ścieżki, userinfo, query i fragmenty są odrzucane. |
| `s3.bucket` | Nazwa bucketa, wymagana dla S3. |
| `s3.region` | Region podpisywania, np. `eu-central-1`, `auto` dla R2; wymagany dla S3. |
| `s3.prefix` | Opcjonalny prefiks kluczy; normalizowany do końcowego `/`. `..`, ścieżki absolutne, białe znaki i znaki sterujące są odrzucane. |
| `s3.path_style` | Adresowanie `endpoint/bucket/key`; domyślnie `true`, dla AWS można ustawić `false`. |
| `upload_async_threshold_bytes` | Limit synchronizowanego zapisu dla filesystem (8 MiB domyślnie); większe pliki i wszystkie uploady S3 są asynchroniczne. |

Nie dodawaj kluczy ani haseł do `config.json`. Poświadczenia pochodzą ze
zmiennych środowiskowych:

```dotenv
MOBIKI_S3_ACCESS_KEY_ID=
MOBIKI_S3_SECRET_ACCESS_KEY=
MOBIKI_S3_SESSION_TOKEN=
```

Gdy ich brakuje, używany jest standardowy łańcuch AWS (`AWS_ACCESS_KEY_ID`,
`AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, shared config, role IAM lub
workload identity). Jeśli ustawiono `MOBIKI_S3_ACCESS_KEY_ID`, wymagany jest
także sekret. Sekrety nie trafiają do plików jobów, logów ani odpowiedzi API.

## Układ i bezpieczeństwo bucketa

Klucze są deterministyczne i oparte na ID assetu:

```text
<prefix><kind>/<asset-id>/content
<prefix><kind>/<asset-id>/asset.json
```

`kind` to `images`, `audio`, `video` lub `attachments`; ID pasuje do
`^asset-[a-z0-9]{6,32}$`. Nazwy uploadowanych plików nie są używane jako
klucze. Zalecenia: bucket prywatny, wyłączony public access, TLS, szyfrowanie
po stronie dostawcy oraz ograniczone uprawnienia `s3:PutObject`,
`s3:GetObject`, `s3:DeleteObject` tylko do właściwego prefiksu. Listing bucketa
nie jest wymagany. Rozważ versioning/replikację i nie ustawiaj lifecycle
usuwającego aktywne assety. Mobiki nie tworzy presigned URL-i: obsługuje
`GET/HEAD /assets/{id}` samodzielnie i zwraca zweryfikowane nagłówki
`Content-Type`, `nosniff`, `Content-Disposition` i cache.

## Asynchroniczny worker

Upload `POST /api/assets` jest strumieniowany do prywatnego pliku staging
`<data_dir>/upload-jobs/staging/<job-id>.part` (katalog `0700`, plik `0600`).
Filesystem zapisuje pliki do `upload_async_threshold_bytes` synchronicznie
(odpowiedź `201`); większe uploady i wszystkie uploady S3 tworzą trwały job,
uruchamiają worker i zwracają `202` oraz `status_url`. Status sprawdza się
przez `GET /api/assets/uploads/{jobID}`; dostęp ma wyłącznie autor joba.

Serwer uruchamia własny plik wykonywalny:

```text
mobiki worker assets --once -config <config> -data <data_dir>
```

Joby są idempotentne, przetwarzanie chronią claim files, a po restarcie
oczekujące joby są wznawiane. `--once` opróżnia kolejkę i kończy działanie;
bez niego worker odpytuje ją aż do sygnału zamknięcia. Joby zakończone są
przechowywane przez 24 godziny. `data/upload-jobs/` jest stanem tymczasowym i
nie powinien trafiać do backupu.

## Migracja, backup i ograniczenia

Zmiana backendu nie przenosi ani nie usuwa automatycznie istniejących assetów.
Zatrzymaj serwer, zrób kopię `data/assets/` i konfiguracji, a następnie prześlij
każdy plik `content` i `asset.json` do klucza o powyższym układzie. Zweryfikuj
kilka obiektów przed przełączeniem konfiguracji. Nie usuwaj lokalnej kopii
przed weryfikacją. Przy backendzie S3 bucket jest źródłem prawdy dla assetów;
restic nadal backupuje strony, rewizje, autorów, szkice i konfigurację.
Szczegóły: [backup i restore](BACKUP.md).

Kolejka i staging pozostają lokalne; `data_dir` musi pomieścić największy
upload w toku (do `max_video_bytes`). Współdzielenie katalogu danych przez
wiele procesów Mobiki nie jest obsługiwane. W tym wydaniu nie ma HTTP Range,
API usuwania assetów ani automatycznego zarządzania retencją bucketa.
