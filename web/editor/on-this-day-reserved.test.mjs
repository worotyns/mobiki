import assert from 'node:assert/strict';
import test from 'node:test';

import { validateWikiTarget } from './markdown.js';

test('on-this-day is a reserved top-level page path segment in the editor validator', () => {
  assert.equal(validateWikiTarget('on-this-day'), false);
  assert.equal(validateWikiTarget('on-this-day/foo'), false);
  assert.equal(validateWikiTarget('foo/on-this-day'), true);
  assert.equal(validateWikiTarget('on-this-dayx'), true);
  assert.equal(validateWikiTarget('docs/on-this-day-guide'), true);
});
