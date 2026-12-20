import test from 'node:test';
import assert from 'node:assert/strict';

import { validateWikiTarget } from './markdown.js';

test('mcp is a reserved top-level page path segment in the editor validator', () => {
  assert.equal(validateWikiTarget('mcp'), false);
  assert.equal(validateWikiTarget('mcp/foo'), false);
  assert.equal(validateWikiTarget('foo/mcp'), true);
  assert.equal(validateWikiTarget('mcpx'), true);
  assert.equal(validateWikiTarget('docs/mcp-guide'), true);
});
