# Mobiki en Fly.io

[English](README.md) · [Polski](README.pl.md) · Español

Ejemplo completo para desplegar Mobiki en [Fly.io](https://fly.io/): una
Machine, un volumen persistente `/data`, HTTPS/passkeys, configuración mediante
la imagen y variables de entorno, y scheduler de copias dentro del contenedor
para **restic** y, opcionalmente, **Git**.

## Componentes y requisitos

`fly.toml` configura el puerto HTTP `8080`, HTTPS forzado, healthcheck
`/healthz`, un volumen `mobiki_data` montado en `/data` y sin scale-to-zero.
El Dockerfile wrapper usa por defecto `ghcr.io/worotyns/mobiki:1.0.0` (se puede
cambiar con `BASE_IMAGE`) e instala Git/SSH, restic `0.20.0`, supervisord,
supercronic, su-exec y jq. El entrypoint prepara volumen, configuración y
secretos, y después reduce privilegios a UID/GID `10001`. Supervisord ejecuta
Mobiki y el scheduler; supercronic lanza `backup-cron.sh` cada hora en el
minuto 17 UTC. Puedes desactivarlo con `BACKUP_SCHEDULER=off`.

Fly no comparte un volumen entre varias Machines. Las sesiones y locks de
Mobiki viven en memoria: **usa exactamente una Machine y un proceso Mobiki**.
No habilites escalado horizontal ni scale-to-zero.

Consulta la [guía general de despliegue](../../docs/es/DEPLOYMENT.md),
[copias y restauración](../../docs/es/BACKUP.md) y
[copia Git](../../docs/es/GIT_BACKUP.md).

Necesitas una cuenta Fly.io, `flyctl`, el repositorio Mobiki clonado y, para
copias, un repositorio restic externo y/o remote Git privado. Ejecuta las
órdenes de build y deploy desde la raíz del repositorio.

## Configura la aplicación y el volumen

Edita `examples/fly.io/fly.toml`: define un nombre único para `app` y
`primary_region`. Decide la URL HTTPS antes de registrar autores. Puedes
editar `examples/fly.io/config.fly.example.json` o establecer sobrescrituras:

```toml
[env]
BACKUP_SCHEDULER = "on"
MOBIKI_BASE_URL = "https://mobiki-example.fly.dev"
MOBIKI_SITE_NAME = "Mi wiki"
```

`MOBIKI_BASE_URL` debe ser un origen HTTPS real; el placeholder `REPLACE_ME`
impide el arranque. Las passkeys WebAuthn están vinculadas al dominio de
`base_url`; un cambio posterior exige registrarlas de nuevo. Para un dominio
propio, añade un certificado con `fly certs add <domain> -a <app>`.

Crea una aplicación y un volumen en la región elegida:

```sh
fly apps create mobiki-example
fly volumes create mobiki_data --region fra --size 1 --snapshot-retention 7 -a mobiki-example
```

El nombre debe coincidir con `[mounts].source` en `fly.toml`. Mantén un volumen
y una Machine. Si usas `fly launch`, verifica que no haya sobrescrito el TOML
y crea el volumen si hace falta.

## Secretos y copias

Usa `fly secrets set`; no guardes secretos en el repositorio, `fly.toml` ni
la imagen. `fly secrets list -a mobiki-example` muestra nombres/digests.
Establecer secretos en una app reinicia la Machine.

### Restic (recomendado)

Genera una contraseña aleatoria robusta y conserva una copia en un gestor de
contraseñas. Si la pierdes, no podrás recuperar el repositorio:

```sh
umask 077
openssl rand -base64 48 | tr -d '\n' > restic-password.txt
```

Ejemplo con S3 (el bucket debe existir):

```sh
fly secrets set -a mobiki-example \
  RESTIC_REPOSITORY="s3:s3.eu-central-1.amazonaws.com/mobiki-backups" \
  AWS_ACCESS_KEY_ID="REPLACE_ME" \
  AWS_SECRET_ACCESS_KEY="REPLACE_ME" \
  AWS_DEFAULT_REGION="eu-central-1" \
  RESTIC_PASSWORD_B64="$(base64 < restic-password.txt | tr -d '\n')"
```

Para Backblaze B2 usa `RESTIC_REPOSITORY="b2:mobiki-backups"`,
`B2_ACCOUNT_ID` y `B2_ACCOUNT_KEY`. El entrypoint decodifica
`RESTIC_PASSWORD_B64` en un archivo con permisos `0600` y define
`RESTIC_PASSWORD_FILE`. También se admite `RESTIC_PASSWORD`. Opciones:
`MOBIKI_BACKUP_DRAFTS=0`, `RESTIC_CHECK_AFTER_BACKUP=0`, `RESTIC_HOST`,
`RESTIC_TAG` y `RESTIC_KEEP_DAILY`/`WEEKLY`/`MONTHLY`.

Inicializa una vez después del despliegue:

```sh
fly ssh console -C "/usr/local/bin/restic-ctl.sh init" -a mobiki-example
```

### Copia Git opcional para texto

Crea un remote **privado y vacío**. Para SSH, crea una deploy key, dale acceso
de escritura solo a ese repositorio y verifica la huella oficial de GitHub.
Envía la clave y `known_hosts` como secretos base64:

```sh
ssh-keygen -t ed25519 -N '' -C mobiki-backup-fly -f ./mobiki-backup-key
ssh-keyscan -t ed25519 github.com > ./mobiki-known-hosts
fly secrets set -a mobiki-example \
  GIT_REMOTE_URL="git@github.com:REPLACE_ME/mobiki-backup.git" \
  GIT_SSH_PRIVATE_KEY_B64="$(base64 < ./mobiki-backup-key | tr -d '\n')" \
  GIT_KNOWN_HOSTS_B64="$(base64 < ./mobiki-known-hosts | tr -d '\n')"
rm -f ./mobiki-backup-key ./mobiki-known-hosts
```

Para HTTPS, define `GIT_REMOTE_URL`, `GIT_HTTPS_TOKEN` y `GIT_HTTPS_USER`
(normalmente `x-access-token` para GitHub u `oauth2` para GitLab). El token
se entrega mediante entorno/askpass, no en la URL. El script nunca hace force
push. Git no cifra los datos y conserva los recursos grandes en su historial;
considera `GIT_BACKUP_INCLUDE_ASSETS=0` y usa restic. Por defecto
`GIT_BACKUP_INCLUDE_DRAFTS=0` y `GIT_BRANCH=main`.

## Despliegue y comprobación

Desde la raíz del repositorio:

```sh
fly deploy -c examples/fly.io/fly.toml
```

La imagen wrapper usa `ghcr.io/worotyns/mobiki:1.0.0`; puedes cambiarla con
`--build-arg BASE_IMAGE=ghcr.io/worotyns/mobiki:<tag>`. Comprueba:

```sh
fly logs -a mobiki-example
curl -fsS https://mobiki-example.fly.dev/healthz
```

Registra el primer autor en `https://mobiki-example.fly.dev/register`. Crea
una página de prueba en `/create`. Comprueba procesos y volumen:

```sh
fly ssh console -C "supervisorctl -c /etc/mobiki/supervisord.conf status" -a mobiki-example
fly ssh console -C "ls -la /data && df -h /data" -a mobiki-example
```

Ejecuta una copia manual y revisa snapshots y registros:

```sh
fly ssh console -C "/usr/local/bin/backup-cron.sh" -a mobiki-example
fly ssh console -C "/usr/local/bin/restic-ctl.sh snapshots" -a mobiki-example
fly logs -a mobiki-example
```

El scheduler se ejecuta cada hora en el minuto 17 UTC. Un error de backup se
registra pero no detiene Mobiki. Para cambiar el horario, edita
`examples/fly.io/crontab` y vuelve a desplegar.

## Restauración

Las instantáneas de volumen Fly (retención de siete días en este ejemplo) son
una capa adicional, no una copia externa. Usa
`fly volumes snapshots create <volume-id>` y
`fly volumes snapshots list <volume-id>`; para rollback, restaura a un volumen
nuevo.

Con restic, detén procesos y restaura primero a staging:

```sh
fly ssh console -C "supervisorctl -c /etc/mobiki/supervisord.conf stop all" -a mobiki-example
fly ssh console -C "/usr/local/bin/restic-raw.sh restore latest --host mobiki --target /tmp/mobiki-restore" -a mobiki-example
```

Inspecciona `/tmp/mobiki-restore/data`, conserva una copia de respaldo y copia
los datos recuperados a `/data`. Repara permisos con
`chown -R 10001:10001 /data` y elimina `/data/indexes` para reconstruirlos.
La configuración efectiva se genera desde la imagen y el entorno; ajusta allí
`base_url`/`site_name`, no reemplaces `/run/mobiki/config.json`. Reinicia
`mobiki` y `scheduler` con `supervisorctl`, y comprueba HTTPS, `/healthz`,
páginas, recursos y passkeys. Consulta la [guía completa de restic](../../docs/es/BACKUP.md).

Para un archivo desde Git, usa `git -C /data show <commit>:pages/.../page.md`.
Escribe a un archivo temporal y renómbralo de forma atómica, o detén Mobiki;
después reinicia o llama a `POST /api/reindex` con autenticación.

## Actualizaciones y resolución de problemas

Para actualizar Mobiki, cambia `BASE_IMAGE` o despliega con
`--build-arg BASE_IMAGE=ghcr.io/worotyns/mobiki:<tag>`. El volumen y los
secretos persisten. Revisa los logs y `/healthz`; evita desplegar durante una
copia en curso. Para cambiar restic, actualiza `RESTIC_VERSION` fijada y prueba
una restauración.

Si no arranca, busca un `base_url` HTTPS vacío o con placeholder, y comprueba
nombre/región de la app y montaje del volumen. Usa `supervisorctl status` para
los procesos y `df -h /data` para el espacio. Puedes desactivar el scheduler
con `BACKUP_SCHEDULER=off` y volver a desplegar; los comandos manuales
`backup-cron.sh` siguen disponibles.

## Seguridad y límites

El entrypoint empieza como root brevemente para preparar el volumen Fly y
crear secretos con modo `0600`; después ejecuta Mobiki, scheduler y
supervisord con UID/GID `10001`. El `chown` recursivo puede retrasar el inicio
en volúmenes grandes. `supervisorctl` usa un socket local `0700`, no público;
el acceso SSH a la Machine es privilegiado.

Este ejemplo mantiene una Machine activa 24/7 y genera costes de Machine,
volumen e instantáneas. Las snapshots Fly no son una copia externa 3-2-1:
usa restic en un repositorio externo y prueba la restauración. Git es opcional,
no cifra y conserva los binarios grandes en el historial. Consulta la
[auditoría de seguridad](../../docs/es/SECURITY_AUDIT.md).
