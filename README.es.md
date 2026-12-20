# Mobiki

[English](README.md) | [Polski](README.pl.md) | Español

Mobiki es un motor wiki ligero, autoalojado y escrito en Go, pensado primero
para móviles. Funciona como **un único proceso con un único directorio de
datos**: no requiere SQLite, SPA, microservicios ni servicios externos. Las
páginas son archivos Markdown normales con metadatos JSON, fáciles de leer,
copiar, respaldar y versionar con Git.

**Estado: 1.0.0 (MVP).** El alcance es estable; los límites deliberados se
describen en [Limitaciones del MVP](#alcance-y-limitaciones-del-mvp).

## Contenido

- [Funciones](#funciones)
- [Inicio rápido](#inicio-rápido)
- [Docker, GHCR y Fly.io](#docker-ghcr-y-flyio)
- [Configuración](#configuración)
- [Datos y copias](#datos-y-copias-de-seguridad)
- [Markdown, almacenamiento y revisiones](#markdown-almacenamiento-y-revisiones)
- [Seguridad](#seguridad)
- [MCP](#mcp-model-context-protocol)
- [Páginas iniciales](#páginas-iniciales)
- [Desarrollo y pruebas](#desarrollo-y-pruebas)
- [Licencia](#licencia)
- [Limitaciones del MVP](#alcance-y-limitaciones-del-mvp)

## Funciones

- **Archivos como fuente de verdad:** Markdown limpio (`page.md`) y JSON
  (`page.json`), sin base de datos. Los índices de búsqueda, enlaces inversos,
  páginas y autores se reconstruyen a partir de los archivos.
- **HTML renderizado en el servidor:** no hace falta JavaScript para leer.
  Alpine.js gestiona interacciones pequeñas y Tiptap/ProseMirror se carga solo
  en el editor.
- **Páginas y navegación:** rutas legibles, secciones jerárquicas, breadcrumbs,
  `/index`, `/recent`, `/random`, `/search`, `/on-this-day` y backlinks.
  `/create` abre el formulario de página nueva; una petición `GET` nunca crea
  páginas.
- **Editor, borradores y revisiones:** el autosave guarda borradores, publicar
  es explícito y crea una revisión inmutable de forma atómica. Se puede
  comparar y restaurar el historial (restaurar crea una revisión nueva). El
  editor también admite tablas GFM (insertar, añadir/eliminar filas y columnas,
  alineación de columnas).
- **Passkeys/WebAuthn:** autenticación sin contraseña y varias passkeys por
  autor. No existe recuperación si se pierden todas las claves.
- **PWA mobile-first:** interfaz adaptable e instalable. El service worker
  almacena solo recursos estáticos.
- **Recursos:** imágenes, audio, vídeo y adjuntos con validación MIME, detección
  de contenido y límites de carga. Almacenamiento S3 opcional y cola asíncrona.
- **Mermaid:** diagramas en bloques de código `mermaid`; la fuente sigue
  disponible y el navegador genera SVG seguro.
- **SEO y Open Graph:** metadatos automáticos o manuales, tarjeta SVG dinámica,
  `og_image` opcional y favicon alojado localmente.
- **Código abierto:** licencia MIT; consulta [LICENSE](LICENSE).

## Inicio rápido

### Requisitos

- Go 1.26+ (el proyecto fija Go toolchain 1.27.5).
- Node.js 20+ solo para reconstruir los bundles del editor/Mermaid o ejecutar
  pruebas JavaScript.
- Docker/Podman opcional.

### Ejecución local

```sh
cp config.example.json config.json
go run ./cmd/mobiki -config config.json
```

Abre `http://localhost:8080`, entra en **Login / Register** y crea un autor
con passkey. WebAuthn funciona por HTTP en `localhost`; en producción se
requieren HTTPS y un `base_url` que coincida con el origen público.

Para compilar un binario:

```sh
go build -o bin/mobiki ./cmd/mobiki
./bin/mobiki -config config.json
```

La CLI: `mobiki [flags]` inicia el servidor, `mobiki seed [flags]` publica
páginas iniciales y `mobiki worker assets [--once] [flags]` procesa cargas
asíncronas. Las opciones comunes son `-config` y `-data`; el servidor también
admite `-addr` y `-version`. Seed acepta `-lang en|pl|es|all` (predeterminado
`en`) y `-dry-run`.

## Docker, GHCR y Fly.io

### Docker Compose

```sh
cp config.docker.example.json config.json
# Configura site_name y base_url, por ejemplo https://wiki.example.com
docker compose up -d --build
curl -fsS http://localhost:8080/healthz
```

La respuesta esperada es `ok`. La imagen compila un binario estático y lo
ejecuta sin root con UID/GID `10001`; el volumen de datos es `/data` y el
puerto es `8080`. El volumen con nombre hereda el propietario de la imagen.
Para montar un directorio del host:

```sh
mkdir -p data
sudo chown -R 10001:10001 data
```

Consulta la [guía de despliegue](docs/es/DEPLOYMENT.md) para HTTPS, permisos,
actualizaciones y resolución de problemas.

### Imagen GHCR precompilada

Imagen multi-arquitectura: `ghcr.io/worotyns/mobiki:<tag>` (`linux/amd64`,
`linux/arm64`). Configura el archivo y ejecuta:

```sh
docker compose -f docker-compose.ghcr.yml pull
docker compose -f docker-compose.ghcr.yml up -d
```

En producción, fija una versión, por ejemplo `1.0.0`. Si el paquete GHCR es
privado, el propietario debe cambiar su visibilidad a pública en **GitHub →
Packages → worotyns/mobiki → Package settings**.

### Fly.io

Instrucciones completas en español:
[examples/fly.io/README.es.md](examples/fly.io/README.es.md). Mantén una sola
Machine, un volumen y un proceso Mobiki; no habilites escalado horizontal ni
scale-to-zero.

## Configuración

El archivo JSON puede omitirse; se aplicarán los valores predeterminados.
Empieza por `config.example.json` o `config.docker.example.json`. Los campos
desconocidos o no válidos detienen el arranque.

| Campo | Predeterminado | Descripción |
|---|---|---|
| `site_name` | `"Mobiki"` | Nombre de la wiki y nombre visible RP de WebAuthn. |
| `lang` | `"en"` | Idioma de la interfaz: `en`, `pl` o `es`. Es independiente del idioma seed y del contenido de las páginas. |
| `base_url` | `"http://localhost:8080"` | Origen público `http(s)://host`; define RP ID/origen WebAuthn, Secure cookies por defecto y URL canonical/OG. |
| `data_dir` | `"./data"` | Páginas, revisiones, autores, recursos, borradores, trabajos e índices. |
| `listen_addr` | `":8080"` | Dirección de escucha HTTP. |
| `session_ttl` | `"168h"` | Duración Go positiva; las sesiones están en memoria. |
| `page_lock_ttl` | `"15m"` | TTL del lock desde el último cambio real del borrador; heartbeat no lo amplía. |
| `max_asset_bytes` | `10485760` (10 MiB) | Tamaño máximo de imágenes, audio y adjuntos; máximo 1 GiB. |
| `max_video_bytes` | `262144000` (250 MiB) | Tamaño máximo de vídeo; máximo 4 GiB. |
| `upload_async_threshold_bytes` | `8388608` (8 MiB) | Cargas filesystem mayores y todas las cargas S3 se procesan de forma asíncrona. |
| `cookie_secure` | automático | `true` por defecto si `base_url` usa HTTPS; permite sobrescribir Secure cookie. |
| `favicon` | `""` | Ruta local `/assets/asset-<id>` o `/static/<image>`; predeterminado `/static/icons/icon-192.png`. |
| `seo.mode` | `"auto"` | `auto` deriva metadatos de cada página; `manual` aplica valores globales no vacíos y recurre a auto para campos vacíos. |
| `seo.title` | `""` | Título global manual (máx. 120 caracteres). |
| `seo.description` | `""` | Descripción manual (máx. 160 caracteres). |
| `seo.keywords` | `[]` | Hasta 15 palabras clave de 60 caracteres; normalizadas y sin duplicados. |
| `og_image` | `""` / `"auto"` | SVG dinámico o imagen local `/assets/...`, `/static/...` o URL absoluta `http(s)` usada solo como metadato. |
| `sections` | `[]` | Lista `{"path":"...","title":"...","description":"..."}`; ruta única de un segmento y orden en inicio/`/index`. |
| `asset_storage.backend` | `"filesystem"` | `filesystem` o `s3`. |
| `asset_storage.s3.endpoint` | `""` | Endpoint `http(s)://host[:port]`; vacío significa AWS S3. |
| `asset_storage.s3.bucket` | `""` | Nombre del bucket, obligatorio para S3. |
| `asset_storage.s3.region` | `""` | Región de firma, por ejemplo `eu-central-1` o `auto` para R2. |
| `asset_storage.s3.prefix` | `""` | Prefijo opcional; se rechazan `..`, rutas absolutas y espacios. |
| `asset_storage.s3.path_style` | `true` | Usa `endpoint/bucket/key`; `false` para virtual-hosted de AWS. |

Ejemplo mínimo:

```json
{
  "site_name": "Mi wiki",
  "lang": "es",
  "base_url": "https://wiki.example.com",
  "data_dir": "./data",
  "listen_addr": ":8080"
}
```

### Configurar un favicon propio

El campo `favicon` solo acepta rutas locales de imágenes alojadas por Mobiki; las URL externas y las URL `data:` se rechazan. Para usar un icono propio sin recompilar el binario:

1. Sube un PNG cuadrado, SVG, ICO u otra imagen desde el editor o mediante `POST /api/assets`.
2. Copia la ruta devuelta `/assets/asset-<id>`.
3. Configúrala en `config.json` y reinicia Mobiki:

```json
{
  "site_name": "Mi wiki",
  "favicon": "/assets/asset-0123456789abcdef"
}
```

El recurso debe ser una imagen (`image/*`) y se guarda en `data_dir/assets/images`, por lo que permanece tras reiniciar. Si el recurso falta o no es una imagen, Mobiki vuelve al icono predeterminado `/static/icons/icon-192.png`. Como alternativa, `/static/<image>` apunta a un archivo incrustado en el binario desde `web/static/`, lo que requiere añadirlo al repositorio y recompilar. `/favicon.ico` sigue el icono resuelto.

**No guardes secretos en `config.json`.** Proporciona credenciales S3 con
`MOBIKI_S3_ACCESS_KEY_ID`, `MOBIKI_S3_SECRET_ACCESS_KEY` y, opcionalmente,
`MOBIKI_S3_SESSION_TOKEN`, o mediante la cadena estándar de AWS. Consulta el
[README inglés](README.md#configuration) para los límites completos de SEO y
la [guía de almacenamiento](docs/es/OBJECT_STORAGE.md).

## Datos y copias de seguridad

La fuente de verdad son `pages/` y `authors/`, el backend configurado para
recursos (`assets/` local o bucket S3), `drafts/` si se conservan y la
configuración. `indexes/` es una caché; `upload-jobs/` es estado temporal;
sesiones y locks solo viven en memoria. No compartas `data_dir` entre procesos.

- Estándar recomendado: restic cifrado, [copias y restauración](docs/es/BACKUP.md),
  [`docker-compose.backup.yml`](docker-compose.backup.yml) y
  [`scripts/backup-restic.sh`](scripts/backup-restic.sh).
- Copia textual opcional con auto-commit/push:
  [Copia Git](docs/es/GIT_BACKUP.md). No cifra los datos ni sustituye restic.
- Para recursos S3, protege el bucket por separado con versionado/replicación:
  [Almacenamiento de objetos](docs/es/OBJECT_STORAGE.md).

Incluye `authors/` y conserva el `base_url` original: sin autores no funcionará
el acceso y cambiar de dominio invalida las passkeys existentes. Una copia en
caliente es coherente por página, pero no es una instantánea transaccional de
toda la wiki. Consulta la [guía de restauración](docs/es/BACKUP.md).

## Markdown, almacenamiento y revisiones

`page.md` es Markdown normal: encabezados H1–H3, párrafos, listas, citas,
bloques de código, líneas horizontales, imágenes, adjuntos, enlaces wiki
`[[page-path]]`, tablas GFM (`| A | B |` con fila separadora `| --- | :---: |`)
y la directiva `:::video ... :::`. Admite negrita, cursiva y enlaces seguros
(`http`, `https`, `mailto` y rutas locales). Las tablas se renderizan en un
contenedor responsivo `.table-wrap` (scroll horizontal en pantallas estrechas)
y se serializan de vuelta a Markdown de tuberías canónico; las celdas admiten
formato en línea y tuberías escapadas (`\|`). No se admite HTML crudo ni
scripts.

`page.json` guarda metadatos y los ID estables de bloques/autores. Publicar
escribe una revisión inmutable completa de forma atómica; restaurar una versión
antigua crea una revisión nueva. Los marcadores antiguos `<!-- block:<id> -->`
se siguen leyendo, pero la serialización nueva genera Markdown limpio.

## Seguridad

Auditoría OWASP Top 10 para 1.0.0:
[español](docs/es/SECURITY_AUDIT.md), [EN](docs/en/SECURITY_AUDIT.md),
[PL](docs/pl/SECURITY_AUDIT.md).

- Passkeys/WebAuthn sin contraseñas; registro e inicio requieren user
  verification. Perder todas las passkeys implica perder la cuenta.
- Usa HTTPS en producción y no cambies `base_url` después de registrar autores.
- Las sesiones están en memoria; cookies `HttpOnly`, `SameSite=Lax` y
  `Secure` por defecto con HTTPS. Toda mutación requiere CSRF.
- CSP y cabeceras limitan scripts, iframes y tipos de contenido; las cargas
  se validan y no ejecutan HTML/SVG/JS.
- Los tokens MCP se almacenan como hashes, tienen scopes (`search`, `edit`) y
  se muestran una sola vez. Protégelos como contraseñas y usa HTTPS.
- Todas las páginas publicadas son públicas; cualquier autor autenticado puede
  editar cualquiera. No hay páginas privadas ni roles.

## MCP (Model Context Protocol)

El servidor remoto está en `POST {base_url}/mcp`, usa Streamable HTTP sin
estado y JSON-RPC 2.0. Autenticación: `Authorization: Bearer <token>`; no usa
cookies ni CSRF. Cada autor crea tokens en **MCP access** en su perfil. El
token `mobiki_mcp_<id>_<secret>` y el snippet del cliente se muestran una
sola vez; en disco solo queda el hash SHA-256.

Scopes: `search` (lectura) y `edit` (escritura). Herramientas: `get_page`,
`search_page`, `index`, `create_page` y `edit_page`. API de tokens:
`GET /api/mcp/tokens`, `POST /api/mcp/tokens` con JSON
`{"name":"label","scopes":["search","edit"]}` y
`POST /api/mcp/tokens/{id}/revoke` (sesión del autor y CSRF).

| Herramienta | Scope | Argumentos | Acción |
|---|---|---|---|
| `get_page` | `search` | `{path}` | Devuelve metadatos, autor, etiquetas y Markdown de la página. |
| `search_page` | `search` | `{query, limit?}` | Devuelve resultados de búsqueda con extractos. |
| `index` | `search` | `{prefix?}` | Devuelve secciones y páginas publicadas. |
| `create_page` | `edit` | `{path, title, content?, tags?}` | Crea y publica una página como autor del token. |
| `edit_page` | `edit` | `{path, content, title?, tags?, expected_revision?}` | Publica una nueva revisión; expected revision evita sobrescribir cambios. |

Configuración de ejemplo:

```json
{
  "mcpServers": {
    "mobiki": {
      "type": "http",
      "url": "https://wiki.example.com/mcp",
      "headers": {"Authorization": "Bearer mobiki_mcp_<id>_<secret>"}
    }
  }
}
```

Las herramientas de escritura validan el contenido y respetan locks y
revisiones. Envía `expected_revision` para no sobrescribir cambios concurrentes.
Los tokens no caducan automáticamente: revoca los que ya no uses.

## Contribuciones

Se aceptan solicitudes de tareas, informes de errores, contenido y
traducciones, pero no se integran pull requests externos de código. Consulta
[CONTRIBUTIONS.md](CONTRIBUTIONS.md) (solo en inglés; también enlazado en el pie de la wiki) y las plantillas en
[`.github/ISSUE_TEMPLATE/`](.github/ISSUE_TEMPLATE/). No incluyas secretos,
tokens, datos personales ni registros privados en los issues. Editar páginas
en una instancia Mobiki es independiente de contribuir al software.

## Páginas iniciales

Ejecuta seed con el servidor detenido:

```sh
go run ./cmd/mobiki seed -config config.json -lang es
```

Idiomas disponibles: `en`, `pl`, `es`, `all`; predeterminado `en`. El idioma
seed es independiente de `config.lang`. Páginas: inglés `terms`,
`how-to-use`; polaco `warunki`, `jak-korzystac`; español `terminos`,
`como-usar`. Las páginas se publican con el autor de sistema Mobiki. Seed es
idempotente y nunca sobrescribe páginas existentes; `-dry-run` muestra lo que
se crearía.

## Desarrollo y pruebas

El runner oficial es Taskfile (instalación: `brew install go-task`):

```sh
task run
task build
task test
task test-race
task vet
task build-editor
task test-editor
task e2e
```

También se pueden ejecutar `go test ./...`, `go vet ./...`, `npm test`,
`npm run build:editor` y `npm run build:mermaid`. Node solo hace falta para
generar bundles JS o ejecutar pruebas; los bundles ya están versionados.

## Licencia

Mobiki se publica bajo la licencia **MIT**; consulta [LICENSE](LICENSE).

```text
Copyright (c) 2026 worotyns
```

Código y versiones: [github.com/worotyns/mobiki](https://github.com/worotyns/mobiki).
La interfaz acredita “Powered by Mobiki”; las bibliotecas de terceros
conservan sus propias licencias.

## Alcance y limitaciones del MVP

- No hay colaboración en tiempo real, páginas privadas, espacios de trabajo ni
  roles.
- Una instancia/proceso por directorio; sesiones y locks se pierden al reiniciar.
- No hay modo offline completo, sistema de plugins ni SPA pesada.
- No existe recuperación de cuenta; cambiar `base_url` requiere registrar
  otra vez las passkeys.
- No hay HTTP Range, API de borrado de recursos ni migración automática entre
  filesystem y S3.
- La cola de cargas usa disco local; si el proceso no puede crear workers,
  ejecuta `mobiki worker assets --once` periódicamente con cron/sidecar.
- Los tokens MCP no expiran automáticamente. La tarjeta OG dinámica es SVG;
  algunos servicios requieren PNG/JPEG mediante `og_image`.
- Git backup es opcional; no sustituye las revisiones integradas ni el backup
  cifrado de restic.

Documento histórico del diseño: [`concept.md`](concept.md), en polaco.
