# Almacenamiento S3 opcional y cargas asíncronas de recursos

[English](../en/OBJECT_STORAGE.md) · [Polski](../pl/OBJECT_STORAGE.md) · Español

Las páginas, revisiones, autores y borradores de Mobiki permanecen en el
sistema de archivos local. Opcionalmente, el contenido y los metadatos de
recursos pueden guardarse en un servicio compatible con S3, como AWS S3,
Cloudflare R2, Backblaze B2 o Garage. El backend usa AWS SDK for Go v2 y
admite endpoints personalizados y direccionamiento path-style.

## Configuración

El backend predeterminado es `filesystem`. Para usar S3, configura
`asset_storage.backend` como `s3` y completa los campos:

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

| Campo | Significado |
|---|---|
| `asset_storage.backend` | `filesystem` (predeterminado) o `s3`. |
| `s3.endpoint` | URL base `http(s)://host[:port]`; vacío significa AWS S3. Se rechazan userinfo, rutas, query y fragmentos. |
| `s3.bucket` | Nombre del bucket, obligatorio para S3. |
| `s3.region` | Región de firma, por ejemplo `eu-central-1` o `auto` para R2; obligatoria para S3. |
| `s3.prefix` | Prefijo opcional de claves, normalizado para terminar en `/`. Se rechazan `..`, rutas absolutas, espacios y caracteres de control. |
| `s3.path_style` | Usa `endpoint/bucket/key`; predeterminado `true`, puede ser `false` para AWS. |
| `upload_async_threshold_bytes` | Umbral (8 MiB por defecto) para guardar sincrónicamente con filesystem; los archivos mayores y todos los uploads S3 son asíncronos. |

No guardes claves ni contraseñas en `config.json`. Las credenciales se
proporcionan mediante variables de entorno:

```dotenv
MOBIKI_S3_ACCESS_KEY_ID=
MOBIKI_S3_SECRET_ACCESS_KEY=
MOBIKI_S3_SESSION_TOKEN=
```

Si no están definidas, se usa la cadena estándar de AWS (`AWS_ACCESS_KEY_ID`,
`AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, configuración compartida, roles
IAM o workload identity). Si se define `MOBIKI_S3_ACCESS_KEY_ID`, también hace
falta el secreto. Las credenciales no se escriben en trabajos, registros ni
respuestas de la API.

## Estructura y seguridad del bucket

Las claves deterministas se derivan del ID del recurso:

```text
<prefix><kind>/<asset-id>/content
<prefix><kind>/<asset-id>/asset.json
```

`kind` es `images`, `audio`, `video` o `attachments`; el ID debe coincidir con
`^asset-[a-z0-9]{6,32}$`. Los nombres originales no se usan como claves.
Mantén el bucket privado, desactiva el acceso público, exige TLS y cifrado del
proveedor, y limita los permisos a `s3:PutObject`, `s3:GetObject` y
`s3:DeleteObject` en el prefijo necesario. No se requiere permiso de listado.
Considera activar versionado o replicación y evita reglas lifecycle que
eliminen recursos activos. Mobiki no genera URL firmadas: sirve
`GET/HEAD /assets/{id}` y devuelve cabeceras validadas como `Content-Type`,
`nosniff`, `Content-Disposition` y caché.

## Worker de cargas asíncronas

`POST /api/assets` transmite el archivo a un fichero temporal privado en
`<data_dir>/upload-jobs/staging/<job-id>.part` (directorio `0700`, archivo
`0600`). Con filesystem, los archivos de hasta `upload_async_threshold_bytes`
se guardan en la petición y devuelven `201`; los mayores y todos los uploads
S3 crean un trabajo persistente, inician el worker y devuelven `202` con
`status_url`. El estado se consulta en `GET /api/assets/uploads/{jobID}` y
solo puede verlo el autor del trabajo.

El servidor inicia su propio ejecutable:

```text
mobiki worker assets --once -config <config> -data <data_dir>
```

Los trabajos son idempotentes, se protegen mediante archivos claim y se
reanuda la cola pendiente al arrancar. `--once` procesa la cola y termina;
sin esa opción, el worker espera hasta recibir una señal. Los trabajos
finalizados se conservan 24 horas. `data/upload-jobs/` es estado temporal y
debe excluirse de las copias.

## Migración, copias y límites

Cambiar el backend no migra ni elimina los recursos locales. Detén el servidor,
copia `data/assets/` y la configuración, y carga cada `content` y `asset.json`
con la estructura de claves indicada. Verifica varios objetos antes de cambiar
la configuración. Conserva la copia local hasta comprobar que todo funciona.
Con S3, el bucket pasa a ser la fuente de verdad de los recursos; restic sigue
guardando páginas, revisiones, autores, borradores y configuración. Consulta
[copias y restauración](BACKUP.md).

La cola y los archivos temporales siguen en el disco local: `data_dir` debe
tener espacio para la carga en curso más grande (hasta `max_video_bytes`). No se
admite compartir un directorio de datos entre varios procesos Mobiki. Esta
versión no implementa HTTP Range, API de borrado de recursos ni gestión
automática de retención del bucket.
