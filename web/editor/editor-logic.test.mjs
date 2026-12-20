import test from 'node:test';
import assert from 'node:assert/strict';

import {
  CODE_BLOCK_LANGUAGES,
  DEFAULT_ENDPOINTS,
  KEYBOARD_SHORTCUTS,
  TOOLBAR_COMMANDS,
  TOOLBAR_GROUPS,
  UPLOAD_ACCEPT,
  describeHttpError,
  formatLockStatus,
  formatSavedStatus,
  formatTags,
  isEditBlockedStatus,
  isLockLostStatus,
  isSessionExpiredStatus,
  normalizeBlockIds,
  normalizeCodeBlockLanguage,
  normalizeConfig,
  parseTags,
  snapshotKey,
} from './editor-logic.js';

test('normalizeConfig supplies defaults and preserves server values', () => {
  const config = normalizeConfig({
    pageId: 'page-abcdef',
    path: 'getting-started',
    token: 'lock-token',
    draftVersion: 3,
    expectedRevision: 2,
    title: 'Getting started',
    tags: ['one', 'two'],
    content: '# Getting started\n',
    blockIds: ['block-a', 'block-b'],
    isNew: true,
    csrfToken: 'csrf',
    autosaveDebounceMs: 1200,
    heartbeatIntervalMs: 45000,
    endpoints: { draft: '/custom/draft' },
  });
  assert.equal(config.pageId, 'page-abcdef');
  assert.equal(config.draftVersion, 3);
  assert.equal(config.expectedRevision, 2);
  assert.deepEqual(config.tags, ['one', 'two']);
  assert.equal(config.content, '# Getting started\n');
  assert.deepEqual(config.blockIds, ['block-a', 'block-b']);
  assert.equal(config.csrfToken, 'csrf');
  assert.equal(config.autosaveDebounceMs, 1200);
  assert.equal(config.heartbeatIntervalMs, 45000);
  assert.equal(config.endpoints.draft, '/custom/draft');
  assert.equal(config.endpoints.publish, DEFAULT_ENDPOINTS.publish);
  assert.equal(config.endpoints.heartbeat, DEFAULT_ENDPOINTS.heartbeat);
  assert.equal(config.endpoints.assets, DEFAULT_ENDPOINTS.assets);

  const defaults = normalizeConfig({});
  assert.equal(defaults.autosaveDebounceMs, 1500);
  assert.equal(defaults.heartbeatIntervalMs, 60000);
  assert.deepEqual(defaults.endpoints, DEFAULT_ENDPOINTS);
  assert.deepEqual(defaults.tags, []);
  assert.deepEqual(defaults.blockIds, []);
  assert.equal(defaults.draftVersion, 0);

  // Older configs without blockIds fall back to an empty list; invalid entries
  // are dropped while order is preserved.
  assert.deepEqual(normalizeBlockIds(undefined), []);
  assert.deepEqual(normalizeBlockIds('block-a'), []);
  assert.deepEqual(normalizeBlockIds(['block-a', 7, '', 'block-b']), [
    'block-a',
    'block-b',
  ]);
  assert.deepEqual(
    normalizeConfig({ blockIds: ['block-1', null] }).blockIds,
    ['block-1'],
  );
});

test('parseTags / formatTags handle comma-separated tags', () => {
  assert.deepEqual(parseTags(' one, two ,, three '), ['one', 'two', 'three']);
  assert.deepEqual(parseTags(['a', ' b ']), ['a', 'b']);
  assert.deepEqual(parseTags(''), []);
  assert.equal(formatTags(['one', 'two']), 'one, two');
  assert.equal(formatTags(null), '');
});

test('describeHttpError maps statuses and reads {error, code}', () => {
  assert.equal(describeHttpError(401, { error: 'nope' }), 'Session expired — sign in again');
  assert.equal(
    describeHttpError(410, {}),
    'Edit lock expired/lost — reload the page',
  );
  assert.equal(
    describeHttpError(423, {}),
    'Edit lock expired/lost — reload the page',
  );
  assert.match(describeHttpError(409, { error: 'draft changed' }), /draft changed/);
  assert.match(describeHttpError(409, { code: 'conflict' }), /conflict/);
  assert.match(describeHttpError(413, {}), /File too large/);
  assert.match(describeHttpError(415, { error: 'bad type' }), /bad type/);
  assert.match(describeHttpError(400, { error: 'missing title' }), /missing title/);
  assert.match(describeHttpError(500, {}), /Server error/);
  assert.equal(isEditBlockedStatus(401), true);
  assert.equal(isEditBlockedStatus(409), true);
  assert.equal(isEditBlockedStatus(500), false);
  assert.equal(isSessionExpiredStatus(401), true);
  assert.equal(isLockLostStatus(410), true);
});

test('status formatting helpers', () => {
  assert.match(formatSavedStatus({ updated_at: '2026-01-01T12:00:00Z' }), /^Saved /);
  assert.equal(formatSavedStatus({}), 'Saved');
  assert.match(formatLockStatus('2026-01-01T12:00:00Z', 'Saved 12:00:00'), /Saved/);
  assert.match(formatLockStatus(null, ''), /lock active/i);
});

test('toolbar contains all required commands with accessible metadata', () => {
  const required = [
    'undo',
    'redo',
    'h1',
    'h2',
    'h3',
    'bold',
    'italic',
    'bullet-list',
    'ordered-list',
    'blockquote',
    'code-block',
    'mermaid',
    'divider',
    'link',
    'wiki-link',
    'image',
    'video',
    'attachment',
    'table',
    'table-add-row',
    'table-del-row',
    'table-add-col',
    'table-del-col',
    'table-del',
    'table-align-left',
    'table-align-center',
    'table-align-right',
  ];
  for (const command of required) {
    assert.ok(TOOLBAR_COMMANDS.includes(command), `missing toolbar command ${command}`);
  }
  let count = 0;
  for (const group of TOOLBAR_GROUPS) {
    assert.ok(group.name);
    for (const item of group.items) {
      count += 1;
      assert.ok(item.label);
      assert.ok(item.ariaLabel);
      assert.ok(item.title);
    }
  }
  assert.equal(count, TOOLBAR_COMMANDS.length);
  assert.match(UPLOAD_ACCEPT.image, /image/);
  assert.match(UPLOAD_ACCEPT.video, /video/);
  assert.match(UPLOAD_ACCEPT.attachment, /pdf/);
});

test('mermaid toolbar command targets codeBlock with language mermaid', () => {
  const mermaid = TOOLBAR_GROUPS.flatMap((group) => group.items).find(
    (item) => item.command === 'mermaid',
  );
  assert.ok(mermaid);
  assert.equal(mermaid.nodeName, 'codeBlock');
  assert.equal(mermaid.language, 'mermaid');
  assert.equal(mermaid.activeKind, 'node');
  for (const item of TOOLBAR_GROUPS.flatMap((group) => group.items)) {
    if (item.language) assert.equal(normalizeCodeBlockLanguage(item.language), item.language);
  }
});

test('code block language options include plaintext, mermaid and common languages', () => {
  const values = CODE_BLOCK_LANGUAGES.map((option) => option.value);
  assert.ok(values.includes(''));
  assert.ok(values.includes('mermaid'));
  assert.ok(values.includes('go'));
  assert.ok(values.includes('js'));
  for (const option of CODE_BLOCK_LANGUAGES) {
    assert.match(option.value, /^[A-Za-z0-9_+#.-]{0,32}$/);
    assert.ok(option.label);
  }
  assert.equal(normalizeCodeBlockLanguage('mermaid'), 'mermaid');
  assert.equal(normalizeCodeBlockLanguage('  go '), 'go');
  assert.equal(normalizeCodeBlockLanguage(''), '');
  assert.equal(normalizeCodeBlockLanguage(null), '');
  assert.equal(normalizeCodeBlockLanguage('bad lang'), '');
  assert.equal(normalizeCodeBlockLanguage('x'.repeat(33)), '');
});

test('keyboard shortcut configuration documents undo/redo and bold/italic', () => {
  assert.ok(KEYBOARD_SHORTCUTS.undo.includes('Mod-z'));
  assert.ok(KEYBOARD_SHORTCUTS.redo.includes('Shift-Mod-z'));
  assert.ok(KEYBOARD_SHORTCUTS.bold.includes('Mod-b'));
  assert.ok(KEYBOARD_SHORTCUTS.italic.includes('Mod-i'));
});

test('snapshotKey changes only with real field changes', () => {
  const a = snapshotKey({ title: 'T', tags: ['x'], content: 'A' });
  const b = snapshotKey({ title: 'T', tags: ['x'], content: 'A' });
  const c = snapshotKey({ title: 'T', tags: ['x'], content: 'B' });
  assert.equal(a, b);
  assert.notEqual(a, c);

  const idsA = snapshotKey({
    title: 'T',
    tags: ['x'],
    content: 'A',
    blockIds: ['block-a'],
  });
  const idsB = snapshotKey({
    title: 'T',
    tags: ['x'],
    content: 'A',
    blockIds: ['block-b'],
  });
  assert.notEqual(idsA, idsB);
});
