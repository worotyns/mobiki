import test from 'node:test';
import assert from 'node:assert/strict';

import { validateDocument, validateWikiTarget } from './markdown.js';

test('og is a reserved top-level page path segment in the editor validator', () => {
  assert.equal(validateWikiTarget('og'), false);
  assert.equal(validateWikiTarget('og/foo'), false);
  assert.equal(validateWikiTarget('foo/og'), true);
  assert.equal(validateWikiTarget('ogx'), true);
  assert.equal(validateWikiTarget('docs/og-guide'), true);
});

test('documents with a wiki link to /og/... are rejected by validateDocument', () => {
  const doc = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        attrs: { blockId: 'block-abcdef' },
        content: [
          {
            type: 'text',
            text: 'link',
            marks: [{ type: 'wikiLink', attrs: { target: 'og/foo' } }],
          },
        ],
      },
    ],
  };
  assert.equal(validateDocument(doc), false);
});

test('index is a reserved top-level page path segment in the editor validator', () => {
  assert.equal(validateWikiTarget('index'), false);
  assert.equal(validateWikiTarget('index/foo'), false);
  assert.equal(validateWikiTarget('foo/index'), true);
  assert.equal(validateWikiTarget('indexx'), true);
  assert.equal(validateWikiTarget('docs/index-guide'), true);
});

test('create and new are reserved top-level page path segments in the editor validator', () => {
  for (const reserved of ['create', 'new']) {
    assert.equal(validateWikiTarget(reserved), false, reserved);
    assert.equal(validateWikiTarget(reserved + '/foo'), false, reserved);
    assert.equal(validateWikiTarget('foo/' + reserved), true, reserved);
    assert.equal(validateWikiTarget(reserved + 'x'), true, reserved);
    assert.equal(validateWikiTarget('docs/' + reserved + '-guide'), true, reserved);
  }
});
