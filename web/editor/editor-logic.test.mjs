import test from 'node:test';
import assert from 'node:assert/strict';

import {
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
    content: '<!-- block:block-1 -->\nHello\n',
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
  assert.equal(defaults.draftVersion, 0);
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
    'divider',
    'link',
    'wiki-link',
    'image',
    'video',
    'attachment',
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
});
