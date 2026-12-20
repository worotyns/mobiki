import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  classifyVideoInput,
  collectDocumentErrors,
  ensureBlockIds,
  getTopLevelBlockIds,
  isMermaidLanguage,
  isValidBlockId,
  newBlockId,
  normalizeVideoUrl,
  parseMarkdown,
  serializeMarkdown,
  validateAssetUrl,
  validateCodeLanguage,
  validateDocument,
  validateLinkUrl,
  validateVideoUrl,
  validateWikiTarget,
  videoEmbedInfo,
  videoProvider,
} from './markdown.js';

const here = path.dirname(fileURLToPath(import.meta.url));
const fixturePath = path.resolve(here, '../../internal/markdown/testdata/roundtrip.json');
const fixtures = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));

test('round-trips every shared Go fixture byte for byte with clean Markdown', () => {
  assert.ok(fixtures.length > 0);
  for (const fixture of fixtures) {
    const doc = parseMarkdown(fixture.markdown);
    assert.equal(doc.type, 'doc');
    ensureBlockIds(doc);
    assert.equal(validateDocument(doc), true, `${fixture.name} should validate`);
    const out = serializeMarkdown(doc);
    assert.equal(out.includes('<!-- block:'), false, `${fixture.name} must not emit markers`);
    assert.equal(out, fixture.markdown, fixture.name);
    const reparsed = parseMarkdown(out);
    ensureBlockIds(reparsed, getTopLevelBlockIds(doc));
    assert.equal(validateDocument(reparsed), true, `${fixture.name} reparsed should validate`);
    assert.equal(serializeMarkdown(reparsed), out, `${fixture.name} should be idempotent`);
  }
});

test('empty paragraph fixture uses the clean backslash sentinel', () => {
  const fixture = fixtures.find((f) => f.name === 'empty-paragraph');
  assert.ok(fixture);
  const doc = parseMarkdown(fixture.markdown);
  assert.equal(doc.content.length, 3);
  assert.equal(doc.content[0].type, 'paragraph');
  assert.equal(doc.content[1].type, 'paragraph');
  assert.equal(doc.content[1].content, undefined);
  assert.equal(doc.content[2].type, 'paragraph');
  assert.equal(serializeMarkdown(doc), fixture.markdown);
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

  assert.deepEqual(blocks[0].attrs, { level: 1, blockId: '' });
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

  assert.equal(blocks[2].attrs.blockId, '');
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

  assert.deepEqual(blocks[5].attrs, { language: 'go', blockId: '' });
  assert.deepEqual(blocks[5].content, [
    { type: 'text', text: 'package main\n\nfunc main() {}' },
  ]);
  assert.deepEqual(blocks[6].attrs, { blockId: '' });
  assert.deepEqual(blocks[7].attrs, {
    src: '/assets/asset-abcdef123456',
    alt: 'A diagram',
    blockId: '',
  });
  assert.deepEqual(blocks[8].attrs, {
    src: '/assets/asset-video123456',
    blockId: '',
  });
});

test('empty and whitespace content serializes to an empty string', () => {
  assert.equal(serializeMarkdown(parseMarkdown('')), '');
  assert.deepEqual(parseMarkdown(''), { type: 'doc', content: [] });
  assert.deepEqual(parseMarkdown('  \n\t\n'), { type: 'doc', content: [] });
  assert.equal(serializeMarkdown({ type: 'doc', content: [] }), '');
});

test('accepts markerless Markdown, assigns stable IDs and stays clean', () => {
  const src = '# Title\n\nA paragraph with [[other-page]] and [x](/other-page).\n\n- a\n- b\n';
  const doc = parseMarkdown(src);
  assert.equal(doc.content.length, 3);
  assert.equal(doc.content[0].type, 'heading');
  assert.equal(doc.content[0].attrs.blockId, '');
  assert.deepEqual(
    doc.content.map((b) => b.attrs.blockId),
    ['', '', ''],
  );
  assert.deepEqual(getTopLevelBlockIds(doc), ['', '', '']);
  ensureBlockIds(doc);
  const firstIds = doc.content.map((b) => b.attrs.blockId);
  for (const id of firstIds) {
    assert.equal(isValidBlockId(id), true);
    assert.match(id, /^block-[0-9a-f]{12}$/);
  }
  assert.equal(new Set(firstIds).size, 3);
  assert.deepEqual(getTopLevelBlockIds(doc), firstIds);

  ensureBlockIds(doc);
  assert.deepEqual(
    doc.content.map((b) => b.attrs.blockId),
    firstIds,
  );

  const serialized = serializeMarkdown(doc);
  assert.equal(serialized, src);
  assert.equal(serialized.includes('<!-- block:'), false);
  assert.equal(serializeMarkdown(parseMarkdown(serialized)), serialized);
});

test('ensureBlockIds assigns preferred IDs in order when they safely match', () => {
  const src = '# Title\n\nParagraph.\n\n- a\n- b\n';
  const doc = parseMarkdown(src);
  const preferred = ['block-h', 'block-p', 'block-l'];
  assert.equal(ensureBlockIds(doc, preferred), doc);
  assert.deepEqual(getTopLevelBlockIds(doc), preferred);
  assert.equal(validateDocument(doc), true);

  // Calling again with the same or other preferred IDs keeps existing IDs.
  ensureBlockIds(doc, ['block-other-1', 'block-other-2', 'block-other-3']);
  assert.deepEqual(getTopLevelBlockIds(doc), preferred);
});

test('ensureBlockIds keeps legacy IDs and only fills missing blocks', () => {
  const doc = parseMarkdown(
    '<!-- block:block-legacy -->\n# Title\n\nBody\n\nTrailing\n',
  );
  assert.deepEqual(getTopLevelBlockIds(doc), ['block-legacy', '', '']);
  ensureBlockIds(doc, ['block-preferred-h', 'block-p1', 'block-p2']);
  const ids = getTopLevelBlockIds(doc);
  assert.equal(ids[0], 'block-legacy');
  assert.equal(ids[1], 'block-p1');
  assert.equal(ids[2], 'block-p2');
  assert.equal(validateDocument(doc), true);
});

test('ensureBlockIds repairs invalid preferred IDs, duplicates and gaps', () => {
  const doc = parseMarkdown('One\n\nTwo\n\nThree\n');
  ensureBlockIds(doc, ['block-first', 'block-first', 'bad id', 'extra-id']);
  const ids = getTopLevelBlockIds(doc);
  // Preferred count differs from block count: all missing blocks are generated.
  for (const id of ids) {
    assert.equal(isValidBlockId(id), true);
    assert.match(id, /^block-[0-9a-f]{12}$/);
  }
  assert.equal(new Set(ids).size, 3);
  assert.equal(ids.includes('block-first'), false);
  assert.equal(validateDocument(doc), true);

  const dupDoc = parseMarkdown('One\n\nTwo\n\nThree\n');
  ensureBlockIds(dupDoc, ['block-a', 'block-a', 'not-valid']);
  const dupIds = getTopLevelBlockIds(dupDoc);
  assert.equal(dupIds[0], 'block-a');
  assert.equal(isValidBlockId(dupIds[1]), true);
  assert.notEqual(dupIds[1], 'block-a');
  assert.equal(isValidBlockId(dupIds[2]), true);
  assert.equal(new Set(dupIds).size, 3);
  assert.equal(validateDocument(dupDoc), true);
});

test('ensureBlockIds matches typed preferred entries safely when counts differ', () => {
  const doc = parseMarkdown('Paragraph one\n\n# Heading\n\nParagraph two\n');
  ensureBlockIds(doc, [
    { id: 'block-p1', type: 'paragraph' },
    { id: 'block-p2', type: 'paragraph' },
  ]);
  const ids = getTopLevelBlockIds(doc);
  assert.equal(ids[0], 'block-p1');
  assert.equal(isValidBlockId(ids[1]), true);
  assert.match(ids[1], /^block-[0-9a-f]{12}$/);
  assert.equal(ids[2], 'block-p2');
  assert.equal(validateDocument(doc), true);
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

test('serializer emits clean Markdown without markers and never mutates input', () => {
  const doc = parseMarkdown('Hello');
  assert.equal(doc.content[0].attrs.blockId, '');
  const out = serializeMarkdown(doc);
  assert.equal(out, 'Hello\n');
  assert.equal(out.includes('<!-- block:'), false);
  assert.equal(doc.content[0].attrs.blockId, '');
});

test('serializer never emits block markers for any supported block type', () => {
  const doc = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        attrs: { blockId: 'block-p' },
        content: [{ type: 'text', text: 'text' }],
      },
      {
        type: 'heading',
        attrs: { level: 2, blockId: 'block-h' },
        content: [{ type: 'text', text: 'Heading' }],
      },
      {
        type: 'bulletList',
        attrs: { blockId: 'block-bl' },
        content: [
          {
            type: 'listItem',
            content: [
              { type: 'paragraph', content: [{ type: 'text', text: 'a' }] },
            ],
          },
        ],
      },
      {
        type: 'orderedList',
        attrs: { blockId: 'block-ol' },
        content: [
          {
            type: 'listItem',
            content: [
              { type: 'paragraph', content: [{ type: 'text', text: 'b' }] },
            ],
          },
        ],
      },
      {
        type: 'blockquote',
        attrs: { blockId: 'block-bq' },
        content: [
          {
            type: 'paragraph',
            content: [{ type: 'text', text: 'quote' }],
          },
        ],
      },
      {
        type: 'codeBlock',
        attrs: { language: 'js', blockId: 'block-cb' },
        content: [{ type: 'text', text: 'const x = 1;' }],
      },
      { type: 'horizontalRule', attrs: { blockId: 'block-hr' } },
      {
        type: 'image',
        attrs: { src: '/assets/asset-abcdef123456', alt: 'x', blockId: 'block-im' },
      },
      {
        type: 'video',
        attrs: { src: '/assets/asset-video123456', blockId: 'block-vd' },
      },
    ],
  };
  const out = serializeMarkdown(doc);
  assert.equal(out.includes('<!-- block:'), false);
  assert.equal(out.includes('<!--'), false);
  const parsed = parseMarkdown(out);
  ensureBlockIds(parsed, getTopLevelBlockIds(doc));
  assert.equal(serializeMarkdown(parsed), out);
  assert.equal(validateDocument(parsed), true);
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
    assert.notEqual(md.split('\n')[0], text, `line must be escaped: ${text}`);
    assert.equal(md.startsWith('<!-- block:'), false);
    const parsed = parseMarkdown(md);
    assert.equal(parsed.content[0].content[0].text, text);
    assert.equal(serializeMarkdown(parsed), md);
  }
});

test('empty paragraph sentinel and literal backslash stay distinct', () => {
  const emptyDoc = {
    type: 'doc',
    content: [{ type: 'paragraph', attrs: { blockId: 'block-empty' } }],
  };
  const emptyMd = serializeMarkdown(emptyDoc);
  assert.equal(emptyMd, '\\\n');
  const parsedEmpty = parseMarkdown(emptyMd);
  assert.equal(parsedEmpty.content.length, 1);
  assert.equal(parsedEmpty.content[0].type, 'paragraph');
  assert.equal(parsedEmpty.content[0].content, undefined);
  assert.equal(serializeMarkdown(parsedEmpty), emptyMd);

  const backslashDoc = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        attrs: { blockId: 'block-slash' },
        content: [{ type: 'text', text: '\\' }],
      },
    ],
  };
  const backslashMd = serializeMarkdown(backslashDoc);
  assert.notEqual(backslashMd, emptyMd);
  const parsedSlash = parseMarkdown(backslashMd);
  assert.equal(parsedSlash.content[0].content[0].text, '\\');
  assert.equal(serializeMarkdown(parsedSlash), backslashMd);
});

test('block IDs stay stable across edits, splits, undo and redo', () => {
  const doc = parseMarkdown('# Title\n\nBody\n');
  ensureBlockIds(doc, ['block-title', 'block-body']);

  // Editing text content keeps the same IDs.
  const edited = JSON.parse(JSON.stringify(doc));
  edited.content[1].content[0].text = 'Changed body';
  ensureBlockIds(edited);
  assert.deepEqual(getTopLevelBlockIds(edited), ['block-title', 'block-body']);

  // Splitting a block adds a new block that gets a fresh unique ID while the
  // original block keeps its ID.
  const split = JSON.parse(JSON.stringify(edited));
  split.content.splice(2, 0, {
    type: 'paragraph',
    attrs: { blockId: null },
    content: [{ type: 'text', text: 'New block' }],
  });
  ensureBlockIds(split);
  const splitIds = getTopLevelBlockIds(split);
  assert.equal(splitIds[0], 'block-title');
  assert.equal(splitIds[1], 'block-body');
  assert.equal(isValidBlockId(splitIds[2]), true);
  assert.equal(splitIds.includes('block-title'), true);
  assert.equal(splitIds.includes('block-body'), true);
  assert.equal(new Set(splitIds).size, 3);

  // Undo restores the previous snapshot; redo restores the split doc without
  // losing IDs.
  const undone = JSON.parse(JSON.stringify(doc));
  ensureBlockIds(undone);
  assert.deepEqual(getTopLevelBlockIds(undone), ['block-title', 'block-body']);
  const redone = JSON.parse(JSON.stringify(split));
  ensureBlockIds(redone);
  assert.deepEqual(getTopLevelBlockIds(redone), splitIds);
});

test('duplicate IDs created by editing are repaired without touching others', () => {
  const doc = parseMarkdown('One\n\nTwo\n\nThree\n');
  ensureBlockIds(doc, ['block-one', 'block-two', 'block-three']);
  const duplicated = JSON.parse(JSON.stringify(doc));
  duplicated.content[1].attrs.blockId = 'block-one';
  ensureBlockIds(duplicated);
  const ids = getTopLevelBlockIds(duplicated);
  assert.equal(ids[0], 'block-one');
  assert.equal(isValidBlockId(ids[1]), true);
  assert.notEqual(ids[1], 'block-one');
  assert.equal(ids[2], 'block-three');
  assert.equal(new Set(ids).size, 3);
  assert.equal(validateDocument(duplicated), true);
});

test('legacy marker Markdown imports IDs and publishes clean Markdown', () => {
  const legacy =
    '<!-- block:block-001 -->\n# Title\n\n' +
    '<!-- block:block-002 -->\nBody **text**\n\n' +
    '<!-- block:block-003 -->\n';
  const doc = parseMarkdown(legacy);
  assert.deepEqual(getTopLevelBlockIds(doc), ['block-001', 'block-002', 'block-003']);
  assert.equal(doc.content.length, 3);
  assert.equal(doc.content[2].type, 'paragraph');
  assert.equal(doc.content[2].content, undefined);
  ensureBlockIds(doc);
  assert.deepEqual(getTopLevelBlockIds(doc), ['block-001', 'block-002', 'block-003']);
  assert.equal(validateDocument(doc), true);
  const clean = serializeMarkdown(doc);
  assert.equal(clean, '# Title\n\nBody **text**\n\n\\\n');
  assert.equal(clean.includes('<!--'), false);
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
  assert.match(md, /^````html\n/);
  assert.equal(md.includes('<!-- block:'), false);
  const parsed = parseMarkdown(md);
  assert.equal(parsed.content[0].attrs.language, 'html');
  assert.equal(parsed.content[0].attrs.blockId, '');
  assert.equal(parsed.content[0].content[0].text, code);
  assert.equal(serializeMarkdown(parsed), md);
});

test('mermaid code blocks round-trip with language, block ID and validation', () => {
  const src =
    '```mermaid\ngraph TD\n  A[Start] --> B{Decide}\n  B -->|Yes| C[OK]\n```\n\n' +
    '```go\nfmt.Println("hi")\n```\n';
  const doc = parseMarkdown(src);
  assert.deepEqual(doc.content.map((b) => b.type), ['codeBlock', 'codeBlock']);
  assert.equal(doc.content[0].attrs.language, 'mermaid');
  assert.equal(doc.content[0].content[0].text, 'graph TD\n  A[Start] --> B{Decide}\n  B -->|Yes| C[OK]');
  ensureBlockIds(doc, ['block-mermaid', 'block-go']);
  assert.deepEqual(getTopLevelBlockIds(doc), ['block-mermaid', 'block-go']);
  assert.equal(validateDocument(doc), true);
  assert.equal(serializeMarkdown(doc), src);

  const reparsed = parseMarkdown(serializeMarkdown(doc));
  ensureBlockIds(reparsed, getTopLevelBlockIds(doc));
  assert.deepEqual(getTopLevelBlockIds(reparsed), ['block-mermaid', 'block-go']);
  assert.equal(reparsed.content[0].attrs.language, 'mermaid');
  assert.equal(serializeMarkdown(reparsed), src);
  assert.equal(validateDocument(reparsed), true);

  // Language matching is case-insensitive, stored spelling preserved.
  const upper = parseMarkdown('```Mermaid\ngraph TD\n  A-->B\n```\n');
  assert.equal(upper.content[0].attrs.language, 'Mermaid');
  assert.equal(isMermaidLanguage(upper.content[0].attrs.language), true);
  assert.equal(serializeMarkdown(upper), '```Mermaid\ngraph TD\n  A-->B\n```\n');

  assert.equal(validateCodeLanguage('mermaid'), true);
  assert.equal(validateCodeLanguage('go'), true);
  assert.equal(validateCodeLanguage(''), true);
  assert.equal(validateCodeLanguage('bad lang'), false);
  assert.equal(validateCodeLanguage('x'.repeat(33)), false);
  assert.equal(isMermaidLanguage('MERMAID'), true);
  assert.equal(isMermaidLanguage('mermaidx'), false);
});

test('lists, blockquotes and video directives keep their shape', () => {
  const src =
    '<!-- block:block-l -->\n- a **b**\n- c\n\n' +
    '<!-- block:block-o -->\n1. one\n2. two\n\n' +
    '<!-- block:block-q -->\n> first\n> second\n\n' +
    '<!-- block:block-v -->\n:::video\n/assets/asset-video123456\n:::\n';
  const doc = parseMarkdown(src);
  assert.deepEqual(getTopLevelBlockIds(doc), [
    'block-l',
    'block-o',
    'block-q',
    'block-v',
  ]);
  assert.equal(
    serializeMarkdown(doc),
    '- a **b**\n- c\n\n1. one\n2. two\n\n> first\n> second\n\n' +
      ':::video\n/assets/asset-video123456\n:::\n',
  );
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
  assert.throws(
    () => parseMarkdown(':::video\nhttps://www.youtube.com/watch?v=dQw4w9WgXcQ\n:::\n'),
    /invalid video source/,
  );
});

test('video embed URLs validate only canonical YouTube-nocookie and Vimeo forms', () => {
  const valid = [
    ['https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ', 'youtube'],
    ['https://www.youtube-nocookie.com/embed/abc_-9Z', 'youtube'],
    ['https://player.vimeo.com/video/123456', 'vimeo'],
    ['https://player.vimeo.com/video/76979871', 'vimeo'],
    ['/assets/asset-video123456', 'asset'],
  ];
  for (const [src, provider] of valid) {
    assert.equal(validateVideoUrl(src), true, src);
    assert.equal(videoProvider(src), provider, src);
    assert.equal(validateDocument({
      type: 'doc',
      content: [{ type: 'video', attrs: { src, blockId: 'block-v' } }],
    }), true, src);
  }
  assert.deepEqual(videoEmbedInfo('https://player.vimeo.com/video/76979871'), {
    provider: 'vimeo',
    id: '76979871',
    src: 'https://player.vimeo.com/video/76979871',
    title: 'Vimeo video',
  });

  const invalid = [
    '',
    'javascript:alert(1)',
    'data:text/html,<script>alert(1)</script>',
    'http://www.youtube-nocookie.com/embed/dQw4w9WgXcQ',
    'http://player.vimeo.com/video/76979871',
    'https://www.youtube.com/embed/dQw4w9WgXcQ',
    'https://www.youtube.com/watch?v=dQw4w9WgXcQ',
    'https://youtu.be/dQw4w9WgXcQ',
    'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?autoplay=1',
    'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ#frag',
    'https://user:pass@www.youtube-nocookie.com/embed/dQw4w9WgXcQ',
    'https://user@player.vimeo.com/video/76979871',
    'https://www.youtube-nocookie.com:443/embed/dQw4w9WgXcQ',
    'https://evil.example/embed/dQw4w9WgXcQ',
    'https://www.youtube-nocookie.com.evil.example/embed/dQw4w9WgXcQ',
    'https://www.youtube-nocookie.com/embed/abcde',
    `https://www.youtube-nocookie.com/embed/${'A'.repeat(65)}`,
    'https://player.vimeo.com/video/12345',
    'https://player.vimeo.com/video/1234567890123456',
    'https://player.vimeo.com/video/76979871/extra',
    'https://player.vimeo.com/video/76979871" srcdoc="<script>alert(1)</script>',
    'https://player.vimeo.com/video/76979871\n',
    '/assets/asset-abc',
    '/assets/asset-abcdef123456" onerror="x',
    '/assets/asset-abcdef123456\n',
    'https://vimeo.com/76979871',
  ];
  for (const src of invalid) {
    assert.equal(validateVideoUrl(src), false, src);
    assert.equal(videoEmbedInfo(src), null, src);
    assert.equal(
      validateDocument({
        type: 'doc',
        content: [{ type: 'video', attrs: { src, blockId: 'block-v' } }],
      }),
      false,
      src,
    );
  }
});

test('normalizes YouTube and Vimeo input URLs to canonical embed URLs', () => {
  const youtube = 'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ';
  const vimeo = 'https://player.vimeo.com/video/76979871';
  const youtubeInputs = [
    'https://www.youtube.com/watch?v=dQw4w9WgXcQ',
    'https://youtube.com/watch?v=dQw4w9WgXcQ&list=PL123',
    'http://m.youtube.com/watch?v=dQw4w9WgXcQ',
    'https://music.youtube.com/watch?v=dQw4w9WgXcQ',
    'https://youtu.be/dQw4w9WgXcQ',
    'https://youtu.be/dQw4w9WgXcQ?si=abc',
    'https://www.youtube.com/shorts/dQw4w9WgXcQ',
    'https://www.youtube.com/embed/dQw4w9WgXcQ',
    'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ',
  ];
  for (const input of youtubeInputs) {
    assert.equal(normalizeVideoUrl(input), youtube, input);
    assert.deepEqual(classifyVideoInput(input), {
      kind: 'video',
      provider: 'youtube',
      src: youtube,
    });
  }
  const vimeoInputs = [
    'https://vimeo.com/76979871',
    'https://www.vimeo.com/76979871',
    'https://player.vimeo.com/video/76979871',
    'http://vimeo.com/76979871?share=copy',
  ];
  for (const input of vimeoInputs) {
    assert.equal(normalizeVideoUrl(input), vimeo, input);
    assert.deepEqual(classifyVideoInput(input), {
      kind: 'video',
      provider: 'vimeo',
      src: vimeo,
    });
  }
  for (const input of [
    'javascript:alert(1)',
    'data:text/html,<script>alert(1)</script>',
    'https://www.youtube.com/watch?v=short',
    'https://evil.example/watch?v=dQw4w9WgXcQ',
    'https://user:pass@youtube.com/watch?v=dQw4w9WgXcQ',
    'https://youtube.com:8443/watch?v=dQw4w9WgXcQ',
    'https://youtube.com:443/watch?v=dQw4w9WgXcQ',
    'https://vimeo.com/channels/staffpicks/76979871',
  ]) {
    assert.equal(normalizeVideoUrl(input), null, input);
  }
});

test('classifies video prompt input into video, external link, invalid or empty', () => {
  assert.deepEqual(classifyVideoInput(''), { kind: 'empty' });
  assert.deepEqual(classifyVideoInput('   '), { kind: 'empty' });
  assert.deepEqual(classifyVideoInput(null), { kind: 'empty' });
  assert.deepEqual(classifyVideoInput('https://example.com/docs?a=1'), {
    kind: 'link',
    href: 'https://example.com/docs?a=1',
  });
  assert.deepEqual(classifyVideoInput('http://example.org/video'), {
    kind: 'link',
    href: 'http://example.org/video',
  });
  for (const bad of [
    'javascript:alert(1)',
    'data:text/html,x',
    '//evil.example/x',
    '/relative/path',
    'mailto:a@example.com',
    'https://example.com/a b',
    'not a url',
  ]) {
    assert.deepEqual(classifyVideoInput(bad), { kind: 'invalid' }, bad);
  }
});

test('video directive round-trips canonical embed URLs with stable block IDs', () => {
  const src = ':::video\nhttps://www.youtube-nocookie.com/embed/dQw4w9WgXcQ\n:::\n\n' +
    ':::video\nhttps://player.vimeo.com/video/76979871\n:::\n\n' +
    ':::video\n/assets/asset-video123456\n:::\n';
  const doc = parseMarkdown(src);
  assert.deepEqual(doc.content.map((b) => b.type), ['video', 'video', 'video']);
  assert.deepEqual(doc.content.map((b) => b.attrs.src), [
    'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ',
    'https://player.vimeo.com/video/76979871',
    '/assets/asset-video123456',
  ]);
  ensureBlockIds(doc, ['block-yt', 'block-vimeo', 'block-local']);
  assert.deepEqual(getTopLevelBlockIds(doc), ['block-yt', 'block-vimeo', 'block-local']);
  assert.equal(validateDocument(doc), true);
  assert.equal(serializeMarkdown(doc), src);

  const reparsed = parseMarkdown(serializeMarkdown(doc));
  ensureBlockIds(reparsed, getTopLevelBlockIds(doc));
  assert.deepEqual(getTopLevelBlockIds(reparsed), ['block-yt', 'block-vimeo', 'block-local']);
  assert.equal(serializeMarkdown(reparsed), src);
  assert.equal(validateDocument(reparsed), true);
  assert.throws(
    () => serializeMarkdown({
      type: 'doc',
      content: [{ type: 'video', attrs: { src: 'https://www.youtube.com/watch?v=dQw4w9WgXcQ', blockId: 'block-v' } }],
    }),
    /invalid video source/,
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
  for (const bad of ['', '/leading', 'trailing/', '../etc', 'api/x', 'topics/edit', 'Upper', 'a//b', 'index', 'index/foo', 'create', 'create/foo', 'new']) {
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
