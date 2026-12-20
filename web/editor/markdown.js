// Canonical Mobiki Markdown <-> ProseMirror JSON.
//
// This module is intentionally free of DOM and Tiptap dependencies so it can be
// used both from the browser bundle and from plain Node tests. Its parser and
// serializer mirror internal/markdown (Go) byte for byte for the supported
// subset:
//
//   paragraph, heading (1-3), bulletList, orderedList, blockquote, codeBlock,
//   horizontalRule, image, video; inline text, bold, italic, link, wikiLink.
//
// Every top-level block carries a `blockId` attribute in the ProseMirror JSON
// representation. On-disk Markdown is clean standard Markdown without block ID
// comments; block identity travels beside it as ordered `block_ids` sidecar
// data (see internal/markdown after #13). Legacy Markdown containing
// `<!-- block:<id> -->` markers is still accepted by the parser.

const BLOCK_MARKER_RE = /^<!--[ \t\f]*block:([A-Za-z0-9_-]{1,64})[ \t\f]*-->$/;
// Canonical clean-Markdown encoding of an empty paragraph (mirrors Go).
const EMPTY_PARAGRAPH_SENTINEL = '\\';
const HEADING_RE = /^(#{1,3})[ \t]+([\s\S]*)$/;
const UNORDERED_RE = /^- ([\s\S]*)$/;
const ORDERED_RE = /^[0-9]+\. ([\s\S]*)$/;
const QUOTE_RE = /^> ?([\s\S]*)$/;
const IMAGE_RE = /^!\[((?:\\[\s\S]|[^\]\\])*)\]\(([^()\s]+)\)$/;
const FENCE_RE = /^(`{3,})([A-Za-z0-9_+#.-]*)$/;

const BLOCK_ID_RE = /^block-[A-Za-z0-9_-]{1,64}$/;
const ASSET_URL_RE = /^\/assets\/(asset-[a-z0-9]{6,32})$/;
const LANGUAGE_RE = /^[A-Za-z0-9_+#.-]{0,32}$/;
const YOUTUBE_EMBED_PREFIX = 'https://www.youtube-nocookie.com/embed/';
const VIMEO_EMBED_PREFIX = 'https://player.vimeo.com/video/';
const YOUTUBE_EMBED_RE = /^https:\/\/www\.youtube-nocookie\.com\/embed\/([A-Za-z0-9_-]{6,64})$/;
const VIMEO_EMBED_RE = /^https:\/\/player\.vimeo\.com\/video\/([0-9]{6,15})$/;
const YOUTUBE_VIDEO_ID_RE = /^[A-Za-z0-9_-]{6,64}$/;
const VIMEO_VIDEO_ID_RE = /^[0-9]{6,15}$/;
export const VIDEO_EMBED_SANDBOX =
  'allow-scripts allow-same-origin allow-presentation allow-popups';
const WIKI_SEGMENT_RE = /^[a-z0-9]+(?:[-_][a-z0-9]+)*$/;

const RESERVED_TOP_SEGMENTS = new Set([
  'api', 'assets', 'static', 'og', 'recent', 'random', 'search', 'author',
  'login', 'logout', 'register', 'new', 'create', 'index', 'mcp', 'healthz', 'on-this-day',
  'contributions',
  'favicon.ico', 'manifest.webmanifest', 'sw.js',
]);
const RESERVED_ACTION_SEGMENTS = new Set([
  'edit', 'history', 'revisions', 'restore', 'create',
]);

const SUPPORTED_BLOCKS = new Set([
  'paragraph', 'heading', 'bulletList', 'orderedList', 'blockquote',
  'codeBlock', 'horizontalRule', 'image', 'video', 'table',
]);

const MAX_TABLE_COLUMNS = 100;
const MAX_TABLE_ROWS = 10000;
const TABLE_DELIMITER_CELL_RE = /^:?-+:?$/;

// ---------------------------------------------------------------------------
// URL / identifier validation (mirrors internal/fsutil and internal/markdown)
// ---------------------------------------------------------------------------

export function isValidBlockId(id) {
  return typeof id === 'string' && BLOCK_ID_RE.test(id);
}

export function isValidAssetUrl(src) {
  return typeof src === 'string' && !/[\r\n]/.test(src) && ASSET_URL_RE.test(src);
}

export function validateAssetUrl(src) {
  return isValidAssetUrl(src);
}

// Matches internal/markdown langRe: optional short language identifier.
export function validateCodeLanguage(language) {
  return typeof language === 'string' && LANGUAGE_RE.test(language);
}

export function isMermaidLanguage(language) {
  return typeof language === 'string' && language.toLowerCase() === 'mermaid';
}

// Returns canonical embed metadata for an exact allowed YouTube-nocookie/Vimeo
// embed URL, otherwise null. Query strings, fragments, credentials, ports and
// other hosts are rejected because the regexes are anchored and exact.
export function videoEmbedInfo(src) {
  if (typeof src !== 'string' || /[\r\n]/.test(src)) return null;
  let match = YOUTUBE_EMBED_RE.exec(src);
  if (match) {
    return {
      provider: 'youtube',
      id: match[1],
      src: YOUTUBE_EMBED_PREFIX + match[1],
      title: 'YouTube video',
    };
  }
  match = VIMEO_EMBED_RE.exec(src);
  if (match) {
    return {
      provider: 'vimeo',
      id: match[1],
      src: VIMEO_EMBED_PREFIX + match[1],
      title: 'Vimeo video',
    };
  }
  return null;
}

// Returns "asset" | "youtube" | "vimeo" | null for a stored video source.
export function videoProvider(src) {
  if (isValidAssetUrl(src)) return 'asset';
  const info = videoEmbedInfo(src);
  return info ? info.provider : null;
}

// Validates a stored video block source: local asset or canonical embed URL.
export function validateVideoUrl(src) {
  return isValidAssetUrl(src) || videoEmbedInfo(src) !== null;
}

function safeHttpUrl(raw) {
  if (typeof raw !== 'string' || raw === '') return null;
  if (/[\x00-\x1f\x7f\\\s]/.test(raw)) return null;
  if (!/^https?:\/\//i.test(raw)) return null;
  const authority = /^https?:\/\/([^/?#]*)/i.exec(raw);
  if (!authority || authority[1] === '' || authority[1].includes(':')) return null;
  try {
    const parsed = new URL(raw);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
    if (!parsed.hostname || parsed.username !== '' || parsed.password !== '' || parsed.port !== '') {
      return null;
    }
    return parsed;
  } catch {
    return null;
  }
}

// Normalizes user-entered YouTube/Vimeo links to the canonical embed URL.
// Returns null for anything that is not a recognized video link.
export function normalizeVideoUrl(raw) {
  if (typeof raw !== 'string') return null;
  const value = raw.trim();
  if (value === '' || /[\x00-\x1f\x7f\\\s]/.test(value)) return null;
  const direct = videoEmbedInfo(value);
  if (direct) return direct.src;

  const parsed = safeHttpUrl(value);
  if (!parsed) return null;
  const host = parsed.hostname.toLowerCase();
  const path = parsed.pathname;

  if (host === 'youtu.be' || host === 'www.youtu.be') {
    const match = /^\/([^/]+)\/?$/.exec(path);
    if (match && YOUTUBE_VIDEO_ID_RE.test(match[1])) return YOUTUBE_EMBED_PREFIX + match[1];
    return null;
  }
  if (
    host === 'youtube.com' ||
    host === 'www.youtube.com' ||
    host === 'm.youtube.com' ||
    host === 'music.youtube.com' ||
    host === 'www.youtube-nocookie.com' ||
    host === 'youtube-nocookie.com'
  ) {
    if (path === '/watch' || path === '/watch/') {
      const id = parsed.searchParams.get('v') || '';
      if (YOUTUBE_VIDEO_ID_RE.test(id)) return YOUTUBE_EMBED_PREFIX + id;
      return null;
    }
    for (const prefix of ['/embed/', '/shorts/']) {
      if (!path.startsWith(prefix)) continue;
      const rest = path.slice(prefix.length);
      const match = /^([^/]+)\/?$/.exec(rest);
      if (match && YOUTUBE_VIDEO_ID_RE.test(match[1])) {
        return YOUTUBE_EMBED_PREFIX + match[1];
      }
      return null;
    }
    return null;
  }
  if (host === 'vimeo.com' || host === 'www.vimeo.com' || host === 'm.vimeo.com') {
    const match = /^\/([0-9]+)\/?$/.exec(path);
    if (match && VIMEO_VIDEO_ID_RE.test(match[1])) return VIMEO_EMBED_PREFIX + match[1];
    return null;
  }
  if (host === 'player.vimeo.com') {
    const match = /^\/video\/([0-9]+)\/?$/.exec(path);
    if (match && VIMEO_VIDEO_ID_RE.test(match[1])) return VIMEO_EMBED_PREFIX + match[1];
    return null;
  }
  return null;
}

// Classifies the toolbar Video prompt input:
//   { kind: 'empty' }                                  -> cancel/empty input
//   { kind: 'video', provider, src }                   -> canonical video block
//   { kind: 'link', href }                             -> ordinary external link
//   { kind: 'invalid' }                                -> show an error status
export function classifyVideoInput(raw) {
  if (typeof raw !== 'string' || raw.trim() === '') return { kind: 'empty' };
  const value = raw.trim();
  const src = normalizeVideoUrl(value);
  if (src) {
    const info = videoEmbedInfo(src);
    return { kind: 'video', provider: info.provider, src };
  }
  if (/^https?:\/\//i.test(value) && validateLinkUrl(value)) {
    return { kind: 'link', href: value };
  }
  return { kind: 'invalid' };
}

function isValidPercentEncoding(value) {
  for (let i = 0; i < value.length; i++) {
    if (value[i] === '%') {
      if (i + 2 >= value.length || !/^[0-9A-Fa-f]{2}$/.test(value.slice(i + 1, i + 3))) {
        return false;
      }
      i += 2;
    }
  }
  return true;
}

// Mirrors markdown.ValidateLinkURL in Go: http(s), mailto or an absolute local
// path starting with a single '/'. Rejects dangerous schemes, protocol-relative
// URLs, control characters, backslashes, spaces and dot path segments.
export function validateLinkUrl(raw) {
  if (typeof raw !== 'string' || raw === '') return false;
  if (/[\x00-\x1f\x7f]/.test(raw)) return false;
  if (raw.includes('\\') || raw.includes(' ')) return false;

  if (raw.startsWith('/')) {
    if (raw.startsWith('//')) return false;
    if (!isValidPercentEncoding(raw)) return false;
    const pathEnd = (() => {
      const q = raw.indexOf('?');
      const h = raw.indexOf('#');
      if (q < 0 && h < 0) return raw.length;
      if (q < 0) return h;
      if (h < 0) return q;
      return Math.min(q, h);
    })();
    const rawPath = raw.slice(0, pathEnd);
    let decodedPath;
    try {
      decodedPath = decodeURIComponent(rawPath);
    } catch {
      return false;
    }
    for (const segment of decodedPath.split('/')) {
      if (segment === '.' || segment === '..') return false;
    }
    return true;
  }

  const schemeMatch = /^([A-Za-z][A-Za-z0-9+.-]*):/.exec(raw);
  if (!schemeMatch) return false;
  const scheme = schemeMatch[1].toLowerCase();
  if (scheme === 'http' || scheme === 'https') {
    if (!/^https?:\/\//i.test(raw)) return false;
    try {
      const parsed = new URL(raw);
      return (parsed.protocol === 'http:' || parsed.protocol === 'https:') && parsed.hostname !== '';
    } catch {
      return false;
    }
  }
  if (scheme === 'mailto') {
    const rest = raw.slice(schemeMatch[0].length);
    if (rest === '' || /^[?#]/.test(rest)) return false;
    return true;
  }
  return false;
}

// Mirrors fsutil.NormalizePagePath. Returns true only for an already normalized
// valid wiki page path (no leading/trailing slash, lowercase path segments).
export function validateWikiTarget(target) {
  if (typeof target !== 'string' || target === '') return false;
  if (target.trim() !== target) return false;
  if (target.length > 200) return false;
  if (target.startsWith('/') || target.endsWith('/')) return false;
  if (/[\\\x00%]/.test(target)) return false;
  const segments = target.split('/');
  for (let i = 0; i < segments.length; i++) {
    const seg = segments[i];
    if (seg === '' || seg === '.' || seg === '..') return false;
    if (seg.length > 64) return false;
    if (!WIKI_SEGMENT_RE.test(seg)) return false;
    if (i === 0 && RESERVED_TOP_SEGMENTS.has(seg)) return false;
    if (RESERVED_ACTION_SEGMENTS.has(seg)) return false;
    // /{path}/diff/{from}/{to} only collides when diff is not the final
    // segment; existing page paths such as legacy/diff stay valid.
    if (seg === 'diff' && (i === 0 || i < segments.length - 1)) return false;
  }
  return true;
}

// ---------------------------------------------------------------------------
// Random block IDs
// ---------------------------------------------------------------------------

function randomHex(byteCount) {
  const bytes = new Uint8Array(byteCount);
  const cryptoObj = globalThis.crypto;
  if (cryptoObj && typeof cryptoObj.getRandomValues === 'function') {
    cryptoObj.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i++) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  let hex = '';
  for (const b of bytes) hex += b.toString(16).padStart(2, '0');
  return hex;
}

export function newBlockId() {
  return 'block-' + randomHex(6);
}

// ---------------------------------------------------------------------------
// Escaping helpers (identical semantics to internal/markdown)
// ---------------------------------------------------------------------------

function escapeInlineText(s) {
  let b = '';
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === '\\' || c === '*' || c === '[' || c === ']' || c === '<' || c === '>') {
      b += '\\';
    }
    b += c;
  }
  return b;
}

function escapeHref(s) {
  let b = '';
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === '\\' || c === ')') b += '\\';
    b += c;
  }
  return b;
}

function escapeAlt(s) {
  let b = '';
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === '\\' || c === '[' || c === ']') b += '\\';
    b += c;
  }
  return b;
}

function unescapeImmediate(s) {
  let b = '';
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '\\' && i + 1 < s.length) {
      const cp = s.codePointAt(i + 1);
      const ch = String.fromCodePoint(cp);
      b += ch;
      i += ch.length - 1;
    } else {
      b += s[i];
    }
  }
  return b;
}

const unescapeAlt = unescapeImmediate;
const unescapeHref = unescapeImmediate;

// ---------------------------------------------------------------------------
// Inline parser (port of internal/markdown/inline.go)
// ---------------------------------------------------------------------------

function appendText(out, text, marks) {
  if (text === '') return;
  if (out.length > 0) {
    const last = out[out.length - 1];
    if (
      last.kind === 'text' &&
      last.text !== '' &&
      last.bold === marks.bold &&
      last.italic === marks.italic
    ) {
      last.text += text;
      return;
    }
  }
  out.push({ kind: 'text', text, bold: marks.bold, italic: marks.italic });
}

function charLengthAt(s, index) {
  const cp = s.codePointAt(index);
  if (cp === undefined) return 1;
  return cp > 0xffff ? 2 : 1;
}

class InlineParser {
  constructor(source) {
    this.s = source;
    this.pos = 0;
  }

  parseSeq(stop, marks) {
    const out = [];
    const s = this.s;
    while (this.pos < s.length) {
      if (stop !== '' && s.startsWith(stop, this.pos)) {
        this.pos += stop.length;
        return { out, closed: true };
      }
      const ch = s[this.pos];
      if (ch === '\\') {
        if (this.pos + 1 < s.length) {
          const cp = s.codePointAt(this.pos + 1);
          const rune = String.fromCodePoint(cp);
          appendText(out, rune, marks);
          this.pos += 1 + rune.length;
        } else {
          appendText(out, '\\', marks);
          this.pos += 1;
        }
      } else if (s.startsWith('[[', this.pos)) {
        const end = s.indexOf(']]', this.pos + 2);
        if (end >= 0) {
          const target = s.slice(this.pos + 2, end);
          if (target !== '' && !/[\n\r]/.test(target)) {
            out.push({
              kind: 'wikiLink',
              target,
              bold: marks.bold,
              italic: marks.italic,
            });
            this.pos = end + 2;
            continue;
          }
        }
        appendText(out, '[[', marks);
        this.pos += 2;
      } else if (ch === '[') {
        const linked = this.tryLink(marks);
        if (linked) {
          for (const inline of linked.linked) out.push(inline);
          this.pos += linked.consumed;
          continue;
        }
        appendText(out, '[', marks);
        this.pos += 1;
      } else if (s.startsWith('**', this.pos)) {
        const start = this.pos;
        this.pos += 2;
        const inner = this.parseSeq('**', { bold: true, italic: marks.italic });
        if (inner.closed) {
          for (const inline of inner.out) out.push(inline);
          continue;
        }
        this.pos = start + 2;
        appendText(out, '**', marks);
      } else if (ch === '*') {
        const start = this.pos;
        this.pos += 1;
        const inner = this.parseSeq('*', { bold: marks.bold, italic: true });
        if (inner.closed) {
          for (const inline of inner.out) out.push(inline);
          continue;
        }
        this.pos = start + 1;
        appendText(out, '*', marks);
      } else {
        const start = this.pos;
        while (this.pos < s.length) {
          const c = s[this.pos];
          if (c === '\\' || c === '*' || c === '[') break;
          if (stop !== '' && s.startsWith(stop, this.pos)) break;
          this.pos += 1;
        }
        if (this.pos === start) {
          appendText(out, s.slice(this.pos, this.pos + 1), marks);
          this.pos += 1;
        } else {
          appendText(out, s.slice(start, this.pos), marks);
        }
      }
    }
    return { out, closed: stop === '' };
  }

  tryLink(marks) {
    const s = this.s;
    let i = this.pos + 1;
    let closeLabel = -1;
    while (i < s.length) {
      if (s[i] === '\\' && i + 1 < s.length) {
        i += 1 + charLengthAt(s, i + 1);
        continue;
      }
      if (s[i] === ']') {
        closeLabel = i;
        break;
      }
      i += 1;
    }
    if (closeLabel < 0 || closeLabel + 1 >= s.length || s[closeLabel + 1] !== '(') {
      return null;
    }
    const hrefStart = closeLabel + 2;
    let j = hrefStart;
    let closeHref = -1;
    while (j < s.length) {
      if (s[j] === '\\' && j + 1 < s.length) {
        j += 1 + charLengthAt(s, j + 1);
        continue;
      }
      if (s[j] === ')') {
        closeHref = j;
        break;
      }
      if (s[j] === '\n' || s[j] === '\r') return null;
      j += 1;
    }
    if (closeHref < 0) return null;

    const label = s.slice(this.pos + 1, closeLabel);
    const rawHref = s.slice(hrefStart, closeHref);
    const href = unescapeHref(rawHref);
    const sub = new InlineParser(label);
    const inner = sub.parseSeq('', marks).out;
    const linked = [];
    for (const inline of inner) {
      const bold = marks.bold || inline.bold;
      const italic = marks.italic || inline.italic;
      let text;
      if (inline.kind === 'wikiLink') text = inline.target;
      else text = inline.text || '';
      linked.push({ kind: 'link', text, href, bold, italic });
    }
    if (linked.length === 0) {
      linked.push({ kind: 'link', text: '', href, bold: marks.bold, italic: marks.italic });
    }
    return { consumed: closeHref + 1 - this.pos, linked };
  }
}

function markList(bold, italic) {
  const marks = [];
  if (bold) marks.push({ type: 'bold' });
  if (italic) marks.push({ type: 'italic' });
  return marks;
}

function inlinesToNodes(source) {
  const parser = new InlineParser(source);
  const inlines = parser.parseSeq('', { bold: false, italic: false }).out;
  const nodes = [];
  for (const inline of inlines) {
    if (inline.kind === 'text') {
      if (inline.text === '') continue;
      const marks = markList(inline.bold, inline.italic);
      const node = { type: 'text', text: inline.text };
      if (marks.length > 0) node.marks = marks;
      nodes.push(node);
    } else if (inline.kind === 'link') {
      if (inline.text === '') continue;
      const marks = markList(inline.bold, inline.italic);
      marks.push({ type: 'link', attrs: { href: inline.href } });
      nodes.push({ type: 'text', text: inline.text, marks });
    } else if (inline.kind === 'wikiLink') {
      if (inline.target === '') continue;
      const marks = markList(inline.bold, inline.italic);
      marks.push({ type: 'wikiLink', attrs: { target: inline.target } });
      nodes.push({ type: 'text', text: inline.target, marks });
    }
  }
  return nodes;
}

// ---------------------------------------------------------------------------
// Block parser (port of internal/markdown/parse.go)
// ---------------------------------------------------------------------------

function looksLikeBlockStart(line) {
  if (line === '') return false;
  if (BLOCK_MARKER_RE.test(line)) return true;
  if (line === EMPTY_PARAGRAPH_SENTINEL) return true;
  if (FENCE_RE.test(line)) return true;
  if (line === ':::video' || line.startsWith(':::')) return true;
  if (line === '---') return true;
  if (
    HEADING_RE.test(line) ||
    UNORDERED_RE.test(line) ||
    ORDERED_RE.test(line) ||
    QUOTE_RE.test(line) ||
    IMAGE_RE.test(line)
  ) {
    return true;
  }
  return false;
}

function paragraphNode(inlineNodes, attrs) {
  const node = { type: 'paragraph' };
  if (attrs) node.attrs = attrs;
  if (inlineNodes.length > 0) node.content = inlineNodes;
  return node;
}

// ---------------------------------------------------------------------------
// GFM pipe tables (mirrors internal/markdown/table.go)
// ---------------------------------------------------------------------------

function hasUnescapedPipe(s) {
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '\\' && i + 1 < s.length) {
      i += 1;
      continue;
    }
    if (s[i] === '|') return true;
  }
  return false;
}

function endsWithUnescapedPipe(s) {
  if (s === '' || s[s.length - 1] !== '|') return false;
  let slashes = 0;
  for (let i = s.length - 2; i >= 0 && s[i] === '\\'; i--) slashes += 1;
  return slashes % 2 === 0;
}

function splitTableRow(line) {
  let s = String(line).trim();
  if (s.startsWith('|')) s = s.slice(1);
  if (endsWithUnescapedPipe(s)) s = s.slice(0, -1);
  const cells = [];
  let cur = '';
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === '\\' && i + 1 < s.length) {
      cur += c + s[i + 1];
      i += 1;
      continue;
    }
    if (c === '|') {
      cells.push(cur);
      cur = '';
      continue;
    }
    cur += c;
  }
  cells.push(cur);
  return cells;
}

function parseTableAlignments(delimiterLine) {
  if (!String(delimiterLine).includes('-')) return null;
  const rawCells = splitTableRow(delimiterLine);
  if (rawCells.length === 0) return null;
  const aligns = [];
  for (const raw of rawCells) {
    const cell = raw.trim();
    if (!TABLE_DELIMITER_CELL_RE.test(cell)) return null;
    const left = cell.startsWith(':');
    const right = cell.endsWith(':');
    aligns.push(left && right ? 'center' : left ? 'left' : right ? 'right' : '');
  }
  return aligns;
}

function looksLikeTableHeader(headerLine, delimiterLine) {
  if (String(headerLine).trim() === '' || String(delimiterLine).trim() === '') return false;
  if (!hasUnescapedPipe(headerLine)) return false;
  const aligns = parseTableAlignments(delimiterLine);
  if (!aligns) return false;
  return splitTableRow(headerLine).length === aligns.length;
}

function tableCellNode(cellType, rawCell, align) {
  const source = rawCell.trim();
  const paragraph = paragraphNode(source === '' ? [] : inlinesToNodes(source));
  const attrs = {};
  if (align) attrs.align = align;
  return { type: cellType, attrs, content: [paragraph] };
}

function parseTableAt(lines, start) {
  if (start + 1 >= lines.length) return null;
  if (!looksLikeTableHeader(lines[start], lines[start + 1])) return null;
  const aligns = parseTableAlignments(lines[start + 1]);
  const headerRaw = splitTableRow(lines[start]);
  const width = headerRaw.length;
  if (width > MAX_TABLE_COLUMNS) {
    throw new Error(`table has too many columns (${width}, max ${MAX_TABLE_COLUMNS})`);
  }
  const headerCells = headerRaw.map((raw, index) =>
    tableCellNode('tableHeader', raw, aligns[index]),
  );
  const rows = [{ type: 'tableRow', content: headerCells }];
  let next = start + 2;
  while (next < lines.length) {
    const rowLine = lines[next];
    if (rowLine.trim() === '' || BLOCK_MARKER_RE.test(rowLine)) break;
    if (!hasUnescapedPipe(rowLine)) break;
    if (rows.length - 1 >= MAX_TABLE_ROWS) {
      throw new Error(`table has too many rows (max ${MAX_TABLE_ROWS})`);
    }
    const rawCells = splitTableRow(rowLine);
    const cells = [];
    for (let col = 0; col < width; col++) {
      const raw = col < rawCells.length ? rawCells[col] : '';
      cells.push(tableCellNode('tableCell', raw, aligns[col]));
    }
    rows.push({ type: 'tableRow', content: cells });
    next += 1;
  }
  return {
    block: { type: 'table', attrs: { blockId: '' }, content: rows },
    next,
  };
}

function isValidTableAlign(align) {
  return (
    align === undefined ||
    align === null ||
    align === '' ||
    align === 'left' ||
    align === 'center' ||
    align === 'right'
  );
}

function escapeUnescapedPipes(s) {
  let out = '';
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '|') {
      let slashes = 0;
      for (let j = i - 1; j >= 0 && s[j] === '\\'; j--) slashes += 1;
      if (slashes % 2 === 0) out += '\\';
    }
    out += s[i];
  }
  return out;
}

function tableCellText(cell, label) {
  if (!cell || typeof cell !== 'object' || (cell.type !== 'tableCell' && cell.type !== 'tableHeader')) {
    throw new Error(`${label}: expected tableCell or tableHeader`);
  }
  const attrs = cell.attrs && typeof cell.attrs === 'object' ? cell.attrs : {};
  if (!isValidTableAlign(attrs.align)) throw new Error(`${label}: invalid table cell alignment`);
  if (
    (attrs.colspan !== undefined && attrs.colspan !== 1) ||
    (attrs.rowspan !== undefined && attrs.rowspan !== 1)
  ) {
    throw new Error(`${label}: merged table cells are not supported`);
  }
  const children = Array.isArray(cell.content) ? cell.content : [];
  if (children.length !== 1 || !children[0] || children[0].type !== 'paragraph') {
    throw new Error(`${label}: table cell must contain exactly one paragraph`);
  }
  const body = serializeInlines(children[0].content);
  if (/[\n\r]/.test(body)) throw new Error(`${label}: table cell content cannot contain a newline`);
  return escapeUnescapedPipes(body);
}

function serializeTable(block) {
  const rows = Array.isArray(block.content) ? block.content : [];
  if (rows.length === 0) throw new Error('table must contain at least one row');
  if (rows.length > MAX_TABLE_ROWS + 1) {
    throw new Error(`table has too many rows (max ${MAX_TABLE_ROWS})`);
  }
  let width = 0;
  const serializedRows = rows.map((row, rowIndex) => {
    if (!row || row.type !== 'tableRow') {
      throw new Error(`table row ${rowIndex}: expected tableRow`);
    }
    const cells = Array.isArray(row.content) ? row.content : [];
    if (cells.length === 0) throw new Error(`table row ${rowIndex}: must contain at least one cell`);
    if (rowIndex === 0) {
      width = cells.length;
      if (width > MAX_TABLE_COLUMNS) {
        throw new Error(`table has too many columns (${width}, max ${MAX_TABLE_COLUMNS})`);
      }
    } else if (cells.length !== width) {
      throw new Error(`table row ${rowIndex}: has ${cells.length} cells, want ${width}`);
    }
    const texts = cells.map((cell, col) => tableCellText(cell, `table row ${rowIndex} cell ${col}`));
    const aligns = cells.map((cell) => {
      const align = cell.attrs && cell.attrs.align;
      return isValidTableAlign(align) ? align || '' : '';
    });
    return { texts, aligns };
  });
  const aligns = new Array(width).fill('');
  for (let col = 0; col < width; col++) {
    for (const row of serializedRows) {
      if (row.aligns[col]) {
        aligns[col] = row.aligns[col];
        break;
      }
    }
  }
  const delimiter = aligns.map((align) =>
    align === 'center' ? ':---:' : align === 'left' ? ':---' : align === 'right' ? '---:' : '---',
  );
  const lines = [];
  lines.push('| ' + serializedRows[0].texts.join(' | ') + ' |');
  lines.push('| ' + delimiter.join(' | ') + ' |');
  for (let i = 1; i < serializedRows.length; i++) {
    lines.push('| ' + serializedRows[i].texts.join(' | ') + ' |');
  }
  return lines.join('\n');
}

function parseBlock(lines, start) {
  let i = start;
  const line = lines[i];

  if (line === EMPTY_PARAGRAPH_SENTINEL) {
    return {
      block: { type: 'paragraph', attrs: { blockId: '' } },
      next: i + 1,
    };
  }

  const fenceMatch = FENCE_RE.exec(line);
  if (fenceMatch) {
    const fence = fenceMatch[1];
    const language = fenceMatch[2];
    i += 1;
    const codeLines = [];
    let closed = false;
    while (i < lines.length) {
      if (lines[i] === fence) {
        closed = true;
        i += 1;
        break;
      }
      codeLines.push(lines[i]);
      i += 1;
    }
    if (!closed) throw new Error('unterminated code fence');
    const code = codeLines.join('\n');
    const block = {
      type: 'codeBlock',
      attrs: { language, blockId: '' },
    };
    if (code !== '') block.content = [{ type: 'text', text: code }];
    return { block, next: i };
  }

  if (line === ':::video') {
    i += 1;
    const content = [];
    let closed = false;
    while (i < lines.length) {
      if (lines[i] === ':::') {
        closed = true;
        i += 1;
        break;
      }
      content.push(lines[i]);
      i += 1;
    }
    if (!closed) throw new Error('unterminated video directive');
    let src = '';
    for (const raw of content) {
      const candidate = raw.trim();
      if (candidate === '') continue;
      if (src !== '') throw new Error('video directive accepts exactly one source line');
      src = candidate;
    }
    if (src === '') throw new Error('video directive is missing a source');
    if (!validateVideoUrl(src)) throw new Error(`invalid video source "${src}"`);
    return { block: { type: 'video', attrs: { src, blockId: '' } }, next: i };
  }

  const tableParsed = parseTableAt(lines, i);
  if (tableParsed) return tableParsed;

  if (line === '---') {
    return { block: { type: 'horizontalRule', attrs: { blockId: '' } }, next: i + 1 };
  }

  const headingMatch = HEADING_RE.exec(line);
  if (headingMatch) {
    const inlineNodes = inlinesToNodes(headingMatch[2]);
    const block = {
      type: 'heading',
      attrs: { level: headingMatch[1].length, blockId: '' },
    };
    if (inlineNodes.length > 0) block.content = inlineNodes;
    return { block, next: i + 1 };
  }

  if (QUOTE_RE.test(line)) {
    const parts = [];
    while (i < lines.length) {
      if (BLOCK_MARKER_RE.test(lines[i]) || lines[i] === '') break;
      const match = QUOTE_RE.exec(lines[i]);
      if (!match) break;
      parts.push(match[1]);
      i += 1;
    }
    const inlineNodes = inlinesToNodes(parts.join('\n'));
    const block = {
      type: 'blockquote',
      attrs: { blockId: '' },
      content: [paragraphNode(inlineNodes)],
    };
    return { block, next: i };
  }

  if (UNORDERED_RE.test(line)) {
    const items = [];
    while (i < lines.length) {
      const match = UNORDERED_RE.exec(lines[i]);
      if (!match) break;
      items.push(paragraphNode(inlinesToNodes(match[1])));
      i += 1;
    }
    return {
      block: {
        type: 'bulletList',
        attrs: { blockId: '' },
        content: items.map((paragraph) => ({ type: 'listItem', content: [paragraph] })),
      },
      next: i,
    };
  }

  if (ORDERED_RE.test(line)) {
    const items = [];
    while (i < lines.length) {
      const match = ORDERED_RE.exec(lines[i]);
      if (!match) break;
      items.push(paragraphNode(inlinesToNodes(match[1])));
      i += 1;
    }
    return {
      block: {
        type: 'orderedList',
        attrs: { blockId: '' },
        content: items.map((paragraph) => ({ type: 'listItem', content: [paragraph] })),
      },
      next: i,
    };
  }

  const imageMatch = IMAGE_RE.exec(line);
  if (imageMatch) {
    return {
      block: {
        type: 'image',
        attrs: { src: imageMatch[2], alt: unescapeAlt(imageMatch[1]), blockId: '' },
      },
      next: i + 1,
    };
  }

  // Paragraph: consecutive non-blank lines until a marker or another block start.
  const parts = [line];
  i += 1;
  while (i < lines.length) {
    if (
      lines[i].trim() === '' ||
      BLOCK_MARKER_RE.test(lines[i]) ||
      looksLikeBlockStart(lines[i])
    ) {
      break;
    }
    if (i + 1 < lines.length && looksLikeTableHeader(lines[i], lines[i + 1])) break;
    parts.push(lines[i]);
    i += 1;
  }
  const inlineNodes = inlinesToNodes(parts.join('\n'));
  const block = { type: 'paragraph', attrs: { blockId: '' } };
  if (inlineNodes.length > 0) block.content = inlineNodes;
  return { block, next: i };
}

export function parseMarkdown(src) {
  if (typeof src !== 'string') {
    throw new TypeError('parseMarkdown expects a string');
  }
  let normalized = src.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  if (normalized.trim() === '') {
    return { type: 'doc', content: [] };
  }
  const lines = normalized.split('\n');
  const blocks = [];
  let i = 0;
  while (i < lines.length) {
    if (lines[i].trim() === '') {
      i += 1;
      continue;
    }
    let id = '';
    const marker = BLOCK_MARKER_RE.exec(lines[i]);
    if (marker) {
      id = marker[1];
      i += 1;
      if (
        i >= lines.length ||
        lines[i].trim() === '' ||
        BLOCK_MARKER_RE.test(lines[i])
      ) {
        blocks.push(paragraphNode([], { blockId: id }));
        continue;
      }
    }
    const parsed = parseBlock(lines, i);
    parsed.block.attrs = { ...parsed.block.attrs, blockId: id };
    blocks.push(parsed.block);
    i = parsed.next;
  }
  return { type: 'doc', content: blocks };
}

// ---------------------------------------------------------------------------
// Serializer (port of internal/markdown/serialize.go)
// ---------------------------------------------------------------------------

function serializeInlines(nodes) {
  if (nodes === undefined || nodes === null) return '';
  if (!Array.isArray(nodes)) throw new Error('inline content must be an array');
  let out = '';
  for (const node of nodes) {
    if (!node || node.type !== 'text') {
      throw new Error(`unsupported inline node type "${node && node.type}"`);
    }
    const text = node.text;
    if (typeof text !== 'string') {
      throw new Error('text node is missing text');
    }
    if (text === '') continue;

    let bold = false;
    let italic = false;
    let linkHref = null;
    let wikiTarget = null;
    const marks = node.marks === undefined ? [] : node.marks;
    if (!Array.isArray(marks)) throw new Error('text marks must be an array');
    for (const mark of marks) {
      if (!mark || typeof mark !== 'object') throw new Error('invalid mark');
      switch (mark.type) {
        case 'bold':
          bold = true;
          break;
        case 'italic':
          italic = true;
          break;
        case 'link': {
          const href = mark.attrs && mark.attrs.href;
          if (typeof href !== 'string') throw new Error('link mark is missing href');
          linkHref = href;
          break;
        }
        case 'wikiLink': {
          const target = mark.attrs && mark.attrs.target;
          if (typeof target !== 'string') throw new Error('wikiLink mark is missing target');
          wikiTarget = target;
          break;
        }
        default:
          throw new Error(`unsupported mark type "${mark.type}"`);
      }
    }
    if (linkHref !== null && wikiTarget !== null) {
      throw new Error('a text node cannot be both a link and a wiki link');
    }

    let body;
    if (linkHref !== null) {
      body = '[' + escapeInlineText(text) + '](' + escapeHref(linkHref) + ')';
    } else if (wikiTarget !== null) {
      if (wikiTarget === '' || /[\n\r\[\]]/.test(wikiTarget)) {
        throw new Error(`invalid wiki link target "${wikiTarget}"`);
      }
      body = '[[' + wikiTarget + ']]';
    } else {
      body = escapeInlineText(text);
    }

    if (bold && italic) body = '***' + body + '***';
    else if (bold) body = '**' + body + '**';
    else if (italic) body = '*' + body + '*';
    out += body;
  }
  return out;
}

function serializeBlock(block) {
  if (!block || typeof block !== 'object') throw new Error('invalid block');
  const type = block.type;
  const attrs = block.attrs || {};
  switch (type) {
    case 'paragraph': {
      const body = serializeInlines(block.content);
      if (body === '') {
        // An empty paragraph is encoded as a single escaped line break so it
        // survives a clean-Markdown round trip without HTML markers.
        return EMPTY_PARAGRAPH_SENTINEL;
      }
      const lines = body.split('\n');
      for (let i = 0; i < lines.length; i++) {
        if (i + 1 < lines.length && looksLikeTableHeader(lines[i], lines[i + 1])) {
          lines[i] = escapeUnescapedPipes(lines[i]);
          continue;
        }
        if (looksLikeBlockStart(lines[i]) || BLOCK_MARKER_RE.test(lines[i])) {
          lines[i] = '\\' + lines[i];
        }
      }
      return lines.join('\n');
    }

    case 'heading': {
      const level = attrs.level;
      if (!Number.isInteger(level) || level < 1 || level > 3) {
        throw new Error(`unsupported heading level ${level}`);
      }
      const body = serializeInlines(block.content);
      if (/[\n\r]/.test(body)) {
        throw new Error('heading content cannot contain a newline');
      }
      return '#'.repeat(level) + ' ' + body;
    }

    case 'bulletList':
    case 'orderedList': {
      const items = Array.isArray(block.content) ? block.content : [];
      if (items.length === 0) throw new Error('list must contain at least one item');
      const lines = [];
      items.forEach((item, idx) => {
        if (!item || item.type !== 'listItem') {
          throw new Error('list must only contain list items');
        }
        const children = Array.isArray(item.content) ? item.content : [];
        if (children.length !== 1 || !children[0] || children[0].type !== 'paragraph') {
          throw new Error('list item must contain exactly one paragraph');
        }
        const body = serializeInlines(children[0].content);
        if (/[\n\r]/.test(body)) {
          throw new Error('list item content cannot contain a newline');
        }
        if (type === 'bulletList') lines.push('- ' + body);
        else lines.push(`${idx + 1}. ${body}`);
      });
      return lines.join('\n');
    }

    case 'blockquote': {
      const children = Array.isArray(block.content) ? block.content : [];
      if (children.length !== 1 || !children[0] || children[0].type !== 'paragraph') {
        throw new Error('blockquote must contain exactly one paragraph');
      }
      const body = serializeInlines(children[0].content);
      return body
        .split('\n')
        .map((line) => '> ' + line)
        .join('\n');
    }

    case 'codeBlock': {
      const language = attrs.language === undefined || attrs.language === null ? '' : attrs.language;
      if (typeof language !== 'string' || !LANGUAGE_RE.test(language)) {
        throw new Error(`invalid code block language "${language}"`);
      }
      const children = Array.isArray(block.content) ? block.content : [];
      let code = '';
      for (const child of children) {
        if (!child || child.type !== 'text') {
          throw new Error('code block may only contain text');
        }
        if (Array.isArray(child.marks) && child.marks.length > 0) {
          throw new Error('code block text cannot have marks');
        }
        if (typeof child.text !== 'string') throw new Error('code block text is invalid');
        code += child.text;
      }
      let fenceLen = 3;
      let run = 0;
      for (let i = 0; i < code.length; i++) {
        if (code[i] === '`') {
          run += 1;
          if (run + 1 > fenceLen) fenceLen = run + 1;
        } else {
          run = 0;
        }
      }
      const fence = '`'.repeat(fenceLen);
      let out = fence + language + '\n';
      if (code !== '') out += code + '\n';
      out += fence;
      return out;
    }

    case 'horizontalRule':
      return '---';

    case 'image': {
      const alt = attrs.alt === undefined || attrs.alt === null ? '' : attrs.alt;
      const src = attrs.src === undefined || attrs.src === null ? '' : attrs.src;
      return '![' + escapeAlt(String(alt)) + '](' + String(src) + ')';
    }

    case 'video': {
      const src = attrs.src === undefined || attrs.src === null ? '' : attrs.src;
      if (typeof src !== 'string' || !validateVideoUrl(src)) {
        throw new Error('invalid video source');
      }
      const canonical = videoEmbedInfo(src)?.src || src;
      return ':::video\n' + canonical + '\n:::';
    }

    case 'table':
      return serializeTable(block);

    default:
      throw new Error(`unsupported block type "${type}"`);
  }
}

function normalizePreferredEntry(entry) {
  if (typeof entry === 'string') return { id: entry, type: null };
  if (entry && typeof entry === 'object') {
    const rawId =
      typeof entry.id === 'string'
        ? entry.id
        : typeof entry.blockId === 'string'
          ? entry.blockId
          : '';
    return {
      id: rawId,
      type: typeof entry.type === 'string' && entry.type !== '' ? entry.type : null,
    };
  }
  return { id: '', type: null };
}

// Returns the ordered top-level block IDs of doc (empty string for blocks
// without an ID). Use ensureBlockIds first when every block must have one.
export function getTopLevelBlockIds(doc) {
  if (!doc || typeof doc !== 'object' || !Array.isArray(doc.content)) {
    throw new Error('getTopLevelBlockIds expects a document with content');
  }
  return doc.content.map((block) => {
    const id = block && block.attrs ? block.attrs.blockId : '';
    return typeof id === 'string' ? id : '';
  });
}

// Assigns valid, unique block IDs to every top-level block in place.
//
// Existing valid and unique IDs on blocks are preserved (including legacy
// marker IDs). Optional preferredIds (ordered ID strings or {id, type} entries,
// e.g. from editor-config blockIds) are applied positionally only when the list
// matches the block count 1:1 and each entry is still valid/unused; when typed
// entries are supplied with a different count they are matched by block type in
// order. Duplicates, invalid IDs and unmatched blocks get fresh unique IDs.
export function ensureBlockIds(doc, preferredIds) {
  if (!doc || typeof doc !== 'object' || !Array.isArray(doc.content)) {
    throw new Error('ensureBlockIds expects a document with content');
  }
  const blocks = doc.content;
  if (preferredIds !== undefined && preferredIds !== null && !Array.isArray(preferredIds)) {
    throw new TypeError('ensureBlockIds preferredIds must be an array');
  }
  const preferred = Array.isArray(preferredIds)
    ? preferredIds.map(normalizePreferredEntry)
    : [];

  const used = new Set();
  const assigned = new Array(blocks.length).fill(false);

  // Pass 1: keep the first valid occurrence of every existing ID.
  blocks.forEach((block, index) => {
    if (!block || typeof block !== 'object') return;
    if (!block.attrs || typeof block.attrs !== 'object') block.attrs = {};
    const id = block.attrs.blockId;
    if (isValidBlockId(id) && !used.has(id)) {
      used.add(id);
      assigned[index] = true;
    }
  });

  const positional = preferred.length === blocks.length;
  const typed = preferred.some((entry) => entry.type !== null);

  if (positional) {
    blocks.forEach((block, index) => {
      if (assigned[index] || !block || typeof block !== 'object') return;
      const entry = preferred[index];
      if (!entry || !isValidBlockId(entry.id) || used.has(entry.id)) return;
      if (entry.type !== null && entry.type !== block.type) return;
      block.attrs.blockId = entry.id;
      used.add(entry.id);
      assigned[index] = true;
    });
  } else if (typed) {
    const usedPreferred = new Set();
    let nextPreferred = 0;
    blocks.forEach((block, index) => {
      if (assigned[index] || !block || typeof block !== 'object') return;
      for (let j = nextPreferred; j < preferred.length; j++) {
        const entry = preferred[j];
        if (
          !entry ||
          !isValidBlockId(entry.id) ||
          used.has(entry.id) ||
          usedPreferred.has(entry.id)
        ) {
          continue;
        }
        if (entry.type !== null && entry.type !== block.type) continue;
        block.attrs.blockId = entry.id;
        used.add(entry.id);
        usedPreferred.add(entry.id);
        assigned[index] = true;
        nextPreferred = j + 1;
        break;
      }
    });
  }

  // Pass 2: repair invalid/duplicate/missing IDs with freshly generated ones.
  blocks.forEach((block, index) => {
    if (!block || typeof block !== 'object') return;
    if (!block.attrs || typeof block.attrs !== 'object') block.attrs = {};
    if (assigned[index]) return;
    let next;
    do {
      next = newBlockId();
    } while (used.has(next));
    block.attrs.blockId = next;
    used.add(next);
    assigned[index] = true;
  });
  return doc;
}

export function serializeMarkdown(doc) {
  if (!doc || typeof doc !== 'object' || !Array.isArray(doc.content)) {
    throw new Error('serializeMarkdown expects a document with content');
  }
  if (doc.content.length === 0) return '';
  // Clean canonical Markdown: blocks separated by a blank line, output ending
  // with a single newline. No block ID markers are emitted; IDs live in the
  // sidecar block_ids array.
  const parts = [];
  for (const block of doc.content) {
    parts.push(serializeBlock(block));
  }
  return parts.join('\n\n') + '\n';
}

// ---------------------------------------------------------------------------
// Document validation
// ---------------------------------------------------------------------------

function validateInlineNodes(nodes, label, allowNewlines, errors) {
  if (nodes === undefined) return;
  if (!Array.isArray(nodes)) {
    errors.push(`${label}: inline content must be an array`);
    return;
  }
  nodes.forEach((node, idx) => {
    const where = `${label} inline ${idx}`;
    if (!node || typeof node !== 'object' || node.type !== 'text') {
      errors.push(`${where}: unsupported inline node type ${JSON.stringify(node && node.type)}`);
      return;
    }
    if (typeof node.text !== 'string' || node.text.length === 0) {
      errors.push(`${where}: text must be a non-empty string`);
      return;
    }
    if (!allowNewlines && /[\r\n]/.test(node.text)) {
      errors.push(`${where}: content cannot contain a newline`);
    }
    const marks = node.marks === undefined ? [] : node.marks;
    if (!Array.isArray(marks)) {
      errors.push(`${where}: marks must be an array`);
      return;
    }
    let hasLink = false;
    let hasWikiLink = false;
    for (const mark of marks) {
      if (!mark || typeof mark !== 'object') {
        errors.push(`${where}: invalid mark`);
        continue;
      }
      switch (mark.type) {
        case 'bold':
        case 'italic':
          break;
        case 'link': {
          hasLink = true;
          const href = mark.attrs && mark.attrs.href;
          if (typeof href !== 'string' || !validateLinkUrl(href)) {
            errors.push(`${where}: unsafe or invalid link ${JSON.stringify(href)}`);
          }
          break;
        }
        case 'wikiLink': {
          hasWikiLink = true;
          const target = mark.attrs && mark.attrs.target;
          if (typeof target !== 'string' || !validateWikiTarget(target)) {
            errors.push(`${where}: invalid wiki link target ${JSON.stringify(target)}`);
          }
          break;
        }
        default:
          errors.push(`${where}: unsupported mark type ${JSON.stringify(mark.type)}`);
      }
    }
    if (hasLink && hasWikiLink) {
      errors.push(`${where}: text cannot be both a link and a wiki link`);
    }
  });
}

function validateList(block, label, errors) {
  const items = block.content;
  if (!Array.isArray(items) || items.length === 0) {
    errors.push(`${label}: list must contain at least one item`);
    return;
  }
  items.forEach((item, idx) => {
    const itemLabel = `${label} item ${idx}`;
    if (!item || typeof item !== 'object' || item.type !== 'listItem') {
      errors.push(`${itemLabel}: expected a listItem`);
      return;
    }
    const children = item.content;
    if (!Array.isArray(children) || children.length !== 1 || !children[0] || children[0].type !== 'paragraph') {
      errors.push(`${itemLabel}: list item must contain exactly one paragraph`);
      return;
    }
    validateInlineNodes(children[0].content, itemLabel, false, errors);
  });
}

function validateTable(block, label, errors) {
  const rows = block.content;
  if (!Array.isArray(rows) || rows.length === 0) {
    errors.push(`${label}: table must contain at least one row`);
    return;
  }
  if (rows.length > MAX_TABLE_ROWS + 1) {
    errors.push(`${label}: table has too many rows (max ${MAX_TABLE_ROWS})`);
    return;
  }
  let width = null;
  rows.forEach((row, rowIndex) => {
    const rowLabel = `${label} row ${rowIndex}`;
    if (!row || typeof row !== 'object' || row.type !== 'tableRow') {
      errors.push(`${rowLabel}: expected tableRow`);
      return;
    }
    const cells = row.content;
    if (!Array.isArray(cells) || cells.length === 0) {
      errors.push(`${rowLabel}: must contain at least one cell`);
      return;
    }
    if (cells.length > MAX_TABLE_COLUMNS) {
      errors.push(`${rowLabel}: too many columns (${cells.length}, max ${MAX_TABLE_COLUMNS})`);
      return;
    }
    if (width === null) width = cells.length;
    else if (cells.length !== width) {
      errors.push(`${rowLabel}: has ${cells.length} cells, want ${width}`);
    }
    cells.forEach((cell, cellIndex) => {
      const cellLabel = `${rowLabel} cell ${cellIndex}`;
      if (!cell || typeof cell !== 'object' || (cell.type !== 'tableCell' && cell.type !== 'tableHeader')) {
        errors.push(`${cellLabel}: expected tableCell or tableHeader`);
        return;
      }
      const attrs = cell.attrs && typeof cell.attrs === 'object' ? cell.attrs : {};
      if (!isValidTableAlign(attrs.align)) {
        errors.push(`${cellLabel}: invalid alignment ${JSON.stringify(attrs.align)}`);
      }
      if (
        (attrs.colspan !== undefined && attrs.colspan !== 1) ||
        (attrs.rowspan !== undefined && attrs.rowspan !== 1)
      ) {
        errors.push(`${cellLabel}: merged table cells are not supported`);
      }
      const children = cell.content;
      if (!Array.isArray(children) || children.length !== 1 || !children[0] || children[0].type !== 'paragraph') {
        errors.push(`${cellLabel}: table cell must contain exactly one paragraph`);
        return;
      }
      validateInlineNodes(children[0].content, cellLabel, false, errors);
    });
  });
}

function validateBlock(block, label, errors) {
  const attrs = block.attrs && typeof block.attrs === 'object' ? block.attrs : {};
  switch (block.type) {
    case 'paragraph':
      validateInlineNodes(block.content, label, true, errors);
      break;
    case 'heading': {
      const level = attrs.level;
      if (!Number.isInteger(level) || level < 1 || level > 3) {
        errors.push(`${label}: unsupported heading level ${JSON.stringify(level)}`);
      }
      validateInlineNodes(block.content, label, false, errors);
      break;
    }
    case 'bulletList':
    case 'orderedList':
      validateList(block, label, errors);
      break;
    case 'blockquote': {
      const children = block.content;
      if (!Array.isArray(children) || children.length !== 1 || !children[0] || children[0].type !== 'paragraph') {
        errors.push(`${label}: blockquote must contain exactly one paragraph`);
        break;
      }
      validateInlineNodes(children[0].content, label, true, errors);
      break;
    }
    case 'codeBlock': {
      const language = attrs.language === undefined || attrs.language === null ? '' : attrs.language;
      if (typeof language !== 'string' || !LANGUAGE_RE.test(language)) {
        errors.push(`${label}: invalid code block language ${JSON.stringify(language)}`);
      }
      if (block.content !== undefined) {
        if (!Array.isArray(block.content)) {
          errors.push(`${label}: code block content must be an array`);
        } else {
          for (const child of block.content) {
            if (!child || child.type !== 'text' || typeof child.text !== 'string') {
              errors.push(`${label}: code block may only contain text`);
              continue;
            }
            if (Array.isArray(child.marks) && child.marks.length > 0) {
              errors.push(`${label}: code block text cannot have marks`);
            }
          }
        }
      }
      break;
    }
    case 'horizontalRule':
      if (Array.isArray(block.content) && block.content.length > 0) {
        errors.push(`${label}: horizontalRule cannot have content`);
      }
      break;
    case 'image': {
      if (typeof attrs.src !== 'string' || !isValidAssetUrl(attrs.src)) {
        errors.push(`${label}: invalid image asset url ${JSON.stringify(attrs.src)}`);
      }
      const alt = attrs.alt === undefined || attrs.alt === null ? '' : attrs.alt;
      if (typeof alt !== 'string' || /[\r\n]/.test(alt)) {
        errors.push(`${label}: invalid image alt text`);
      }
      break;
    }
    case 'video': {
      if (typeof attrs.src !== 'string' || !validateVideoUrl(attrs.src)) {
        errors.push(`${label}: invalid video source ${JSON.stringify(attrs.src)}`);
      }
      break;
    }
    case 'table':
      validateTable(block, label, errors);
      break;
    default:
      errors.push(`${label}: unsupported block type ${JSON.stringify(block.type)}`);
  }
}

export function collectDocumentErrors(doc) {
  const errors = [];
  if (!doc || typeof doc !== 'object' || doc.type !== 'doc') {
    errors.push('document must be a doc node');
    return errors;
  }
  if (!Array.isArray(doc.content)) {
    errors.push('document content must be an array');
    return errors;
  }
  const seenIds = new Set();
  doc.content.forEach((block, index) => {
    const label = `block ${index}`;
    if (!block || typeof block !== 'object') {
      errors.push(`${label}: block must be an object`);
      return;
    }
    const attrs = block.attrs && typeof block.attrs === 'object' ? block.attrs : {};
    const blockId = attrs.blockId;
    if (typeof blockId !== 'string' || blockId === '') {
      errors.push(`${label}: missing block id`);
    } else {
      if (!isValidBlockId(blockId)) {
        errors.push(`${label}: invalid block id ${JSON.stringify(blockId)}`);
      }
      if (seenIds.has(blockId)) {
        errors.push(`duplicate block id ${JSON.stringify(blockId)}`);
      }
      seenIds.add(blockId);
    }
    if (!SUPPORTED_BLOCKS.has(block.type)) {
      errors.push(`${label}: unsupported block type ${JSON.stringify(block.type)}`);
      return;
    }
    validateBlock(block, label, errors);
  });
  return errors;
}

export function validateDocument(doc) {
  return collectDocumentErrors(doc).length === 0;
}

// Re-exported for the editor toolbar/commands and tests.
export const markdownInternals = {
  blockMarker: BLOCK_MARKER_RE,
  language: LANGUAGE_RE,
};
