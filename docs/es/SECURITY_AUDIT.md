# Mobiki 1.0.0 — auditoría de seguridad (OWASP Top 10)

[English](../en/SECURITY_AUDIT.md) · [Polski](../pl/SECURITY_AUDIT.md) · Español

**Fecha de auditoría:** 2026-12-20
**Versión evaluada:** Mobiki 1.0.0
**Alcance:** servidor Go, plantillas y recursos estáticos, editor y Mermaid,
almacenamiento de recursos y worker asíncrono, endpoint/tokens MCP,
WebAuthn/CSRF/rate limiting, scripts de copias y despliegue, ejemplos Docker y
Fly.io y workflow de publicación.

## 1. Resumen ejecutivo

No quedan vulnerabilidades conocidas High o Critical abiertas en el código
auditado. En la revisión adicional se encontraron y corrigieron dos problemas
Medium de disponibilidad y manejo de secretos; también se verificaron las
medidas anteriores y se añadieron pruebas de regresión.

- El único hallazgo de dependencias fueron seis avisos de la biblioteca
  estándar en Go 1.27.4 local. El proyecto fija **Go 1.27.5** en `go.mod`, el
  workflow de release y `Dockerfile`; `govulncheck` con Go 1.27.5 indica
  **No vulnerabilities found**.
- `npm audit` informa **0 vulnerabilities** tanto para producción como para
  el árbol completo.
- El análisis multipart tiene límites, elimina los temporales y transmite las
  cargas a staging privado; MIME y extensiones usan listas permitidas.
- Markdown, plantillas, Mermaid y SVG Open Graph se escapan o sanea. CSP no
  permite `unsafe-eval` ni scripts inline. `style-src 'unsafe-inline'` es una
  excepción deliberada para los estilos SVG de Mermaid.
- Las rutas pasan por `fsutil.NormalizePagePath` y `fsutil.SafeJoin`; se
  comprueban symlinks y permisos.
- WebAuthn exige user verification, se rotan las sesiones y se rechaza
  `CloneWarning`.
- Los scripts Git/restic/Fly no registran credenciales; la contraseña restic
  requiere permisos privados. Las Actions de GitHub están fijadas a SHA
  completos.

## 2. Alcance, metodología y resultados

La revisión incluyó routing, middleware, límites y CSRF (`web/`); Markdown,
editor, Mermaid y SEO/OG; validación de rutas, filesystem, almacenamiento,
recursos y configuración; autenticación/MCP; procesos worker; scripts de
backup, ejemplos Fly, Docker/Compose y CI; dependencias Go/JS. No se
modificaron datos del usuario en `data/` ni `config.json`. E2E se ejecutó en
un directorio temporal nuevo.

Las búsquedas estáticas cubrieron `template.HTML`/`template.JS`, `os/exec`,
`unsafe`, `InsecureSkipVerify`, descargas de URL, `eval`, `new Function`,
`innerHTML`, `document.write`, `srcdoc`, atributos `href`/`src`,
`Content-Disposition` y registro de secretos. No se encontró ninguna descarga
de URL controlada por usuarios ni ejecución de contenido mediante shell.

Resultados de verificación:

```text
GOTOOLCHAIN=go1.27.5 go run golang.org/x/vuln/cmd/govulncheck@latest ./...
No vulnerabilities found.
npm audit --omit=dev  -> 0 vulnerabilities
npm audit             -> 0 vulnerabilities
npm test              -> PASS (101 tests)
npm run build         -> PASS
go test ./...         -> PASS
go vet ./...           -> PASS
go test -race ./internal/storage/... ./internal/index/... ./internal/auth/... ./internal/wiki/... ./web/... -> PASS
bash -n scripts/git-backup.sh scripts/backup-restic.sh -> PASS
sh -n examples/fly.io/*.sh -> PASS
npm run test:e2e -> PASS (20/20 steps)
podman build -t mobiki:e2e-smoke . -> PASS
```

Go 1.27.4 local detectó seis avisos de la biblioteca estándar corregidos en
Go 1.27.5: `GO-2026-7052`, `GO-2026-7051`, `GO-2026-7049`, `GO-2026-7039`,
`GO-2026-7038` y `GO-2026-7037`. Usa Go 1.27.5 o permite la selección
automática de toolchain.

## 3. Matriz OWASP Top 10

| Área | Controles revisados | Resultado y medidas |
|---|---|---|
| **A01 Broken Access Control / traversal** | Auth+CSRF en cambios, propiedad de tokens, locks, rutas/IDs, `..`, codificación URL, rutas reservadas, `SafeJoin`, symlinks, métodos y `next`. | No hay IDOR ni traversal High/Medium abiertos. Se alinearon las rutas `create`/`diff`, controles de symlink y autoría de heartbeat. Pruebas: `TestPathTraversalAndReservedPaths`, `TestSymlinksInPagesRejected`, `TestSafeNextOpenRedirectHardening`, `TestHeartbeatIsBoundToLockOwner`. |
| **A02 Cryptographic Failures / secrets** | RNG, hashes de sesión/lock/token, WebAuthn, cookies, logs y permisos. | Tokens MCP se almacenan como SHA-256 y se muestran una vez. UV es obligatoria y se rechazan clone warnings. Directorios privados `0700`, archivos `0600`; logs solo contienen IDs. |
| **A03 Injection — XSS/Markdown/SVG/Mermaid/shell** | Markdown, plantillas, Mermaid/OG SVG, URL y quoting de scripts. | Escape y sanitización; no se ejecuta HTML crudo. Se corrigieron funciones CSS `image-set()`/`image()`/`cross-fade()` y referencias externas SVG `url(...)`. Sin ejecución de comandos desde contenido. |
| **A04 Insecure design** | Registro abierto, locks/revisiones, scopes MCP, seed y privacidad. | No se encontró bypass High/Medium. La ausencia de páginas privadas/roles, el registro abierto y locks en memoria son límites documentados de 1.0.0. |
| **A05 Security misconfiguration** | CSP, cabeceras, caché, errores, límites, Docker non-root y PWA. | HTML/JSON dinámicos usan `Cache-Control: no-store`; los recursos tienen CSP sandbox. El contenedor usa UID/GID 10001. `script-src 'self'`; excepción deliberada `style-src 'unsafe-inline'`. |
| **A06 Vulnerable and outdated components** | `govulncheck`, `npm audit`, versiones del toolchain y dependencias. | Los seis avisos de Go 1.27.4 se resuelven fijando Go 1.27.5. `npm audit` limpio. Imágenes base fijadas por etiqueta, no digest. |
| **A07 Authentication failures** | WebAuthn, sesiones, CSRF, rate limiting, tokens MCP. | UV obligatoria, rotación de sesiones tras registro/login, límite por IP TCP (se ignora XFF), tokens MCP aleatorios y comparación constante. |
| **A08 Integrity failures** | Escrituras atómicas, revisiones, backups, supply chain y uploads. | Publicación atómica; Actions fijadas por SHA, checkout sin persistir credenciales, sidecar con versión fijada, provenance/SBOM activos. |
| **A09 Logging and monitoring** | Secretos, errores, auth, rate limit, MCP y copias. | No se encontraron secretos en logs; eventos registran método/ruta o IDs de autores/tokens. Se redactan errores del storage. |
| **A10 SSRF** | URL de contenido, video, OG/favicon, MCP y storage. | El servidor no descarga URL de usuario. YouTube/Vimeo son iframes del navegador; `og_image` externa solo es metadato. S3/restic/Git son configuración del operador. |

## 4. Análisis detallado

### Cargas, worker y S3

Tipo y extensión se verifican con allowlist y detección MIME. Se rechazan
HTML, SVG, JS, XML y ejecutables; los recursos se sirven con `Content-Type`
validado, `nosniff`, `Content-Disposition` seguro y CSP sandbox. La carga se
transmite a staging privado (`0600` dentro de directorio `0700`); el tamaño
del body y el número de partes están limitados. También se limpian archivos
temporales multipart tras errores. El worker se inicia mediante argumentos
fijos de `exec.Command`, sin shell. Los claim files y actualizaciones atómicas
aportan idempotencia. S3 limita los metadatos, tiene timeout de dos minutos y
redacta secretos.

### XSS, contenido, Mermaid y cabeceras

Markdown no interpreta HTML crudo. `html/template` escapa los valores; enlaces,
imágenes y embeds de vídeo se validan. Mermaid usa strict mode y
`htmlLabels: false`; el SVG se sanea antes de insertarse en el DOM. CSP:

```text
default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline';
img-src 'self'; media-src 'self'; frame-src https://www.youtube-nocookie.com
https://player.vimeo.com; connect-src 'self'; font-src 'self';
object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'
```

También se envían `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`,
`Referrer-Policy`, `Permissions-Policy` y HSTS con HTTPS. No se permite
`unsafe-eval`, scripts inline ni orígenes JS externos.

### Rutas, autenticación, scripts y despliegue

`NormalizePagePath` rechaza rutas absolutas, `..`, backslash, NUL, `%`,
segmentos inválidos y rutas reservadas. `SafeJoin` comprueba escapes del root y
symlinks existentes. Autores, borradores y upload jobs usan permisos privados;
un usuario local con escritura sobre `data_dir` aún puede manipular los datos,
por lo que el directorio debe ser privado.

WebAuthn exige user verification; las ceremonias son de un solo uso y expiran
en cinco minutos. Las sesiones solo conservan el hash del token en memoria,
se rotan y desaparecen al reiniciar. Cada POST excepto `/mcp` y `/healthz`
requiere CSRF. El rate limiter usa la IP TCP del peer e ignora
intencionadamente `X-Forwarded-For`. MCP usa bearer tokens
`mobiki_mcp_<id>_<secret>`, scopes `search`/`edit`, hashes SHA-256 y revocación
inmediata.

`scripts/git-backup.sh` no usa force push ni comandos destructivos.
`scripts/backup-restic.sh` exige un archivo de contraseña privado, utiliza
rutas absolutas y redacta la URL del repositorio. El entrypoint de Fly guarda
secretos en archivos `0600` y baja privilegios a UID 10001 tras el bootstrap.
Docker usa build multi-stage, no incluye datos/secretos en la imagen y ejecuta
como non-root. El workflow de release fija Actions por SHA, limita permisos y
genera SBOM y provenance.

## 5. Hallazgos y correcciones

| ID | Nivel | Problema y corrección |
|---|---|---|
| F-01 | High (dependencia) | Go 1.27.4 tenía seis avisos (`GO-2026-7037`–`GO-2026-7052`); se fijó Go 1.27.5 y se verificó con `govulncheck`. |
| F-02 | Medium | Los temporales multipart podían persistir tras error CSRF; se añadió limpieza diferida y `TestCSRFMultipartFormTempFilesAreCleanedUp`. |
| F-03 | Medium | WebAuthn usaba `VerificationPreferred`; ahora exige UV y rechaza clone warnings. |
| F-04 | Medium | Multipart anónimo podía analizar un body grande antes del rechazo; se limitó memoria y se rechaza antes del análisis. |
| F-05 | Low/Medium | No había límite de partes multipart; ahora el máximo es 32. |
| F-06 | Medium | Faltaban `no-store` para datos dinámicos y CSP para recursos; se añadieron ambos. |
| F-07 | Medium | El saneador Mermaid permitía referencias CSS/SVG indirectas; se añadieron comprobaciones locales y bloqueo de funciones CSS. |
| F-08 | Medium | `next` podía admitir slash/backslash codificados; se endurecieron validación y decodificación. |
| F-09 | Medium | Symlinks/permisos podían redirigir escrituras fuera de `data_dir`; se añadieron `SafeJoin`, comprobación de symlinks y permisos `0700`/`0600`. |
| F-10 | Low | Heartbeat no vinculaba el lock con el autor; se comprueba la propiedad. |
| F-11 | Low | Go y JS discrepaban sobre segmentos reservados `create`/`diff`; se alinearon. |
| F-12 | Medium | Riesgo de secretos/log injection y rutas tipo opción en scripts; rechazo de userinfo/control chars, quoting, rutas absolutas y contraseña privada. |
| F-13 | Low | Faltaban eventos seguros para auth/rate/MCP; se añadió logging sin secretos. |
| F-14 | Low | Actions móviles, `alpine/git:latest` y contexto Docker; SHA/tag fijados y contexto reducido. |
| F-15 | Low | Lectura S3 de `asset.json` sin límite; se fijó límite de 1 MiB. |
| F-16 | Low | Cliente S3 sin timeout; se configuraron dos minutos. |
| F-17 | Low | Higiene de configuración/dependencias; campos secretos rechazados, lockfiles y npm audit limpio. |

## 6. Riesgos aceptados y límites

- `style-src 'unsafe-inline'` es necesario para los estilos inline SVG de
  Mermaid; `script-src` sigue limitado a `'self'`.
- El registro es abierto (con rate limiting), las páginas son públicas,
  cualquier autor puede editar cualquier página y no hay recuperación de
  cuentas.
- Sesiones y locks están en memoria; al reiniciar se cierra la sesión. No se
  admiten varias instancias sobre el mismo directorio.
- Los tokens MCP no caducan automáticamente; se revocan manualmente y deben
  protegerse como contraseñas. En producción se requiere HTTPS.
- Los endpoints S3/restic/Git/Fly son configuración de confianza del operador.
- Las imágenes de contenedor se fijan por etiqueta de versión, no digest. Las
  políticas de reproducibilidad estrictas pueden exigir digest y paquetes
  fijados.
- El operador debe probar restauraciones externas, versionado del bucket y
  alertas para fallos de backup.
- Tras un proxy inverso el rate limiter solo ve la IP del proxy; configura
  límites adicionales allí si muchos clientes comparten esa dirección.

## 7. Pruebas de regresión

La lista completa está en las secciones 4 y 8 del
[informe en inglés](../en/SECURITY_AUDIT.md). Comandos principales:

```sh
go test ./...
go vet ./...
go test -race ./internal/storage/... ./internal/index/... ./internal/auth/... ./internal/wiki/... ./web/...
npm test
npm run build
npm run test:e2e
GOTOOLCHAIN=go1.27.5 go run golang.org/x/vuln/cmd/govulncheck@latest ./...
npm audit --omit=dev
npm audit
bash -n scripts/git-backup.sh scripts/backup-restic.sh
for f in examples/fly.io/*.sh; do sh -n "$f"; done
podman build -t mobiki:e2e-smoke .
```
