// Browser entry point: mounts the Tiptap editor when #editor-app and
// #editor-config are present, builds the toolbar, and wires autosave,
// heartbeat, publish and asset upload endpoints.

import { Editor } from '@tiptap/core';

import {
  ensureBlockIds,
  getTopLevelBlockIds,
  newBlockId,
  parseMarkdown,
  serializeMarkdown,
  validateLinkUrl,
  validateWikiTarget,
} from './markdown.js';
import {
  CODE_BLOCK_LANGUAGES,
  TOOLBAR_GROUPS,
  UPLOAD_ACCEPT,
  VIDEO_DIALOG_COPY,
  VIDEO_URL_ERROR,
  describeHttpError,
  formatLockStatus,
  formatSavedStatus,
  formatTags,
  normalizeCodeBlockLanguage,
  normalizeConfig,
  parseTags,
  planVideoInsertion,
  runAssetUpload,
  toolbarScrollState,
} from './editor-logic.js';
import { renderToolbarButtonContent } from './icons.js';
import { ApiError, createEditorApi, createSaveQueue } from './client.js';
import { pageTranslator } from './i18n.js';
import { createEditorExtensions } from './schema.js';

export * from './markdown.js';
export const version = '1.0.0';

const TOOLBAR_ITEMS_BY_COMMAND = new Map();
for (const group of TOOLBAR_GROUPS) {
  for (const item of group.items) TOOLBAR_ITEMS_BY_COMMAND.set(item.command, item);
}

function findElement(app, id) {
  if (typeof document === 'undefined') return null;
  return document.getElementById(id) || (app ? app.querySelector('#' + id) : null);
}

function makeEmptyDocument() {
  return {
    type: 'doc',
    content: [{ type: 'paragraph', attrs: { blockId: newBlockId() } }],
  };
}

function createInitialDocument(content, preferredIds) {
  if (typeof content !== 'string' || content.trim() === '') {
    return makeEmptyDocument();
  }
  const doc = parseMarkdown(content);
  ensureBlockIds(doc, preferredIds);
  if (!Array.isArray(doc.content) || doc.content.length === 0) {
    return makeEmptyDocument();
  }
  return doc;
}

function errorText(error, fallback = 'Request failed', t = null) {
  if (error instanceof ApiError && error.message) return error.message;
  if (error && typeof error.message === 'string' && error.message.trim() !== '') {
    if (error.name === 'TypeError') {
      return t
        ? t('js.editor.network_error', 'Network error — could not reach the server')
        : 'Network error — could not reach the server';
    }
    return error.message;
  }
  return fallback;
}

function promptForText(message, initialValue) {
  if (typeof window === 'undefined' || typeof window.prompt !== 'function') return null;
  try {
    return window.prompt(message, initialValue || '');
  } catch {
    return null;
  }
}

export function mountEditor(app, rawConfig) {
  if (!app) throw new Error('#editor-app is required');
  const config = normalizeConfig(rawConfig);
  const t = pageTranslator();

  const toolbarEl = findElement(app, 'editor-toolbar');
  const toolbarPrev = findElement(app, 'editor-toolbar-prev');
  const toolbarNext = findElement(app, 'editor-toolbar-next');
  const contentEl = findElement(app, 'editor-content');
  const statusEl = findElement(app, 'editor-status');
  const titleInput = findElement(app, 'page-title');
  const tagsInput = findElement(app, 'page-tags');
  const publishButton = findElement(app, 'publish-button');
  if (!contentEl) throw new Error('#editor-content is required');

  if (titleInput) titleInput.value = config.title;
  if (tagsInput) tagsInput.value = formatTags(config.tags);

  let editor = null;
  let queue = null;
  let blocked = false;
  let blockedMessage = '';
  let draftVersion = config.draftVersion;
  let expectedRevision = config.expectedRevision;
  let lockExpiresAt = null;
  let lastSavedText = '';
  let publishing = false;
  let heartbeatTimer = null;
  let heartbeatInFlight = false;
  let loadError = null;
  let videoDialog = null;
  let toolbarScrollWired = false;

  function updateToolbarScrollButtons() {
    if (!toolbarEl) return;
    const state = toolbarScrollState({
      scrollLeft: toolbarEl.scrollLeft,
      clientWidth: toolbarEl.clientWidth,
      scrollWidth: toolbarEl.scrollWidth,
    });
    if (toolbarPrev) {
      toolbarPrev.hidden = !state.canScrollLeft;
      toolbarPrev.disabled = !state.canScrollLeft;
    }
    if (toolbarNext) {
      toolbarNext.hidden = !state.canScrollRight;
      toolbarNext.disabled = !state.canScrollRight;
    }
  }

  function scrollToolbar(direction) {
    if (!toolbarEl) return;
    const step = Math.max(120, Math.round(toolbarEl.clientWidth * 0.65)) * direction;
    if (typeof toolbarEl.scrollBy === 'function') {
      toolbarEl.scrollBy({ left: step, behavior: 'smooth' });
    } else {
      toolbarEl.scrollLeft += step;
    }
    if (typeof window !== 'undefined') window.setTimeout(updateToolbarScrollButtons, 250);
  }

  function wireToolbarScroll() {
    if (toolbarScrollWired || !toolbarEl) return;
    toolbarScrollWired = true;
    toolbarEl.addEventListener('scroll', updateToolbarScrollButtons, { passive: true });
    if (toolbarPrev) toolbarPrev.addEventListener('click', () => scrollToolbar(-1));
    if (toolbarNext) toolbarNext.addEventListener('click', () => scrollToolbar(1));
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener('resize', updateToolbarScrollButtons);
    }
    if (typeof ResizeObserver !== 'undefined') {
      try {
        new ResizeObserver(updateToolbarScrollButtons).observe(toolbarEl);
      } catch {
        // ResizeObserver is a progressive enhancement.
      }
    }
  }

  function setStatus(text, state) {
    if (!statusEl) return;
    statusEl.textContent = text;
    if (state) statusEl.dataset.state = state;
    else delete statusEl.dataset.state;
  }

  function buildSnapshot() {
    const title = titleInput ? titleInput.value : '';
    const tags = parseTags(tagsInput ? tagsInput.value : '');
    const json = editor.getJSON();
    ensureBlockIds(json);
    const blockIds = getTopLevelBlockIds(json);
    const content = serializeMarkdown(json);
    return { title, tags, content, blockIds };
  }

  function readSnapshotSafe() {
    try {
      return { ok: true, snapshot: buildSnapshot() };
    } catch (error) {
      return { ok: false, error };
    }
  }

  function stopHeartbeat() {
    if (heartbeatTimer !== null) {
      const clear = typeof window !== 'undefined' && window.clearInterval
        ? window.clearInterval.bind(window)
        : globalThis.clearInterval;
      clear(heartbeatTimer);
      heartbeatTimer = null;
    }
  }

  function blockEditing(message) {
    blockedMessage = message || t('js.editor.locked', 'Editing locked — reload the page');
    if (!blocked) {
      blocked = true;
      closeVideoDialog({ restoreFocus: false });
      if (queue) queue.suspend();
      stopHeartbeat();
      if (editor) editor.setEditable(false);
      if (titleInput) titleInput.readOnly = true;
      if (tagsInput) tagsInput.readOnly = true;
      if (publishButton) publishButton.disabled = true;
    }
    setStatus(blockedMessage, 'error');
  }

  function handleSaveError(error) {
    const status = error && typeof error.status === 'number' ? error.status : 0;
    if (status === 401) {
      blockEditing(t('js.editor.session_expired', 'Session expired — sign in again'));
      return;
    }
    if (status === 410 || status === 423) {
      blockEditing(t('js.editor.lock_expired', 'Edit lock expired/lost — reload the page'));
      return;
    }
    if (status === 409) {
      blockEditing(errorText(error, t('js.editor.draft_conflict', 'Draft conflict — reload the page'), t));
      return;
    }
    if (status === 403) {
      blockEditing(errorText(error, describeHttpError(403, error && error.body, t), t));
      return;
    }
    setStatus(
      t('js.editor.save_failed', 'Save failed: {message}', {
        message: errorText(error, t('js.editor.request_failed_lower', 'request failed'), t),
      }),
      'error',
    );
  }

  function handleQueueState(event) {
    switch (event.state) {
      case 'saving':
        setStatus(t('js.editor.saving', 'Saving…'), 'saving');
        break;
      case 'saved': {
        const result = event.result && typeof event.result === 'object' ? event.result : {};
        if (result.expires_at !== undefined) lockExpiresAt = result.expires_at;
        lastSavedText = formatSavedStatus(result, t);
        if (!publishing) setStatus(lastSavedText, 'saved');
        break;
      }
      case 'dirty':
        if (!publishing) setStatus(t('js.editor.unsaved', 'Unsaved changes'), 'dirty');
        break;
      case 'clean':
        if (!publishing) {
          if (lastSavedText) setStatus(lastSavedText, 'saved');
          else setStatus('', 'idle');
        }
        break;
      case 'error':
        handleSaveError(event.error);
        break;
      default:
        break;
    }
  }

  const api = createEditorApi({ config });

  queue = createSaveQueue({
    debounceMs: config.autosaveDebounceMs,
    save: async (snapshot) => {
      const result = await api.saveDraft({
        title: snapshot.title,
        tags: snapshot.tags,
        content: snapshot.content,
        blockIds: snapshot.blockIds,
        baseDraftVersion: draftVersion,
      });
      if (result && result.draft_version !== undefined && result.draft_version !== null) {
        const nextVersion = Number(result.draft_version);
        if (Number.isFinite(nextVersion)) draftVersion = nextVersion;
      }
      if (result && result.expires_at !== undefined) lockExpiresAt = result.expires_at;
      return result;
    },
    onStateChange: handleQueueState,
  });

  let initialDoc;
  try {
    initialDoc = createInitialDocument(config.content, config.blockIds);
  } catch (error) {
    loadError = error;
    initialDoc = makeEmptyDocument();
  }

  editor = new Editor({
    element: contentEl,
    extensions: createEditorExtensions(),
    content: initialDoc,
    editable: !loadError,
    // Avoid injecting a runtime <style> tag (keeps strict style-src CSP happy);
    // the server-provided stylesheet styles .ProseMirror and the toolbar.
    injectCSS: false,
    editorProps: {
      attributes: {
        'aria-label': t('js.editor.page_content_aria', 'Page content'),
        'aria-multiline': 'true',
        spellcheck: 'true',
      },
    },
    onUpdate: () => {
      if (!queue || blocked || publishing) return;
      const result = readSnapshotSafe();
      if (!result.ok) {
        setStatus(
          t('js.editor.serialize_error', 'Could not serialize document: {message}', {
            message: errorText(result.error, t('js.editor.unknown_error', 'unknown error'), t),
          }),
          'error',
        );
        return;
      }
      queue.notify(result.snapshot);
    },
  });

  function updateToolbarState() {
    if (!toolbarEl || !editor) return;
    const buttons = toolbarEl.querySelectorAll('.mobiki-toolbar-button');
    for (const button of buttons) {
      const item = TOOLBAR_ITEMS_BY_COMMAND.get(button.dataset.command);
      if (!item) continue;
      let active = false;
      if (item.activeKind === 'heading') active = editor.isActive('heading', { level: item.level });
      else if (item.activeKind === 'mark') active = editor.isActive(item.markName);
      else if (item.activeKind === 'node') {
        active = item.language
          ? editor.isActive(item.nodeName, { language: item.language })
          : editor.isActive(item.nodeName);
      }
      button.classList.toggle('is-active', active);
      if (item.activeKind) button.setAttribute('aria-pressed', active ? 'true' : 'false');
      if (item.command === 'undo') {
        try {
          button.disabled = !editor.can().undo();
        } catch {
          button.disabled = false;
        }
      } else if (item.command === 'redo') {
        try {
          button.disabled = !editor.can().redo();
        } catch {
          button.disabled = false;
        }
      } else if (item.command.startsWith('table-')) {
        button.disabled = blocked || !editor.isActive('table');
      }
    }
    updateLanguageSelect();
  }

  function updateLanguageSelect() {
    if (!toolbarEl || !editor) return;
    const select = toolbarEl.querySelector('.mobiki-toolbar-language');
    if (!select) return;
    const inCodeBlock = editor.isActive('codeBlock');
    select.disabled = !inCodeBlock || blocked;
    if (!inCodeBlock) return;
    const attrs = editor.getAttributes('codeBlock') || {};
    const current = normalizeCodeBlockLanguage(attrs.language);
    let found = false;
    const options = select.querySelectorAll('option');
    for (const option of options) {
      if (option.value === current) {
        found = true;
        continue;
      }
      if (option.dataset && option.dataset.custom === 'true') option.remove();
    }
    if (!found) {
      const custom = document.createElement('option');
      custom.value = current;
      custom.textContent = current === '' ? t('js.editor.plain_text', 'Plain text') : current;
      custom.dataset.custom = 'true';
      select.appendChild(custom);
    }
    select.value = current;
  }

  function setCodeBlockLanguage(value) {
    if (!editor || blocked) return;
    if (!editor.isActive('codeBlock')) return;
    const language = normalizeCodeBlockLanguage(value);
    editor.chain().focus().updateAttributes('codeBlock', { language }).run();
    updateToolbarState();
  }

  function handleMetadataChange() {
    if (!queue || blocked || publishing) return;
    const result = readSnapshotSafe();
    if (!result.ok) {
      setStatus(
        t('js.editor.serialize_error', 'Could not serialize document: {message}', {
          message: errorText(result.error, t('js.editor.unknown_error', 'unknown error'), t),
        }),
        'error',
      );
      return;
    }
    queue.notify(result.snapshot);
  }

  function insertLink() {
    if (blocked) return;
    const current = (editor.getAttributes('link') && editor.getAttributes('link').href) || '';
    const raw = promptForText(
      t('js.editor.link_prompt', 'Link URL (http://, https://, mailto: or /path)'),
      current,
    );
    if (raw === null) return;
    const value = String(raw).trim();
    if (value === '') {
      if (editor.isActive('link')) {
        editor.chain().focus().extendMarkRange('link').unsetLink().run();
      }
      return;
    }
    if (!validateLinkUrl(value)) {
      setStatus(
        t('js.editor.invalid_link', 'Invalid link URL — use http://, https://, mailto: or a /path'),
        'error',
      );
      return;
    }
    const selectionEmpty = editor.state.selection.empty;
    if (selectionEmpty) {
      if (current) {
        editor.chain().focus().extendMarkRange('link').setLink({ href: value }).run();
      } else {
        editor
          .chain()
          .focus()
          .insertContent({
            type: 'text',
            text: value,
            marks: [{ type: 'link', attrs: { href: value } }],
          })
          .run();
      }
    } else {
      editor.chain().focus().setLink({ href: value }).run();
    }
  }

  function insertWikiLink() {
    if (blocked) return;
    const current = (editor.getAttributes('wikiLink') && editor.getAttributes('wikiLink').target) || '';
    const raw = promptForText(
      t('js.editor.wiki_link_prompt', 'Wiki link target (page path, e.g. getting-started)'),
      current,
    );
    if (raw === null) return;
    const target = String(raw).trim();
    if (target === '') return;
    if (!validateWikiTarget(target)) {
      setStatus(
        t(
          'js.editor.invalid_wiki_link',
          'Invalid wiki link target — use a lowercase page path such as topics/example',
        ),
        'error',
      );
      return;
    }
    editor
      .chain()
      .focus()
      .insertContent({
        type: 'text',
        text: target,
        marks: [{ type: 'wikiLink', attrs: { target } }],
      })
      .run();
  }

  function insertVideo() {
    if (blocked) return;
    const raw = promptForText(
      t('js.editor.video_prompt', 'Video URL (YouTube or Vimeo link, or any http(s) URL)'),
      '',
    );
    if (raw === null) return;
    const plan = planVideoInsertion(
      raw,
      t('js.editor.invalid_video_url', VIDEO_URL_ERROR),
    );
    if (plan.kind === 'noop') return;
    if (plan.kind === 'error') {
      setStatus(plan.error, 'error');
      return;
    }
    editor.chain().focus().insertContent(plan.content).run();
  }

  function closeVideoDialog({ restoreFocus = true } = {}) {
    if (!videoDialog) return;
    const { overlay, previousFocus } = videoDialog;
    videoDialog = null;
    if (overlay && overlay.parentNode) overlay.parentNode.removeChild(overlay);
    if (restoreFocus && previousFocus && typeof previousFocus.focus === 'function') {
      try {
        previousFocus.focus();
      } catch {
        // Focus restoration is best-effort.
      }
    }
  }

  function openVideoDialog() {
    if (blocked) {
      setStatus(blockedMessage || t('js.editor.locked', 'Editing locked — reload the page'), 'error');
      return;
    }
    if (typeof document === 'undefined') return;
    closeVideoDialog({ restoreFocus: false });
    const previousFocus = document.activeElement || null;

    const overlay = document.createElement('div');
    overlay.className = 'mobiki-video-dialog-backdrop';

    const dialog = document.createElement('div');
    dialog.className = 'mobiki-video-dialog';
    dialog.setAttribute('role', 'dialog');
    dialog.setAttribute('aria-modal', 'true');
    dialog.setAttribute('aria-labelledby', 'mobiki-video-dialog-title');
    dialog.setAttribute('aria-describedby', 'mobiki-video-dialog-description');

    const title = document.createElement('h2');
    title.id = 'mobiki-video-dialog-title';
    title.className = 'mobiki-video-dialog-title';
    title.textContent = t('js.editor.video_dialog_title', VIDEO_DIALOG_COPY.title);

    const description = document.createElement('p');
    description.id = 'mobiki-video-dialog-description';
    description.className = 'mobiki-video-dialog-description';
    description.textContent = t(
      'js.editor.video_dialog_description',
      VIDEO_DIALOG_COPY.description,
    );

    const options = document.createElement('div');
    options.className = 'mobiki-video-dialog-options';

    function makeOption(action, label, hint, onSelect) {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'mobiki-video-dialog-option';
      button.dataset.videoAction = action;
      const labelEl = document.createElement('span');
      labelEl.className = 'mobiki-video-dialog-option-label';
      labelEl.textContent = label;
      const hintEl = document.createElement('span');
      hintEl.className = 'mobiki-video-dialog-option-hint';
      hintEl.textContent = hint;
      button.appendChild(labelEl);
      button.appendChild(hintEl);
      button.addEventListener('click', () => {
        closeVideoDialog();
        onSelect();
      });
      return button;
    }

    const embedButton = makeOption(
      'embed',
      t('js.editor.video_embed_label', VIDEO_DIALOG_COPY.embedLabel),
      t('js.editor.video_embed_hint', VIDEO_DIALOG_COPY.embedHint),
      () => insertVideo(),
    );
    const uploadButton = makeOption(
      'upload',
      t('js.editor.video_upload_label', VIDEO_DIALOG_COPY.uploadLabel),
      t('js.editor.video_upload_hint', VIDEO_DIALOG_COPY.uploadHint),
      () => handleUpload('video'),
    );
    options.appendChild(embedButton);
    options.appendChild(uploadButton);

    const actions = document.createElement('div');
    actions.className = 'mobiki-video-dialog-actions';
    const cancelButton = document.createElement('button');
    cancelButton.type = 'button';
    cancelButton.className = 'mobiki-video-dialog-cancel';
    cancelButton.dataset.videoAction = 'cancel';
    cancelButton.textContent = t('js.editor.cancel', VIDEO_DIALOG_COPY.cancelLabel);
    cancelButton.addEventListener('click', () => closeVideoDialog());
    actions.appendChild(cancelButton);

    overlay.addEventListener('click', (event) => {
      if (event.target === overlay) closeVideoDialog();
    });
    overlay.addEventListener('keydown', (event) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        closeVideoDialog();
        return;
      }
      if (event.key !== 'Tab') return;
      const focusable = [embedButton, uploadButton, cancelButton];
      const current = focusable.indexOf(document.activeElement);
      const next = event.shiftKey
        ? (current <= 0 ? focusable.length - 1 : current - 1)
        : (current < 0 || current === focusable.length - 1 ? 0 : current + 1);
      event.preventDefault();
      try {
        focusable[next].focus();
      } catch {
        // Focus movement is best-effort.
      }
    });

    dialog.appendChild(title);
    dialog.appendChild(description);
    dialog.appendChild(options);
    dialog.appendChild(actions);
    overlay.appendChild(dialog);
    document.body.appendChild(overlay);
    videoDialog = { overlay, previousFocus };
    try {
      embedButton.focus();
    } catch {
      // Focus is best-effort.
    }
  }

  function pickFile(accept, onFile) {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = accept;
    input.hidden = true;
    input.setAttribute('aria-hidden', 'true');
    input.addEventListener('change', () => {
      const file = input.files && input.files[0];
      input.remove();
      if (file) onFile(file);
    });
    input.addEventListener('cancel', () => input.remove());
    document.body.appendChild(input);
    input.click();
  }

  function handleUpload(kind) {
    if (blocked) {
      setStatus(blockedMessage || t('js.editor.locked', 'Editing locked — reload the page'), 'error');
      return;
    }
    const accept = UPLOAD_ACCEPT[kind] || '*/*';
    pickFile(accept, (file) => {
      if (blocked) {
        setStatus(blockedMessage || t('js.editor.locked', 'Editing locked — reload the page'), 'error');
        return;
      }
      void runAssetUpload({
        kind,
        file,
        upload: (f, onStatus) => api.uploadAsset(f, { onStatus }),
        insertContent: (content) => editor.chain().focus().insertContent(content).run(),
        setStatus,
        t,
      }).then(() => updateToolbarState());
    });
  }

  function setTableColumnAlign(align) {
    if (!editor) return false;
    const state = editor.state;
    const selection = state.selection;
    const { $from } = selection;
    let tableDepth = -1;
    for (let depth = $from.depth; depth > 0; depth -= 1) {
      if ($from.node(depth).type.name === 'table') {
        tableDepth = depth;
        break;
      }
    }
    if (tableDepth < 0) return false;
    let rowDepth = -1;
    for (let depth = $from.depth; depth > tableDepth; depth -= 1) {
      if ($from.node(depth).type.name === 'tableRow') {
        rowDepth = depth;
        break;
      }
    }
    if (rowDepth < 0) return false;
    const column = $from.index(rowDepth);
    const tableNode = $from.node(tableDepth);
    const tablePos = $from.before(tableDepth);
    const tr = state.tr;
    let changed = false;
    tableNode.forEach((rowNode, rowOffset) => {
      if (!rowNode || rowNode.type.name !== 'tableRow' || column >= rowNode.childCount) return;
      let cellOffset = 0;
      for (let i = 0; i < column; i += 1) cellOffset += rowNode.child(i).nodeSize;
      const cell = rowNode.child(column);
      if (!cell || (cell.type.name !== 'tableCell' && cell.type.name !== 'tableHeader')) return;
      const cellPos = tablePos + 1 + rowOffset + 1 + cellOffset;
      tr.setNodeMarkup(cellPos, undefined, { ...cell.attrs, align });
      changed = true;
    });
    if (!changed) return false;
    editor.view.dispatch(tr);
    return true;
  }

  function runCommand(command) {
    if (!editor) return;
    switch (command) {
      case 'undo':
        editor.chain().focus().undo().run();
        break;
      case 'redo':
        editor.chain().focus().redo().run();
        break;
      case 'h1':
        editor.chain().focus().toggleHeading({ level: 1 }).run();
        break;
      case 'h2':
        editor.chain().focus().toggleHeading({ level: 2 }).run();
        break;
      case 'h3':
        editor.chain().focus().toggleHeading({ level: 3 }).run();
        break;
      case 'bold':
        editor.chain().focus().toggleBold().run();
        break;
      case 'italic':
        editor.chain().focus().toggleItalic().run();
        break;
      case 'bullet-list':
        editor.chain().focus().toggleBulletList().run();
        break;
      case 'ordered-list':
        editor.chain().focus().toggleOrderedList().run();
        break;
      case 'blockquote':
        editor.chain().focus().toggleBlockquote().run();
        break;
      case 'code-block':
        editor.chain().focus().toggleCodeBlock().run();
        break;
      case 'mermaid':
        editor.chain().focus().setCodeBlock({ language: 'mermaid' }).run();
        break;
      case 'divider':
        editor.chain().focus().setHorizontalRule().run();
        break;
      case 'link':
        insertLink();
        break;
      case 'wiki-link':
        insertWikiLink();
        break;
      case 'image':
        handleUpload('image');
        break;
      case 'video':
        openVideoDialog();
        break;
      case 'attachment':
        handleUpload('attachment');
        break;
      case 'table':
        editor
          .chain()
          .focus()
          .insertTable({ rows: 3, cols: 3, withHeaderRow: true })
          .run();
        break;
      case 'table-add-row':
        editor.chain().focus().addRowAfter().run();
        break;
      case 'table-del-row':
        editor.chain().focus().deleteRow().run();
        break;
      case 'table-add-col':
        editor.chain().focus().addColumnAfter().run();
        break;
      case 'table-del-col':
        editor.chain().focus().deleteColumn().run();
        break;
      case 'table-del':
        editor.chain().focus().deleteTable().run();
        break;
      case 'table-align-left':
        setTableColumnAlign('left');
        break;
      case 'table-align-center':
        setTableColumnAlign('center');
        break;
      case 'table-align-right':
        setTableColumnAlign('right');
        break;
      default:
        break;
    }
    updateToolbarState();
  }

  function buildToolbar() {
    if (!toolbarEl) return;
    toolbarEl.classList.add('mobiki-toolbar');
    toolbarEl.setAttribute('role', 'toolbar');
    toolbarEl.setAttribute('aria-label', t('js.editor.toolbar_aria', 'Editor toolbar'));
    while (toolbarEl.firstChild) toolbarEl.removeChild(toolbarEl.firstChild);
    for (const group of TOOLBAR_GROUPS) {
      const groupEl = document.createElement('div');
      groupEl.className = 'mobiki-toolbar-group';
      groupEl.setAttribute('role', 'group');
      groupEl.setAttribute('aria-label', t(`js.editor.toolbar.group.${group.name}`, group.name));
      for (const item of group.items) {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'mobiki-toolbar-button';
        button.dataset.command = item.command;
        button.setAttribute('aria-label', t(`js.editor.toolbar.${item.command}.aria`, item.ariaLabel));
        button.title = t(`js.editor.toolbar.${item.command}.title`, item.title);
        button.innerHTML = renderToolbarButtonContent(item);
        if (item.activeKind) button.setAttribute('aria-pressed', 'false');
        button.addEventListener('click', () => runCommand(item.command));
        groupEl.appendChild(button);
      }
      toolbarEl.appendChild(groupEl);
    }

    const languageGroup = document.createElement('div');
    languageGroup.className = 'mobiki-toolbar-group mobiki-toolbar-language-group';
    languageGroup.setAttribute('role', 'group');
    languageGroup.setAttribute('aria-label', t('js.editor.code_language_aria', 'Code block language'));
    const languageLabel = document.createElement('label');
    languageLabel.className = 'visually-hidden';
    languageLabel.setAttribute('for', 'editor-code-language');
    languageLabel.textContent = t('js.editor.code_language_aria', 'Code block language');
    const languageSelect = document.createElement('select');
    languageSelect.id = 'editor-code-language';
    languageSelect.className = 'mobiki-toolbar-select mobiki-toolbar-language';
    languageSelect.setAttribute('aria-label', t('js.editor.code_language_aria', 'Code block language'));
    languageSelect.title = t('js.editor.code_language_aria', 'Code block language');
    languageSelect.disabled = true;
    for (const language of CODE_BLOCK_LANGUAGES) {
      const option = document.createElement('option');
      option.value = language.value;
      option.textContent = language.label;
      languageSelect.appendChild(option);
    }
    languageSelect.addEventListener('change', () => {
      setCodeBlockLanguage(languageSelect.value);
      updateToolbarScrollButtons();
    });
    languageGroup.appendChild(languageLabel);
    languageGroup.appendChild(languageSelect);
    toolbarEl.appendChild(languageGroup);
    updateToolbarScrollButtons();
    if (typeof window !== 'undefined') window.setTimeout(updateToolbarScrollButtons, 0);
  }

  function startHeartbeat() {
    stopHeartbeat();
    if (blocked || !config.heartbeatIntervalMs || config.heartbeatIntervalMs <= 0) return;
    const setIntervalFn =
      typeof window !== 'undefined' && typeof window.setInterval === 'function'
        ? window.setInterval.bind(window)
        : globalThis.setInterval;
    heartbeatTimer = setIntervalFn(() => {
      sendHeartbeat();
    }, config.heartbeatIntervalMs);
  }

  async function sendHeartbeat() {
    if (blocked || heartbeatInFlight || publishing) return;
    heartbeatInFlight = true;
    try {
      const data = await api.heartbeat();
      if (data && data.expires_at !== undefined) lockExpiresAt = data.expires_at;
      if (!blocked) {
        setStatus(formatLockStatus(lockExpiresAt, lastSavedText, t), lastSavedText ? 'saved' : 'locked');
      }
    } catch (error) {
      const status = error && typeof error.status === 'number' ? error.status : 0;
      if (status === 401) blockEditing(t('js.editor.session_expired', 'Session expired — sign in again'));
      else if (status === 409 || status === 410 || status === 423) {
        blockEditing(t('js.editor.lock_expired', 'Edit lock expired/lost — reload the page'));
      } else if (status === 403) {
        blockEditing(
          errorText(
            error,
            t('js.editor.permission_denied', 'Permission denied — you cannot edit this page'),
            t,
          ),
        );
      } else if (!blocked) {
        setStatus(
          t('js.editor.heartbeat_failed', 'Heartbeat failed: {message}', {
            message: errorText(error, t('js.editor.network_error_short', 'network error'), t),
          }),
          'error',
        );
      }
    } finally {
      heartbeatInFlight = false;
    }
  }

  async function handlePublish() {
    if (publishing) return;
    if (blocked) {
      setStatus(blockedMessage || t('js.editor.locked', 'Editing locked — reload the page'), 'error');
      return;
    }
    publishing = true;
    let navigated = false;
    if (publishButton) publishButton.disabled = true;
    const wasEditable = editor.isEditable;
    editor.setEditable(false);
    if (titleInput) titleInput.readOnly = true;
    if (tagsInput) tagsInput.readOnly = true;
    try {
      const snapshotResult = readSnapshotSafe();
      if (!snapshotResult.ok) throw snapshotResult.error;
      const snapshot = snapshotResult.snapshot;
      await queue.flush(snapshot);
      if (blocked) {
        throw new Error(blockedMessage || t('js.editor.locked', 'Editing locked — reload the page'));
      }
      setStatus(t('js.editor.publishing', 'Publishing…'), 'publishing');
      const data = await api.publish({
        title: snapshot.title,
        tags: snapshot.tags,
        content: snapshot.content,
        blockIds: snapshot.blockIds,
        expectedRevision,
        draftVersion,
      });
      const redirect = data && typeof data.redirect === 'string' ? data.redirect : '';
      const target = redirect || '/' + (config.path || '');
      navigated = true;
      if (typeof window !== 'undefined' && window.location) {
        window.location.href = target;
      }
    } catch (error) {
      const status = error && typeof error.status === 'number' ? error.status : 0;
      if (status === 401) blockEditing(t('js.editor.session_expired', 'Session expired — sign in again'));
      else if (status === 410 || status === 423) {
        blockEditing(t('js.editor.lock_expired', 'Edit lock expired/lost — reload the page'));
      } else if (status === 403) {
        blockEditing(errorText(error, describeHttpError(403, error && error.body, t), t));
      } else {
        setStatus(errorText(error, t('js.editor.publish_failed', 'Publish failed'), t), 'error');
      }
    } finally {
      publishing = false;
      if (!navigated) {
        if (blocked) {
          editor.setEditable(false);
          if (publishButton) publishButton.disabled = true;
        } else {
          editor.setEditable(wasEditable);
          if (titleInput) titleInput.readOnly = false;
          if (tagsInput) tagsInput.readOnly = false;
          if (publishButton) publishButton.disabled = false;
        }
      }
    }
  }

  buildToolbar();
  wireToolbarScroll();
  updateToolbarState();
  editor.on('selectionUpdate', updateToolbarState);
  editor.on('transaction', updateToolbarState);

  if (titleInput) titleInput.addEventListener('input', handleMetadataChange);
  if (tagsInput) tagsInput.addEventListener('input', handleMetadataChange);
  if (publishButton) publishButton.addEventListener('click', handlePublish);

  const baselineResult = readSnapshotSafe();
  if (baselineResult.ok) {
    queue.setBaseline(baselineResult.snapshot);
  } else {
    blockEditing(
      t('js.editor.could_not_load', 'Could not load page content: {message}', {
        message: errorText(
          baselineResult.error,
          t('js.editor.serialization_error', 'serialization error'),
          t,
        ),
      }),
    );
  }

  if (loadError) {
    blockEditing(
      t('js.editor.could_not_load', 'Could not load page content: {message}', {
        message: errorText(loadError, t('js.editor.parse_error', 'parse error'), t),
      }),
    );
  } else if (!blocked) {
    startHeartbeat();
    try {
      editor.commands.focus();
    } catch {
      // Focus is best-effort (e.g. when the document is not focusable yet).
    }
  }

  function handleBeforeUnload(event) {
    if (queue && queue.isDirty()) {
      event.preventDefault();
      event.returnValue = '';
      return '';
    }
    return undefined;
  }
  if (typeof window !== 'undefined') {
    window.addEventListener('beforeunload', handleBeforeUnload);
  }

  if (statusEl && !statusEl.dataset.state) statusEl.dataset.state = 'idle';

  return {
    config,
    editor,
    queue,
    api,
    isBlocked: () => blocked,
    getDraftVersion: () => draftVersion,
    getLockExpiresAt: () => lockExpiresAt,
    destroy() {
      closeVideoDialog({ restoreFocus: false });
      stopHeartbeat();
      if (titleInput) titleInput.removeEventListener('input', handleMetadataChange);
      if (tagsInput) tagsInput.removeEventListener('input', handleMetadataChange);
      if (publishButton) publishButton.removeEventListener('click', handlePublish);
      if (typeof window !== 'undefined') {
        window.removeEventListener('beforeunload', handleBeforeUnload);
      }
      if (editor) editor.destroy();
    },
  };
}

export function autoMount() {
  if (typeof document === 'undefined') return null;
  const app = document.getElementById('editor-app');
  const configEl = document.getElementById('editor-config');
  if (!app || !configEl) return null;
  if (app.dataset.mobikiMounted === 'true') return null;
  app.dataset.mobikiMounted = 'true';
  try {
    const raw = JSON.parse(configEl.textContent || '{}');
    return mountEditor(app, raw);
  } catch (error) {
    app.dataset.mobikiMounted = 'false';
    const statusEl = document.getElementById('editor-status');
    if (statusEl) {
      const t = pageTranslator();
      statusEl.textContent = t('js.editor.could_not_start', 'Could not start editor: {message}', {
        message: errorText(
          error,
          t('js.editor.invalid_configuration', 'invalid configuration'),
          t,
        ),
      });
      statusEl.dataset.state = 'error';
    }
    return null;
  }
}

if (typeof document !== 'undefined') {
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', autoMount, { once: true });
  } else {
    autoMount();
  }
}
