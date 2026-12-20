import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  collectDocumentErrors,
  ensureBlockIds,
  isValidBlockId,
  newBlockId,
  parseMarkdown,
  serializeMarkdown,
  validateAssetUrl,
  validateDocument,
  validateLinkUrl,
  validateWikiTarget,
} from './markdown.js';

const here = path.dirname(fileURLToPath(import.meta.url));
const fixturePath = path.resolve(here, '../../internal/markdown/testdata/roundtrip.json');
const fixtures = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));

test('round-trips every shared Go fixture byte for byte', () => {
  assert.ok(fixtures.length > 0);
  for (const fixture of fixtures) {
    const doc = parseMarkdown(fixture.markdown);
    assert.equal(doc.type, 'doc');
    assert.equal(validateDocument(doc), true, `${fixture.name} should validate`);
    const out = serializeMarkdown(doc);
    assert.equal(out, fixture.markdown, fixture.name);
    const again = serializeMarkdown(parseMarkdown(out));
    assert.equal(again, out, `${fixture.name} should be idempotent`);
  }
});

test('parses all supported block and inline shapes into ProseMirror JSON', () => {
  const all = fixtures.find((f) => f.name === 'full-supported-subset').markdown;
  const doc = parseMarkdown(all);
  const blocks = doc.content;
  assert.deepEqual(
    blocks.map((b) => b.type),
    [
      'heading',
      'paragraph',
      'bulletList',
      'orderedList',
      'blockquote',
      'codeBlock',
      'horizontalRule',
      'image',
      'video',
    ],
  );

  assert.deepEqual(blocks[0].attrs, { level: 1, blockId: 'block-001' });
  assert.deepEqual(blocks[0].content, [{ type: 'text', text: 'Getting started' }]);

  const inline = blocks[1].content;
  assert.deepEqual(inline[1], {
    type: 'text',
    text: 'bold',
    marks: [{ type: 'bold' }],
  });
  assert.deepEqual(inline[3], {
    type: 'text',
    text: 'italic',
    marks: [{ type: 'italic' }],
  });
  assert.deepEqual(inline[5], {
    type: 'text',
    text: 'both',
    marks: [{ type: 'bold' }, { type: 'italic' }],
  });
  assert.deepEqual(inline[7], {
    type: 'text',
    text: 'link',
    marks: [{ type: 'link', attrs: { href: 'https://example.com' } }],
  });
  assert.deepEqual(inline[9], {
    type: 'text',
    text: 'getting-started',
    marks: [{ type: 'wikiLink', attrs: { target: 'getting-started' } }],
  });

  assert.equal(blocks[2].attrs.blockId, 'block-003');
  assert.equal(blocks[2].content.length, 2);
  assert.equal(blocks[2].content[0].type, 'listItem');
  assert.deepEqual(blocks[2].content[0].content[0], {
    type: 'paragraph',
    content: [{ type: 'text', text: 'first item' }],
  });
  assert.deepEqual(blocks[2].content[1].content[0].content, [
    { type: 'text', text: 'second ' },
    { type: 'text', text: 'item', marks: [{ type: 'bold' }] },
  ]);

  assert.equal(blocks[3].type, 'orderedList');
  assert.deepEqual(blocks[4].content, [
    {
      type: 'paragraph',
      content: [{ type: 'text', text: 'quoted line\nsecond line' }],
    },
  ]);

  assert.deepEqual(blocks[5].attrs, { language: 'go', blockId: 'block-006' });
  assert.deepEqual(blocks[5].content, [
    { type: 'text', text: 'package main\n\nfunc main() {}' },
  ]);
  assert.deepEqual(blocks[6].attrs, { blockId: 'block-007' });
  assert.deepEqual(blocks[7].attrs, {
    src: '/assets/asset-abcdef123456',
    alt: 'A diagram',
    blockId: 'block-008',
  });
  assert.deepEqual(blocks[8].attrs, {
    src: '/assets/asset-video123456',
    blockId: 'block-009',
  });
});

test('empty and whitespace content serializes to an empty string', () => {
  assert.equal(serializeMarkdown(parseMarkdown('')), '');
  assert.deepEqual(parseMarkdown(''), { type: 'doc', content: [] });
  assert.deepEqual(parseMarkdown('  \n\t\n'), { type: 'doc', content: [] });
  assert.equal(serializeMarkdown({ type: 'doc', content: [] }), '');
});

test('accepts markerless Markdown and assigns stable IDs via ensureBlockIds', () => {
  const src = '# Title\n\nA paragraph with [[other-page]] and [x](/other-page).\n\n- a\n- b\n';
  const doc = parseMarkdown(src);
  assert.equal(doc.content.length, 3);
  assert.equal(doc.content[0].type, 'heading');
  assert.equal(doc.content[0].attrs.blockId, '');
  assert.deepEqual(
    doc.content.map((b) => b.attrs.blockId),
    ['', '', ''],
  );
  ensureBlockIds(doc);
  const firstIds = doc.content.map((b) => b.attrs.blockId);
  for (const id of firstIds) {
    assert.equal(isValidBlockId(id), true);
    assert.match(id, /^block-[0-9a-f]{12}$/);
  }
  assert.equal(new Set(firstIds).size, 3);

  ensureBlockIds(doc);
  assert.deepEqual(
    doc.content.map((b) => b.attrs.blockId),
    firstIds,
  );

  const serialized = serializeMarkdown(doc);
  assert.match(serialized, /^<!-- block:block-[0-9a-f]{12} -->\n# Title\n\n/);
  assert.equal(serializeMarkdown(parseMarkdown(serialized)), serialized);
});

test('ensureBlockIds preserves existing IDs, repairs duplicates and invalid IDs', () => {
  const doc = parseMarkdown(
    '<!-- block:block-keep -->\none\n\n' +
      '<!-- block:block-keep -->\ntwo\n\n' +
      '<!-- block:block-second -->\nthree\n',
  );
  ensureBlockIds(doc);
  const ids = doc.content.map((b) => b.attrs.blockId);
  assert.equal(ids[0], 'block-keep');
  assert.equal(ids[2], 'block-second');
  assert.equal(isValidBlockId(ids[1]), true);
  assert.notEqual(ids[1], 'block-keep');
  assert.equal(new Set(ids).size, 3);

  const invalid = parseMarkdown('<!-- block:no-prefix -->\nA\n\n<!-- block:block-UPPER -->\nB\n');
  ensureBlockIds(invalid);
  assert.equal(invalid.content[0].attrs.blockId.startsWith('block-'), true);
  assert.notEqual(invalid.content[0].attrs.blockId, 'no-prefix');
  assert.equal(validateDocument(invalid), true);
});

test('serializer fills missing IDs on a copy without mutating the input', () => {
  const doc = parseMarkdown('Hello');
  assert.equal(doc.content[0].attrs.blockId, '');
  const out = serializeMarkdown(doc);
  assert.match(out, /^<!-- block:block-[0-9a-f]{12} -->\nHello\n$/);
  assert.equal(doc.content[0].attrs.blockId, '');
});

test('newBlockId generates unique lowercase block IDs', () => {
  const ids = new Set();
  for (let i = 0; i < 500; i++) {
    const id = newBlockId();
    assert.match(id, /^block-[0-9a-f]{12}$/);
    ids.add(id);
  }
  assert.equal(ids.size, 500);
});

test('escaping special inline characters and block lead-ins round-trips', () => {
  const paragraphs = [
    'Literal *stars*, [brackets], <tag> and \\backslash.',
    '- not a list',
    '# not a heading',
    '1. not ordered',
    '> not a quote',
    ':::video',
    '---',
    '<!-- block:block-nope -->',
  ];
  for (const text of paragraphs) {
    const doc = {
      type: 'doc',
      content: [
        {
          type: 'paragraph',
          attrs: { blockId: 'block-1' },
          content: [{ type: 'text', text }],
        },
      ],
    };
    const md = serializeMarkdown(doc);
    assert.notEqual(md.split('\n')[1], text, `line must be escaped: ${text}`);
    const parsed = parseMarkdown(md);
    assert.equal(parsed.content[0].content[0].text, text);
    assert.equal(serializeMarkdown(parsed), md);
  }
});

test('code blocks with HTML/JS and backticks round-trip with a longer fence', () => {
  const code = '<script>alert("x")</script>\nconst fence = "```";';
  const doc = {
    type: 'doc',
    content: [
      {
        type: 'codeBlock',
        attrs: { language: 'html', blockId: 'block-code' },
        content: [{ type: 'text', text: code }],
      },
    ],
  };
  const md = serializeMarkdown(doc);
  assert.match(md, /^<!-- block:block-code -->\n````html\n/);
  const parsed = parseMarkdown(md);
  assert.equal(parsed.content[0].attrs.language, 'html');
  assert.equal(parsed.content[0].content[0].text, code);
  assert.equal(serializeMarkdown(parsed), md);
});

test('lists, blockquotes and video directives keep their shape', () => {
  const src =
    '<!-- block:block-l -->\n- a **b**\n- c\n\n' +
    '<!-- block:block-o -->\n1. one\n2. two\n\n' +
    '<!-- block:block-q -->\n> first\n> second\n\n' +
    '<!-- block:block-v -->\n:::video\n/assets/asset-video123456\n:::\n';
  const doc = parseMarkdown(src);
  assert.equal(serializeMarkdown(doc), src);
  assert.equal(doc.content[0].content[0].content[0].content[1].marks[0].type, 'bold');
  assert.equal(doc.content[2].content[0].content[0].text, 'first\nsecond');
  assert.equal(doc.content[3].attrs.src, '/assets/asset-video123456');
});

test('malformed code fences and video directives throw parse errors', () => {
  assert.throws(() => parseMarkdown('```js\nconst x = 1;'), /unterminated code fence/);
  assert.throws(() => parseMarkdown(':::video\n/assets/asset-abcdef\n'), /unterminated video directive/);
  assert.throws(() => parseMarkdown(':::video\n:::\n'), /missing a source/);
  assert.throws(
    () => parseMarkdown(':::video\n/assets/asset-abcdef\n/assets/asset-ghijkl\n:::\n'),
    /exactly one source/,
  );
});

test('validateLinkUrl mirrors the Go allowlist', () => {
  const good = [
    'https://example.com',
    'http://localhost:8080/a?b=c#d',
    'mailto:a@example.com',
    '/getting-started',
    '/topics/example?x=1',
  ];
  const bad = [
    'javascript:alert(1)',
    'data:text/html,x',
    '//evil.example/x',
    'relative/path',
    'https://example.com/a b',
    '/foo/../bar',
    'vbscript:x',
    '',
  ];
  for (const value of good) assert.equal(validateLinkUrl(value), true, value);
  for (const value of bad) assert.equal(validateLinkUrl(value), false, value);
});

test('validateWikiTarget and validateAssetUrl enforce server rules', () => {
  for (const good of ['getting-started', 'topics/example', 'a_b/c-d']) {
    assert.equal(validateWikiTarget(good), true, good);
  }
  for (const bad of ['', '/leading', 'trailing/', '../etc', 'api/x', 'topics/edit', 'Upper', 'a//b']) {
    assert.equal(validateWikiTarget(bad), false, bad);
  }
  assert.equal(validateAssetUrl('/assets/asset-abcdef123456'), true);
  for (const bad of [
    '/assets/asset-123',
    '/assets/foo',
    'https://evil.example/x.png',
    '/assets/asset-abcdef123456" onerror="x',
  ]) {
    assert.equal(validateAssetUrl(bad), false, bad);
  }
});

test('validateDocument rejects unsafe URLs, duplicate IDs and unsupported shapes', () => {
  const unsafeLink = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        attrs: { blockId: 'block-1' },
        content: [
          {
            type: 'text',
            text: 'click',
            marks: [{ type: 'link', attrs: { href: 'javascript:alert(1)' } }],
          },
        ],
      },
    ],
  };
  assert.equal(validateDocument(unsafeLink), false);
  assert.ok(collectDocumentErrors(unsafeLink).some((e) => /unsafe or invalid link/.test(e)));

  const unsafeImage = {
    type: 'doc',
    content: [
      {
        type: 'image',
        attrs: { src: 'https://evil.example/x.png', alt: 'x', blockId: 'block-1' },
      },
    ],
  };
  assert.equal(validateDocument(unsafeImage), false);

  const unsafeWiki = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        attrs: { blockId: 'block-1' },
        content: [
          {
            type: 'text',
            text: '../etc',
            marks: [{ type: 'wikiLink', attrs: { target: '../etc' } }],
          },
        ],
      },
    ],
  };
  assert.equal(validateDocument(unsafeWiki), false);

  const duplicate = {
    type: 'doc',
    content: [
      { type: 'paragraph', attrs: { blockId: 'block-1' } },
      { type: 'paragraph', attrs: { blockId: 'block-1' } },
    ],
  };
  assert.equal(validateDocument(duplicate), false);

  const missingId = {
    type: 'doc',
    content: [{ type: 'paragraph', attrs: { blockId: '' } }],
  };
  assert.equal(validateDocument(missingId), false);

  const badHeading = {
    type: 'doc',
    content: [
      {
        type: 'heading',
        attrs: { level: 4, blockId: 'block-1' },
        content: [{ type: 'text', text: 'x' }],
      },
    ],
  };
  assert.equal(validateDocument(badHeading), false);

  const nestedListItem = {
    type: 'doc',
    content: [
      {
        type: 'bulletList',
        attrs: { blockId: 'block-1' },
        content: [
          {
            type: 'listItem',
            content: [
              { type: 'paragraph', content: [{ type: 'text', text: 'a' }] },
              {
                type: 'bulletList',
                content: [
                  {
                    type: 'listItem',
                    content: [{ type: 'paragraph', content: [{ type: 'text', text: 'b' }] }],
                  },
                ],
              },
            ],
          },
        ],
      },
    ],
  };
  assert.equal(validateDocument(nestedListItem), false);
});

test('serializer rejects unsupported or lossy structures instead of dropping data', () => {
  assert.throws(
    () =>
      serializeMarkdown({
        type: 'doc',
        content: [
          {
            type: 'paragraph',
            attrs: { blockId: 'block-1' },
            content: [{ type: 'hardBreak' }],
          },
        ],
      }),
    /unsupported inline node type/,
  );
  assert.throws(
    () =>
      serializeMarkdown({
        type: 'doc',
        content: [
          {
            type: 'bulletList',
            attrs: { blockId: 'block-1' },
            content: [],
          },
        ],
      }),
    /at least one item/,
  );
  assert.throws(
    () =>
      serializeMarkdown({
        type: 'doc',
        content: [
          {
            type: 'heading',
            attrs: { level: 2, blockId: 'block-1' },
            content: [{ type: 'text', text: 'line1\nline2' }],
          },
        ],
      }),
    /heading content cannot contain a newline/,
  );
  assert.throws(
    () =>
      serializeMarkdown({
        type: 'doc',
        content: [
          {
            type: 'paragraph',
            attrs: { blockId: 'block-1' },
            content: [
              {
                type: 'text',
                text: 'x',
                marks: [{ type: 'strike' }],
              },
            ],
          },
        ],
      }),
    /unsupported mark type/,
  );
});
