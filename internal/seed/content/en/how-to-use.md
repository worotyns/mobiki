## Purpose of the wiki

Mobiki is a shared knowledge base. All published pages are public, and signed-in authors can contribute. Authorship and contribution statistics show who added what, so respect other people's work: do not delete their content without a reason, improve existing pages, and check the history when in doubt.

The collaboration rules, your account, and changing your nickname are described in [[terms]].

## Getting around

- **Search** — the header field or the [search page](/search) searches titles and content of published pages.
- **[Index](/index)** — the full list of pages grouped into sections.
- **[Recent changes](/recent)** — pages ordered by last publication time.
- **[Random page](/random)** — jump to a random page.
- **[On this day](/on-this-day)** — pages connected with today's date.
- **Sections and breadcrumbs** — pages are grouped by path prefixes, and breadcrumbs show the path to the current page.
- **Backlinks ("Linked from")** — the bottom of a page lists pages that link to it.
- **Author profile** — the author link opens `/author/<id>` with contribution statistics and recently changed pages.

## Editor and Markdown

The editor supports clean Markdown with a limited, safe set of blocks. The toolbar provides icons for common operations, and rendering never interprets raw HTML or scripts.

Supported elements include H1–H3 headings, paragraphs, **bold**, *italic*, external and internal links, wiki links, bulleted and numbered lists, blockquotes, code blocks, horizontal rules, images and attachments, and video (a URL or embed from a supported provider, or a plain external link).

Example syntax:

```markdown
# Heading H1
## Heading H2
### Heading H3

A paragraph with **bold**, *italic*, and a [link](https://example.com).

A link to another page: [[how-to-use]]

- bullet list item
1. numbered list item

> Quote
```

A code block is written with triple backticks and an optional language name:

```go
fmt.Println("Code block")
```

A horizontal rule is a separate line with three dashes:

---

## Working on a page

- **Autosave** — the editor regularly saves a draft; unpublished changes are not visible publicly.
- **Edit lock** — only one person can edit a page at a time; the lock expires after inactivity and is released on publish.
- **Deliberate publishing** — only publishing creates a new revision and updates the indexes; review the preview first.
- **History and diff** — every change can be viewed and compared with another revision.
- **Restore** — restoring creates a new revision based on an older version; it does not delete newer revisions or history.

## Wiki features

- full-text search and backlinks,
- recent changes, random page, and the "on this day" page,
- author contribution statistics (created and edited blocks),
- passkey-based accounts (WebAuthn) with support for additional keys,
- MCP: per-author access tokens with search and edit scopes that you can revoke in your profile,
- PWA: an installable app that caches static assets.

Read more about the rules and changing your nickname in [[terms]].

## Versioning and backups

Every publication is an immutable revision with preserved authorship and stable block IDs. Older versions can be viewed, compared (diff), and restored; restoring creates a new revision, so nothing disappears from history.

Optionally, an administrator can back up the data with Git or restic. See the repository documentation for [backup](https://github.com/worotyns/mobiki/blob/main/docs/en/BACKUP.md) and [Git backup](https://github.com/worotyns/mobiki/blob/main/docs/en/GIT_BACKUP.md). Remember that backups and logs may still contain older versions of content and names.
