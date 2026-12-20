# Guía de despliegue

[English](../en/DEPLOYMENT.md) · [Polski](../pl/DEPLOYMENT.md) · Español

Esta guía cubre una única instancia de Mobiki con Docker Compose o la imagen
precompilada de GitHub Container Registry (GHCR). Para Fly.io, consulta el
[ejemplo completo de Fly.io](../../examples/fly.io/README.es.md). Mobiki es
un único proceso que debe usar un solo directorio de datos.

## Requisitos y configuración

Elige el origen HTTPS definitivo antes de crear el primer autor. Configura
`base_url` con ese origen exacto, por ejemplo `https://wiki.example.com`.
Las passkeys de WebAuthn están vinculadas al RP ID y al origen derivados de
`base_url`; si cambias el dominio después, los usuarios tendrán que registrar
de nuevo sus passkeys.

Usa `config.docker.example.json` como base para contenedores. El archivo debe
existir y se monta como solo lectura en `/app/config.json`; el directorio de
datos se monta aparte en `/data`. Configura `site_name`, `base_url`, `data_dir`
(`/data` en el contenedor) y, si hacen falta, `lang`, `favicon`, `seo`,
`og_image`, `sections`, `asset_storage` y los límites de carga. No guardes
credenciales en el JSON. Las credenciales S3 se proporcionan mediante
`MOBIKI_S3_*` o la cadena de credenciales de AWS.

## Docker Compose

```sh
cp config.docker.example.json config.json
# Configura site_name y base_url antes de crear el primer autor.
docker compose up -d --build
curl -fsS http://localhost:8080/healthz
```

La respuesta esperada es `ok`. El [Dockerfile](../../Dockerfile) compila un
binario Go estático con `golang:1.27.5-alpine` y lo ejecuta en `alpine:3.22`
con UID/GID `10001`. Expone el puerto `8080`, declara `/data` como volumen y
comprueba `/healthz`. Compose usa un volumen con nombre que hereda la propiedad
del directorio del contenedor. Para montar un directorio del host:

```sh
mkdir -p data
sudo chown -R 10001:10001 data
```

El proceso necesita permisos de escritura en `/data`. No ejecutes varias
instancias con el mismo directorio. Compose permite 15 segundos para el cierre
ordenado.

## Imagen de GHCR

La imagen multi-arquitectura (`linux/amd64`, `linux/arm64`) está en
`ghcr.io/worotyns/mobiki:<tag>`. Utiliza el [archivo Compose](../../docker-compose.ghcr.yml):

```sh
cp config.docker.example.json config.json
# Define site_name y base_url en config.json.
docker compose -f docker-compose.ghcr.yml pull
docker compose -f docker-compose.ghcr.yml up -d
```

En producción, fija una versión como `1.0.0`. También hay etiquetas móviles
`1.0`, `1` y `latest` para versiones estables. Si el primer paquete publicado
en GHCR es privado, un propietario debe elegir **GitHub → Packages →
worotyns/mobiki → Package settings → Change visibility → Public**. Comprueba
el acceso anónimo con `docker pull ghcr.io/worotyns/mobiki:1.0.0`.

Para actualizar, cambia la etiqueta y ejecuta `docker compose -f
docker-compose.ghcr.yml pull` seguido de `docker compose -f
docker-compose.ghcr.yml up -d`. Verifica primero que tienes una copia válida.

## HTTPS y proxy inverso

Termina TLS en un proxy inverso de confianza, como Caddy, nginx, Traefik o
Fly.io, y configura `base_url` con el origen público `https://`. No expongas
una instancia de producción sin cifrado. El proxy debe reenviar las peticiones
a Mobiki en el puerto 8080. Mobiki no obtiene el origen WebAuthn de cabeceras
forwarded: `base_url` es la referencia autoritativa.

`cookie_secure` vale `true` por defecto si `base_url` usa HTTPS. Cámbialo solo
si la arquitectura del proxy lo requiere expresamente. `/healthz` devuelve
`ok` y sirve para las comprobaciones de salud.

## Copias, actualizaciones y solución de problemas

- Consulta [Copias de seguridad y restauración](BACKUP.md) para restic,
  retención, verificación, pruebas de restauración y coherencia de datos.
- La [copia Git](GIT_BACKUP.md) es opcional; no cifra los datos ni sustituye
  a restic, especialmente si hay archivos grandes.
- Si usas S3 para los recursos, protege el bucket por separado:
  [Almacenamiento de objetos](OBJECT_STORAGE.md).
- Ante errores, revisa `docker compose logs mobiki`, los permisos de escritura
  de UID 10001 en `/data`, que `config.json` esté montado y que `base_url`
  use el origen HTTPS correcto. Si cambió el dominio, quizá debas registrar
  de nuevo las passkeys.
- Si una carga queda pendiente, comprueba el espacio de disco y los registros.
  El servidor reanuda los trabajos pendientes al arrancar; también puedes
  ejecutar `mobiki worker assets --once -config config.json -data /data`.

## Seguridad del despliegue

Restringe el acceso al volumen de datos, la configuración y las variables
secretas. Usa un bucket S3 privado y credenciales con permisos mínimos. Haz
copias de `data_dir` y de la configuración, pero no incluyas `.env`, contraseñas
de restic ni credenciales de nube en el repositorio. Mobiki no ofrece páginas
privadas ni roles: todas las páginas publicadas son públicas y cualquier autor
autenticado puede editarlas. Consulta la [auditoría de seguridad](SECURITY_AUDIT.md)
y las [limitaciones del MVP](../../README.es.md#alcance-y-limitaciones-del-mvp).
