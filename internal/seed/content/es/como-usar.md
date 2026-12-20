## Para qué sirve esta wiki

Mobiki es una base de conocimiento compartida. Todas las páginas publicadas son públicas y los autores con sesión iniciada pueden contribuir. La autoría y las estadísticas de contribuciones muestran quién ha aportado cada cosa: respeta el trabajo ajeno, no borres contenido sin motivo, mejora lo que ya existe y consulta el historial cuando tengas dudas.

Las normas de colaboración, la cuenta y los cambios de nombre se explican en [[terminos]].

Estas páginas describen Mobiki 1.0.0.

## Cómo moverse por la wiki

- **Buscar** — el campo de búsqueda de la cabecera y la [página de búsqueda](/search) permiten buscar en los títulos y el contenido publicado.
- **[Índice](/index)** — muestra todas las páginas, agrupadas por secciones.
- **[Cambios recientes](/recent)** — reúne las páginas según la fecha de su última publicación.
- **[Página aleatoria](/random)** — abre una página elegida al azar.
- **[Un día como hoy](/on-this-day)** — muestra páginas relacionadas con la fecha de hoy.
- **Secciones y migas de pan** — las páginas se agrupan por prefijos de ruta y las migas de pan indican dónde estás.
- **Enlaces entrantes («Enlazado desde»)** — al final de cada página aparecen las páginas que enlazan con ella.
- **Perfil de autor** — el enlace del autor abre `/author/<id>`, con sus estadísticas y las páginas que ha modificado recientemente.

## Editor y formato Markdown

El editor admite Markdown sencillo con un conjunto limitado y seguro de bloques. La barra de herramientas ofrece accesos a las operaciones habituales; el contenido HTML sin procesar y los scripts no se ejecutan al mostrar una página.

Se admiten títulos H1–H3, párrafos, **negrita**, *cursiva*, enlaces internos y externos, enlaces wiki, listas con y sin numeración, citas, bloques de código, líneas horizontales, imágenes, archivos adjuntos y vídeos (mediante una URL o inserción de un proveedor compatible, o como enlace externo).

Ejemplo:

```markdown
# Título H1
## Título H2
### Título H3

Un párrafo con **negrita**, *cursiva* y un [enlace](https://example.com).

Enlace a otra página: [[terminos]]

- elemento de una lista
1. elemento de una lista numerada

> Una cita
```

Los bloques de código se delimitan con tres acentos graves; puedes indicar el lenguaje:

```go
fmt.Println("Bloque de código")
```

Para insertar una línea horizontal, escribe tres guiones en una línea aparte:

---

## Editar una página

- **Guardado automático** — el editor guarda el borrador con regularidad; los cambios sin publicar no son visibles para el público.
- **Bloqueo de edición** — solo una persona puede editar una página a la vez. El bloqueo caduca tras un periodo de inactividad y se libera al publicar.
- **Publicación deliberada** — solo al publicar se crea una nueva revisión y se actualizan los índices; revisa la vista previa antes.
- **Historial y diff** — puedes consultar cada cambio y compararlo con otra revisión.
- **Restaurar** — crea una revisión nueva a partir de una versión anterior; no elimina revisiones posteriores ni el historial.

## Funciones de la wiki

- búsqueda de texto completo y enlaces entrantes;
- cambios recientes, página aleatoria y la sección «un día como hoy»;
- estadísticas de contribución de cada autor (bloques creados y editados);
- cuentas protegidas con passkeys (WebAuthn) y opción de añadir más claves;
- MCP: tokens de acceso por autor con permisos de búsqueda y edición, revocables desde el perfil;
- PWA: aplicación instalable que guarda en caché los recursos estáticos.

Consulta [[terminos]] para conocer las normas y cómo cambiar tu nombre.

## Versiones y copias de seguridad

Cada publicación crea una revisión inmutable que conserva la autoría y los identificadores estables de los bloques. Puedes ver, comparar (diff) y restaurar versiones anteriores; al restaurar se crea otra revisión y el historial se conserva.

Quien administra la instalación puede hacer copias de seguridad con Git o restic. Consulta la documentación del repositorio sobre [copias de seguridad](https://github.com/worotyns/mobiki/blob/main/docs/es/BACKUP.md) y [backup con Git](https://github.com/worotyns/mobiki/blob/main/docs/es/GIT_BACKUP.md). Las copias y los registros pueden conservar versiones anteriores del contenido y de los nombres.
