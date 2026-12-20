import assert from 'node:assert/strict';
import test from 'node:test';

import { validateWikiTarget } from './markdown.js';

test('contributions is a reserved top-level page path segment in the editor validator', () => {
  assert.equal(validateWikiTarget('contributions'), false);
  assert.equal(validateWikiTarget('contributions/foo'), false);
  assert.equal(validateWikiTarget('foo/contributions'), true);
  assert.equal(validateWikiTarget('contributionsx'), true);
  assert.equal(validateWikiTarget('docs/contributions-guide'), true);
});
