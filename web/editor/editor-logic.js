// Pure editor helpers shared by the browser app and Node tests.
// No DOM or Tiptap dependencies live here.

import {
  classifyVideoInput,
  validateAssetUrl,
  validateCodeLanguage,
  validateLinkUrl,
} from './markdown.js';

function fallbackInterpolate(template, vars) {
  if (!vars || typeof vars !== 'object') return template;
  return String(template).replace(/\{(\w+)\}/g, (match, name) =>
    Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : match,
  );
}

function localize(t, key, fallback, vars) {
  if (typeof t === 'function') return t(key, fallback, vars);
  return fallbackInterpolate(fallback, vars);
}

export const VIDEO_URL_ERROR =
  'Invalid video URL — use a YouTube/Vimeo link or a safe http(s) URL';

export const VIDEO_DIALOG_COPY = Object.freeze({
  title: 'Insert video',
  description:
    'Embed a YouTube or Vimeo URL, link an external video, or upload a local video file.',
  embedLabel: 'Embed / URL',
  embedHint: 'YouTube, Vimeo or external link',
  uploadLabel: 'Upload video',
  uploadHint: 'MP4, WebM or Ogg file',
  cancelLabel: 'Cancel',
});

export function planVideoInsertion(raw, errorMessage = VIDEO_URL_ERROR) {
  const parsed = classifyVideoInput(raw);
  if (parsed.kind === 'empty') return { kind: 'noop' };
  if (parsed.kind === 'video') {
    return {
      kind: 'video',
      provider: parsed.provider,
      content: { type: 'video', attrs: { src: parsed.src } },
    };
  }
  if (parsed.kind === 'link') {
    return {
      kind: 'link',
      content: {
        type: 'text',
        text: parsed.href,
        marks: [{ type: 'link', attrs: { href: parsed.href } }],
      },
    };
  }
  return { kind: 'error', error: errorMessage };
}

// Turns a successful asset upload response into Tiptap content for the given
// toolbar kind. Throws a user-facing error when the response is inconsistent.
export function planUploadedAssetInsertion(kind, file, data, t = null) {
  const url = data && typeof data.url === 'string' ? data.url : '';
  if (url === '') {
    throw new Error(
      localize(t, 'js.editor.upload_no_url', 'Upload response did not include a URL'),
    );
  }
  const fileName = file && typeof file.name === 'string' ? file.name : '';
  if (kind === 'image') {
    if (data.kind && data.kind !== 'image') {
      throw new Error(
        localize(t, 'js.editor.upload_not_image', 'Uploaded file is not an image'),
      );
    }
    if (!validateAssetUrl(url)) {
      throw new Error(
        localize(t, 'js.editor.upload_invalid_url', 'Upload returned an invalid asset URL'),
      );
    }
    return { type: 'image', attrs: { src: url, alt: fileName } };
  }
  if (kind === 'video') {
    if (data.kind && data.kind !== 'video') {
      throw new Error(
        localize(t, 'js.editor.upload_not_video', 'Uploaded file is not a video'),
      );
    }
    if (!validateAssetUrl(url)) {
      throw new Error(
        localize(t, 'js.editor.upload_invalid_url', 'Upload returned an invalid asset URL'),
      );
    }
    return { type: 'video', attrs: { src: url } };
  }
  if (!validateLinkUrl(url)) {
    throw new Error(
      localize(t, 'js.editor.upload_invalid_url', 'Upload returned an invalid asset URL'),
    );
  }
  return {
    type: 'text',
    text: fileName || url,
    marks: [{ type: 'link', attrs: { href: url } }],
  };
}

export function describeUploadError(error, t = null) {
  const status = error && typeof error.status === 'number' ? error.status : 0;
  if (status === 401) {
    return localize(t, 'js.editor.session_expired', 'Session expired — sign in again');
  }
  if (status === 413 || status === 415) {
    return describeHttpError(status, error && error.body, t);
  }
  if (error && typeof error.message === 'string' && error.message.trim() !== '') {
    if (error.name === 'TypeError') {
      return localize(
        t,
        'js.editor.network_error',
        'Network error — could not reach the server',
      );
    }
    return error.message;
  }
  return localize(t, 'js.editor.upload_failed', 'Upload failed');
}

// Runs an asset upload with status feedback and inserts the resulting node.
// Injectable callbacks keep this testable without a DOM or Tiptap editor.
export async function runAssetUpload({ kind, file, upload, insertContent, setStatus, t = null }) {
  if (!file) return { kind: 'noop' };
  const name = file.name || 'file';
  if (typeof setStatus === 'function') {
    setStatus(localize(t, 'js.editor.uploading', 'Uploading {name}…', { name }), 'uploading');
  }
  try {
    const data = await upload(file, (stage) => {
      if (stage === 'processing' && typeof setStatus === 'function') {
        setStatus(
          localize(t, 'js.editor.processing', 'Processing {name}…', { name }),
          'processing',
        );
      }
    });
    const content = planUploadedAssetInsertion(kind, file, data, t);
    if (typeof insertContent === 'function') insertContent(content);
    if (typeof setStatus === 'function') {
      setStatus(localize(t, 'js.editor.uploaded', 'Uploaded {name}', { name }), 'saved');
    }
    return { kind: 'uploaded', content, data };
  } catch (error) {
    const message = describeUploadError(error, t);
    if (typeof setStatus === 'function') setStatus(message, 'error');
    return { kind: 'error', error, message };
  }
}

export const DEFAULT_ENDPOINTS = {
  draft: '/api/draft',
  publish: '/api/publish',
  heartbeat: '/api/heartbeat',
  assets: '/api/assets',
};

export const DEFAULT_AUTOSAVE_DEBOUNCE_MS = 1500;
export const DEFAULT_HEARTBEAT_INTERVAL_MS = 60000;

export const TOOLBAR_GROUPS = [
  {
    name: 'history',
    items: [
      {
        command: 'undo',
        label: 'Undo',
        ariaLabel: 'Undo',
        title: 'Undo (Ctrl/Cmd+Z)',
        activeKind: null,
      },
      {
        command: 'redo',
        label: 'Redo',
        ariaLabel: 'Redo',
        title: 'Redo (Ctrl/Cmd+Shift+Z)',
        activeKind: null,
      },
    ],
  },
  {
    name: 'headings',
    items: [
      {
        command: 'h1',
        label: 'H1',
        ariaLabel: 'Heading 1',
        title: 'Heading 1',
        activeKind: 'heading',
        level: 1,
      },
      {
        command: 'h2',
        label: 'H2',
        ariaLabel: 'Heading 2',
        title: 'Heading 2',
        activeKind: 'heading',
        level: 2,
      },
      {
        command: 'h3',
        label: 'H3',
        ariaLabel: 'Heading 3',
        title: 'Heading 3',
        activeKind: 'heading',
        level: 3,
      },
    ],
  },
  {
    name: 'inline',
    items: [
      {
        command: 'bold',
        label: 'B',
        ariaLabel: 'Bold',
        title: 'Bold (Ctrl/Cmd+B)',
        activeKind: 'mark',
        markName: 'bold',
      },
      {
        command: 'italic',
        label: 'I',
        ariaLabel: 'Italic',
        title: 'Italic (Ctrl/Cmd+I)',
        activeKind: 'mark',
        markName: 'italic',
      },
    ],
  },
  {
    name: 'blocks',
    items: [
      {
        command: 'bullet-list',
        label: '• List',
        ariaLabel: 'Bullet list',
        title: 'Bullet list',
        activeKind: 'node',
        nodeName: 'bulletList',
      },
      {
        command: 'ordered-list',
        label: '1. List',
        ariaLabel: 'Ordered list',
        title: 'Ordered list',
        activeKind: 'node',
        nodeName: 'orderedList',
      },
      {
        command: 'blockquote',
        label: 'Quote',
        ariaLabel: 'Blockquote',
        title: 'Blockquote',
        activeKind: 'node',
        nodeName: 'blockquote',
      },
      {
        command: 'code-block',
        label: 'Code',
        ariaLabel: 'Code block',
        title: 'Code block',
        activeKind: 'node',
        nodeName: 'codeBlock',
      },
      {
        command: 'mermaid',
        label: 'Mermaid',
        ariaLabel: 'Mermaid diagram',
        title: 'Mermaid diagram',
        activeKind: 'node',
        nodeName: 'codeBlock',
        language: 'mermaid',
      },
      {
        command: 'divider',
        label: 'Divider',
        ariaLabel: 'Horizontal divider',
        title: 'Horizontal divider',
        activeKind: null,
      },
    ],
  },
  {
    name: 'insert',
    items: [
      {
        command: 'link',
        label: 'Link',
        ariaLabel: 'Insert link',
        title: 'Insert link',
        activeKind: 'mark',
        markName: 'link',
      },
      {
        command: 'wiki-link',
        label: 'Wiki link',
        ariaLabel: 'Insert wiki link',
        title: 'Insert wiki link',
        activeKind: 'mark',
        markName: 'wikiLink',
      },
      {
        command: 'image',
        label: 'Image',
        ariaLabel: 'Upload image',
        title: 'Upload image',
        activeKind: null,
      },
      {
        command: 'video',
        label: 'Video',
        ariaLabel: 'Insert video',
        title: 'Insert video (embed URL or upload file)',
        activeKind: null,
      },
      {
        command: 'attachment',
        label: 'Attachment',
        ariaLabel: 'Upload attachment',
        title: 'Upload attachment',
        activeKind: null,
      },
    ],
  },
  {
    name: 'table',
    items: [
      {
        command: 'table',
        label: 'Table',
        ariaLabel: 'Insert table',
        title: 'Insert table (3×3)',
        activeKind: null,
      },
      {
        command: 'table-add-row',
        label: 'Add row',
        ariaLabel: 'Add row',
        title: 'Add row below',
        activeKind: null,
      },
      {
        command: 'table-del-row',
        label: 'Delete row',
        ariaLabel: 'Delete row',
        title: 'Delete row',
        activeKind: null,
      },
      {
        command: 'table-add-col',
        label: 'Add column',
        ariaLabel: 'Add column',
        title: 'Add column to the right',
        activeKind: null,
      },
      {
        command: 'table-del-col',
        label: 'Delete column',
        ariaLabel: 'Delete column',
        title: 'Delete column',
        activeKind: null,
      },
      {
        command: 'table-del',
        label: 'Delete table',
        ariaLabel: 'Delete table',
        title: 'Delete table',
        activeKind: null,
      },
      {
        command: 'table-align-left',
        label: 'Align left',
        ariaLabel: 'Align column left',
        title: 'Align column left',
        activeKind: null,
      },
      {
        command: 'table-align-center',
        label: 'Align center',
        ariaLabel: 'Center column',
        title: 'Center column',
        activeKind: null,
      },
      {
        command: 'table-align-right',
        label: 'Align right',
        ariaLabel: 'Align column right',
        title: 'Align column right',
        activeKind: null,
      },
    ],
  },
];

export const TOOLBAR_COMMANDS = TOOLBAR_GROUPS.flatMap((group) =>
  group.items.map((item) => item.command),
);

// Language choices for the code block language selector. An unknown but valid
// language already present in a document is added to the select dynamically.
export const CODE_BLOCK_LANGUAGES = Object.freeze([
  { value: '', label: 'Plain text' },
  { value: 'mermaid', label: 'Mermaid' },
  { value: 'go', label: 'Go' },
  { value: 'js', label: 'JavaScript' },
  { value: 'ts', label: 'TypeScript' },
  { value: 'html', label: 'HTML' },
  { value: 'css', label: 'CSS' },
  { value: 'json', label: 'JSON' },
  { value: 'bash', label: 'Bash' },
  { value: 'sh', label: 'Shell' },
  { value: 'sql', label: 'SQL' },
  { value: 'python', label: 'Python' },
  { value: 'markdown', label: 'Markdown' },
  { value: 'yaml', label: 'YAML' },
]);

export function normalizeCodeBlockLanguage(raw) {
  if (typeof raw !== 'string') return '';
  const value = raw.trim();
  return validateCodeLanguage(value) ? value : '';
}

export const UPLOAD_ACCEPT = {
  image: 'image/*',
  video: 'video/*',
  attachment:
    '.pdf,.txt,.md,.csv,.json,.zip,.doc,.docx,.xls,.xlsx,.ppt,.pptx,' +
    'application/pdf,text/plain,text/markdown,application/json,application/zip',
};

// Shortcuts are registered by Tiptap extensions (Bold, Italic, UndoRedo,
// Blockquote); this table documents the contract and is verified by Node tests.
export const KEYBOARD_SHORTCUTS = {
  undo: ['Mod-z'],
  redo: ['Shift-Mod-z', 'Mod-y'],
  bold: ['Mod-b'],
  italic: ['Mod-i'],
  exitBlockquote: ['Enter', 'Mod-Enter', 'Ctrl-Enter'],
};

// Decides what Enter inside a single-paragraph blockquote should do.
// Return values:
//   'exit'  -> close the quote and create an empty paragraph after it,
//   'split' -> split the quote into two blockquote blocks at the caret,
//   null    -> not in a blockquote (let the default Enter behavior run).
export function resolveBlockquoteEnter({
  inBlockquote = false,
  selectionEmpty = true,
  atParagraphEnd = false,
  hasModifier = false,
} = {}) {
  if (!inBlockquote) return null;
  if (hasModifier) return 'exit';
  if (selectionEmpty && atParagraphEnd) return 'exit';
  return 'split';
}

export function parseTags(raw) {
  if (Array.isArray(raw)) {
    return raw.map((tag) => String(tag).trim()).filter(Boolean);
  }
  if (typeof raw !== 'string') return [];
  return raw
    .split(',')
    .map((tag) => tag.trim())
    .filter(Boolean);
}

export function formatTags(tags) {
  if (!Array.isArray(tags)) return '';
  return tags.map((tag) => String(tag)).join(', ');
}

export function normalizeBlockIds(raw) {
  if (!Array.isArray(raw)) return [];
  return raw.filter((id) => typeof id === 'string' && id !== '');
}

function positiveNumber(value, fallback) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? number : fallback;
}

function nonNegativeNumber(value, fallback) {
  const number = Number(value);
  return Number.isFinite(number) && number >= 0 ? number : fallback;
}

export function normalizeConfig(raw) {
  const source = raw && typeof raw === 'object' ? raw : {};
  const rawEndpoints =
    source.endpoints && typeof source.endpoints === 'object' ? source.endpoints : {};
  const endpoints = {};
  for (const key of Object.keys(DEFAULT_ENDPOINTS)) {
    endpoints[key] =
      typeof rawEndpoints[key] === 'string' && rawEndpoints[key] !== ''
        ? rawEndpoints[key]
        : DEFAULT_ENDPOINTS[key];
  }
  return {
    pageId: typeof source.pageId === 'string' ? source.pageId : String(source.pageId ?? ''),
    path: typeof source.path === 'string' ? source.path : String(source.path ?? ''),
    token: typeof source.token === 'string' ? source.token : String(source.token ?? ''),
    draftVersion: nonNegativeNumber(source.draftVersion, 0),
    expectedRevision: nonNegativeNumber(source.expectedRevision, 0),
    title: typeof source.title === 'string' ? source.title : '',
    tags: parseTags(source.tags),
    content: typeof source.content === 'string' ? source.content : '',
    blockIds: normalizeBlockIds(source.blockIds),
    isNew: Boolean(source.isNew),
    csrfToken: typeof source.csrfToken === 'string' ? source.csrfToken : String(source.csrfToken ?? ''),
    autosaveDebounceMs: positiveNumber(
      source.autosaveDebounceMs,
      DEFAULT_AUTOSAVE_DEBOUNCE_MS,
    ),
    heartbeatIntervalMs: nonNegativeNumber(
      source.heartbeatIntervalMs,
      DEFAULT_HEARTBEAT_INTERVAL_MS,
    ),
    endpoints,
  };
}

export function describeHttpError(status, body, t = null) {
  const data = body && typeof body === 'object' ? body : {};
  const detail = (() => {
    if (typeof data.error === 'string' && data.error.trim() !== '') {
      return data.error.trim();
    }
    if (typeof data.code === 'string' && data.code.trim() !== '') {
      return data.code.trim();
    }
    return '';
  })();

  if (status === 401) {
    return localize(t, 'js.editor.session_expired', 'Session expired — sign in again');
  }
  if (status === 410 || status === 423) {
    return localize(
      t,
      'js.editor.lock_expired',
      'Edit lock expired/lost — reload the page',
    );
  }
  if (status === 409) {
    return detail
      ? localize(t, 'js.editor.conflict_detail', 'Conflict: {detail}', { detail })
      : localize(t, 'js.editor.draft_conflict', 'Draft conflict — reload the page');
  }
  if (status === 403) {
    return detail
      ? localize(t, 'js.editor.permission_detail', 'Permission denied: {detail}', { detail })
      : localize(
          t,
          'js.editor.permission_denied',
          'Permission denied — you cannot edit this page',
        );
  }
  if (status === 413) {
    return detail
      ? localize(t, 'js.editor.file_too_large_detail', 'File too large: {detail}', { detail })
      : localize(t, 'js.editor.file_too_large', 'File too large (413)');
  }
  if (status === 415) {
    return detail
      ? localize(t, 'js.editor.unsupported_detail', 'Unsupported file type: {detail}', {
          detail,
        })
      : localize(t, 'js.editor.unsupported', 'Unsupported file type (415)');
  }
  if (status === 400) {
    return detail
      ? localize(t, 'js.editor.invalid_request_detail', 'Invalid request: {detail}', {
          detail,
        })
      : localize(t, 'js.editor.invalid_request', 'Invalid request (400)');
  }
  if (status >= 500) {
    return detail
      ? localize(t, 'js.editor.server_error_detail', 'Server error: {detail}', { detail })
      : localize(
          t,
          'js.editor.server_error',
          'Server error ({status}) — try again',
          { status },
        );
  }
  if (detail) {
    return localize(t, 'js.editor.http_detail', '{detail} (HTTP {status})', {
      detail,
      status,
    });
  }
  return localize(t, 'js.editor.request_failed', 'Request failed (HTTP {status})', {
    status,
  });
}

export function isEditBlockedStatus(status) {
  return status === 401 || status === 403 || status === 409 || status === 410 || status === 423;
}

export function isSessionExpiredStatus(status) {
  return status === 401;
}

export function isLockLostStatus(status) {
  return status === 409 || status === 410 || status === 423;
}

export function formatClock(value) {
  if (value === undefined || value === null || value === '') return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  try {
    return date.toLocaleTimeString([], {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    });
  } catch {
    return '';
  }
}

export function formatSavedStatus(response, t = null) {
  const data = response && typeof response === 'object' ? response : {};
  const time = formatClock(data.updated_at);
  return time
    ? localize(t, 'js.editor.saved_at', 'Saved {time}', { time })
    : localize(t, 'js.editor.saved', 'Saved');
}

export function formatLockStatus(expiresAt, savedText, t = null) {
  const time = formatClock(expiresAt);
  const lockText = time
    ? localize(t, 'js.editor.lock_until', 'Lock active until {time}', { time })
    : localize(t, 'js.editor.lock_active', 'Edit lock active');
  return savedText ? `${savedText} · ${lockText}` : lockText;
}

export function snapshotKey(snapshot) {
  const data = snapshot || {};
  const blockIds = Array.isArray(data.blockIds) ? data.blockIds : [];
  return JSON.stringify([
    data.title ?? '',
    data.tags ?? [],
    data.content ?? '',
    blockIds,
  ]);
}

// Pure geometry helper for the single-row toolbar scroll arrows.
export function toolbarScrollState({ scrollLeft = 0, clientWidth = 0, scrollWidth = 0 } = {}) {
  const left = Number(scrollLeft) || 0;
  const client = Math.max(0, Number(clientWidth) || 0);
  const content = Math.max(0, Number(scrollWidth) || 0);
  const maxScroll = Math.max(0, content - client);
  return {
    maxScroll,
    canScrollLeft: left > 1,
    canScrollRight: maxScroll > 1 && left < maxScroll - 1,
  };
}
