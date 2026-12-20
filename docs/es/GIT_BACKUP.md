# Copia de seguridad Git opcional

[English](../en/GIT_BACKUP.md) · [Polski](../pl/GIT_BACKUP.md) · Español

La copia Git es opcional e independiente del historial de revisiones de Mobiki.
[`scripts/git-backup.sh`](../../scripts/git-backup.sh) guarda los archivos
seleccionados del directorio de datos en commits y los envía a un repositorio
remoto. No sustituye a [restic](BACKUP.md): Git no cifra los datos y puede
conservar para siempre archivos binarios grandes.

## Requisitos y opciones

El script requiere `git`, `bash`, el directorio de datos, un repositorio
remoto y credenciales. Acepta variables de entorno y las siguientes opciones:

| Variable | Opción | Valor/uso predeterminado |
|---|---|---|
| `MOBIKI_DATA_DIR` | `--data-dir PATH` | `./data` |
| `GIT_REMOTE_URL` | `--remote-url URL` | Remote `origin`; obligatorio si no existe |
| `GIT_BRANCH` | `--branch NAME` | `main` |
| `GIT_USER_NAME` | `--user-name NAME` | `Mobiki Backup` |
| `GIT_USER_EMAIL` | `--user-email EMAIL` | `mobiki-backup@localhost` |
| `GIT_SSH_KEY_FILE` | `--ssh-key-file PATH` | Clave privada opcional |
| `GIT_BACKUP_INCLUDE_DRAFTS` | `--include-drafts` / `--no-drafts` | `0` |
| `GIT_BACKUP_INCLUDE_ASSETS` | `--include-assets` / `--no-assets` | `1` |

Los valores booleanos aceptan `0/1`, `true/false`, `yes/no` y `on/off`. Por
defecto se incluyen `pages/`, `authors/`, `.gitignore` y `assets/`; se excluyen
los borradores. También se excluyen índices, sesiones, secretos, archivos de
entorno, registros, cachés, temporales y trabajos de carga. El `.gitignore`
generado y las reglas de `.git/info/exclude` añaden protección.

## Configuración y ejecución

Usa un repositorio remoto **privado y vacío**. Se recomienda una clave SSH
deploy con acceso de escritura solo a ese repositorio; verifica la clave del
host y conserva la clave privada fuera de `data_dir`. Para HTTPS, usa un
credential helper o askpass, nunca incluyas el token en la URL remota.

```sh
export MOBIKI_DATA_DIR=/var/lib/mobiki/data
export GIT_REMOTE_URL=git@github.com:tu-cuenta/mobiki-backup.git
export GIT_BRANCH=main
export GIT_USER_NAME="Mobiki Backup"
export GIT_USER_EMAIL=backup@example.com
export GIT_SSH_KEY_FILE="$HOME/.ssh/mobiki-backup"
../../scripts/git-backup.sh
```

La primera ejecución inicializa el repositorio, configura la identidad local
de Git y `origin`, crea un commit y publica la rama. Las ejecuciones siguientes
no crean commits vacíos. Un rechazo del push produce un error; el script nunca
usa `push --force`, `reset`, `clean` ni rebase automático.

Programa el script con un timer de systemd o cron. Guarda las credenciales en
un archivo de entorno con permisos restringidos y fuera del repositorio. El
[sidecar opcional de Compose](../../docker-compose.git-backup.yml) comparte el
volumen `mobiki-data`:

```sh
docker compose -f docker-compose.yml -f docker-compose.git-backup.yml \
  --profile git-backup run --rm git-backup
```

## Restauración y seguridad

Consulta el historial con `git -C <data-dir> log --oneline`. Restaura archivos
con cuidado, preferiblemente con Mobiki detenido; escribe primero en un
archivo temporal y renómbralo de forma atómica. Después reinicia Mobiki o llama
a `POST /api/reindex` con autenticación. No reemplaces una revisión sin validar
el manifiesto relacionado.

Mantén privado el remote: Git no cifra páginas, autores ni recursos. Usa
credenciales con permisos mínimos, excluye borradores salvo que los necesites
y considera `GIT_BACKUP_INCLUDE_ASSETS=0` si hay muchos archivos grandes.
Nunca guardes tokens o claves privadas en el directorio de datos. Para una
recuperación completa, usa [restic](BACKUP.md) y prueba las restauraciones.
