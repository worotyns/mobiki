# Copias de seguridad y restauración

[English](../en/BACKUP.md) · [Polski](../pl/BACKUP.md) · Español

El método recomendado es [restic](https://restic.net/), que crea instantáneas
cifradas y deduplicadas del directorio de datos y de la configuración de
Mobiki. Git es un complemento opcional, no sustituye a restic: consulta
[Copia Git](GIT_BACKUP.md). Si guardas recursos en S3, protege el bucket por
separado; consulta [Almacenamiento de objetos](OBJECT_STORAGE.md).

## Qué guardar

Haz copia de `data_dir` y del archivo de configuración (normalmente
`config.json`):

- `pages/`: manifiestos de páginas publicadas y revisiones Markdown/JSON
  inmutables.
- `authors/`: perfiles y credenciales públicas WebAuthn. Sin esta carpeta,
  los autores no podrán iniciar sesión después de restaurar.
- `assets/`: archivos cargados si se utiliza el backend de sistema de archivos.
- `drafts/`: trabajo sin publicar; decide si quieres incluirlo.
- `config.json`: en especial `base_url`, que determina el RP ID/origen WebAuthn.

No es necesario guardar `indexes/` (caché reconstruible), `upload-jobs/`,
archivos temporales, registros, `.env` ni directorios de secretos. Con
`asset_storage.backend: "s3"`, los objetos están en el bucket y no en
`data/assets/`; protégelo con versionado, replicación u otra copia. No pierdas
la contraseña de restic: sin ella no podrás descifrar las instantáneas.

La publicación es atómica para cada página, pero una copia en caliente no es
una transacción de todas las páginas. Para obtener una instantánea coherente,
detén Mobiki o ejecuta la copia cuando no haya ediciones ni publicaciones.
Los borradores copiados mientras el servidor funciona son una mejor tentativa.

## Restic con Docker Compose

`docker-compose.backup.yml` se usa con comandos puntuales `run --rm`, no con
`up -d`. Monta `./data` y `./config.json` en solo lectura, el archivo de
contraseña, el repositorio en `/repository` y un directorio temporal de
restauración en `/restore`. Crea la contraseña y el repositorio fuera del
código fuente:

```sh
cp .env.example .env
cp config.example.json config.json
mkdir -p secrets && chmod 700 secrets
umask 077
openssl rand -base64 48 > secrets/restic-password
chmod 600 secrets/restic-password
docker compose -f docker-compose.backup.yml run --rm restic init
```

Crea una instantánea:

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

Los borradores se incluyen por defecto. Para excluirlos, añade
`--exclude /data/drafts`. En repositorios remotos, define
`RESTIC_REPOSITORY` y las credenciales del proveedor en `.env` (sin incluirlo
en Git); no pongas credenciales en archivos Compose.

Revisa y verifica las instantáneas periódicamente:

```sh
docker compose -f docker-compose.backup.yml run --rm restic snapshots --host mobiki
docker compose -f docker-compose.backup.yml run --rm restic check --host mobiki --tag mobiki
docker compose -f docker-compose.backup.yml run --rm restic forget \
  --host mobiki --tag mobiki --keep-daily 7 --keep-weekly 4 --keep-monthly 6 --prune
```

De vez en cuando, ejecuta `check --read-data-subset=10%` para una verificación
más profunda. El script de host
[`scripts/backup-restic.sh`](../../scripts/backup-restic.sh) ofrece las
operaciones `init`, `backup`, `snapshots` y `check`; usa variables como
`RESTIC_REPOSITORY`, `RESTIC_PASSWORD_FILE`, `MOBIKI_DATA_DIR`,
`MOBIKI_CONFIG_FILE` y `MOBIKI_BACKUP_DRAFTS`.

## Restaurar de forma segura

Primero restaura siempre en un directorio nuevo. No sobrescribas producción
sin conservar una copia de respaldo:

```sh
export RESTIC_RESTORE_PATH="$(pwd)/../mobiki-restore"
mkdir -p "$RESTIC_RESTORE_PATH"
docker compose -f docker-compose.backup.yml run --rm restic \
  restore latest --host mobiki --target /restore
```

Inspecciona `data/` y `config.json` restaurados y detén Mobiki. Aparta el
directorio actual, copia los datos recuperados, elimina `data/indexes/` para
reconstruir los índices y comprueba la propiedad de los archivos. En el
contenedor el UID/GID predeterminado es `10001:10001`. Recupera también la
configuración correspondiente: cambiar `base_url` invalida las passkeys
existentes. Reinicia Mobiki, verifica `/healthz`, páginas y recursos, y prueba
el inicio de sesión. Las sesiones están en memoria y se pierden al reiniciar.

Para recuperar una página, usa `restic restore <snapshot-id> --target /restore
--include '/data/pages/<ruta>'`. Para extraer un archivo:
`restic dump <snapshot-id> /data/pages/<ruta>/revisions/NNNNNN/page.md`.
Valida juntos el manifiesto y las revisiones antes de sustituir una página en
producción. Tras editar archivos externamente, reinicia el servidor o llama a
`POST /api/reindex` con autenticación.

Prueba restauraciones con frecuencia en otro directorio y puerto. Consulta
también la [guía de despliegue](DEPLOYMENT.md) y la
[guía detallada en polaco](../pl/BACKUP.md).
