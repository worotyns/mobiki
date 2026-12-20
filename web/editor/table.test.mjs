import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { getSchema } from '@tiptap/core';

import { createEditorExtensions } from './schema.js';
import {
  collectDocumentErrors,
  ensureBlockIds,
  parseMarkdown,
  serializeMarkdown,
  validateDocument,
} from './markdown.js';

const here = path.dirname(fileURLToPath(import.meta.url));
const fixturePath = path.resolve(here, '../../internal/markdown/testdata/roundtrip.json');
const fixtures = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));

test('table fixture round-trips byte for byte and validates', () => {
  const fixture = fixtures.find((entry) => entry.name === 'table');
  assert.ok(fixture, 'table fixture must exist');
  const doc = parseMarkdown(fixture.markdown);
  assert.equal(doc.content.length, 1);
  assert.equal(doc.content[0].type, 'table');
  ensureBlockIds(doc);
  assert.equal(validateDocument(doc), true, collectDocumentErrors(doc).join('\n'));
  assert.equal(serializeMarkdown(doc), fixture.markdown);
  const reparsed = parseMarkdown(serializeMarkdown(doc));
  assert.equal(serializeMarkdown(reparsed), fixture.markdown);
});

test('parseMarkdown builds Tiptap table rows, cells, inline content and alignments', () => {
  const src =
    '| Name | Count | Note |\n' +
    '| :--- | ---: | :---: |\n' +
    '| **Alpha** | 10 | a \\| b |\n' +
    '| [[warunki]] | | [site](https://example.com) |\n' +
    '| missing |\n';
  const doc = parseMarkdown(src);
  const table = doc.content[0];
  assert.equal(table.type, 'table');
  assert.equal(table.attrs.blockId, '');
  assert.equal(table.content.length, 4);
  const header = table.content[0];
  assert.equal(header.type, 'tableRow');
  assert.deepEqual(
    header.content.map((cell) => cell.type),
    ['tableHeader', 'tableHeader', 'tableHeader'],
  );
  assert.deepEqual(
    header.content.map((cell) => cell.attrs.align),
    ['left', 'right', 'center'],
  );
  assert.deepEqual(header.content[0].content[0].content[0], {
    type: 'text',
    text: 'Name',
  });
  const row1 = table.content[1];
  assert.deepEqual(row1.content.map((cell) => cell.type), ['tableCell', 'tableCell', 'tableCell']);
  assert.equal(serializeMarkdown({ type: 'doc', content: [table] }).includes('| a \\| b |'), true);
  const wikiCell = table.content[2].content[0];
  assert.equal(wikiCell.content[0].content[0].marks[0].type, 'wikiLink');
  const missingCells = table.content[3].content;
  assert.equal(missingCells.length, 3);
  assert.equal(missingCells[1].content[0].content, undefined);
  assert.equal(missingCells[2].content[0].content, undefined);
  ensureBlockIds(doc);
  assert.equal(validateDocument(doc), true, collectDocumentErrors(doc).join('\n'));
});

test('table parsing matches Go canonicalization: padding, truncation, escaped pipes', () => {
  const src =
    '| A | B |\n' +
    '| --- | --- |\n' +
    '| 1 | 2 | 3 |\n' +
    '| only |\n';
  const doc = parseMarkdown(src);
  const table = doc.content[0];
  assert.equal(table.content[0].content.length, 2);
  assert.equal(table.content[1].content.length, 2);
  assert.equal(table.content[2].content.length, 2);
  assert.equal(serializeMarkdown(doc), '| A | B |\n| --- | --- |\n| 1 | 2 |\n| only |  |\n');
  ensureBlockIds(doc);
  assert.equal(validateDocument(doc), true, collectDocumentErrors(doc).join('\n'));

  const paragraph = parseMarkdown('a | b\n\nnext\n');
  assert.deepEqual(paragraph.content.map((b) => b.type), ['paragraph', 'paragraph']);
  const fenced = parseMarkdown('```\n| A | B |\n| --- | --- |\n```\n');
  assert.equal(fenced.content[0].type, 'codeBlock');
});

test('paragraph that looks like a table is escaped and stays a paragraph', () => {
  const doc = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        attrs: { blockId: 'block-p' },
        content: [{ type: 'text', text: 'A | B\n--- | ---' }],
      },
    ],
  };
  const out = serializeMarkdown(doc);
  assert.match(out, /^A \\\| B\n/);
  const reparsed = parseMarkdown(out);
  assert.equal(reparsed.content.length, 1);
  assert.equal(reparsed.content[0].type, 'paragraph');
});

test('table validation rejects invalid shape, merged cells and unsafe links', () => {
  const cell = (type, attrs = {}, text = 'x') => ({
    type,
    attrs,
    content: [{ type: 'paragraph', content: [{ type: 'text', text }] }],
  });
  const valid = {
    type: 'doc',
    content: [
      {
        type: 'table',
        attrs: { blockId: 'block-t' },
        content: [
          { type: 'tableRow', content: [cell('tableHeader', { align: 'left' }, 'A')] },
          { type: 'tableRow', content: [cell('tableCell', { align: 'left' }, '1')] },
        ],
      },
    ],
  };
  assert.equal(validateDocument(valid), true, collectDocumentErrors(valid).join('\n'));

  const invalidDocs = [
    // Empty table.
    { type: 'doc', content: [{ type: 'table', attrs: { blockId: 'block-t' }, content: [] }] },
    // Ragged rows.
    {
      type: 'doc',
      content: [
        {
          type: 'table',
          attrs: { blockId: 'block-t' },
          content: [
            { type: 'tableRow', content: [cell('tableHeader'), cell('tableHeader')] },
            { type: 'tableRow', content: [cell('tableCell')] },
          ],
        },
      ],
    },
    // Merged cell.
    {
      type: 'doc',
      content: [
        {
          type: 'table',
          attrs: { blockId: 'block-t' },
          content: [{ type: 'tableRow', content: [cell('tableHeader', { colspan: 2 })] }],
        },
      ],
    },
    // Cell with two paragraphs.
    {
      type: 'doc',
      content: [
        {
          type: 'table',
          attrs: { blockId: 'block-t' },
          content: [
            {
              type: 'tableRow',
              content: [
                {
                  type: 'tableCell',
                  attrs: {},
                  content: [{ type: 'paragraph' }, { type: 'paragraph' }],
                },
              ],
            },
          ],
        },
      ],
    },
    // Unsafe link mark inside a cell.
    {
      type: 'doc',
      content: [
        {
          type: 'table',
          attrs: { blockId: 'block-t' },
          content: [
            {
              type: 'tableRow',
              content: [
                {
                  type: 'tableHeader',
                  attrs: {},
                  content: [
                    {
                      type: 'paragraph',
                      content: [
                        {
                          type: 'text',
                          text: 'bad',
                          marks: [{ type: 'link', attrs: { href: 'javascript:alert(1)' } }],
                        },
                      ],
                    },
                  ],
                },
              ],
            },
          ],
        },
      ],
    },
  ];
  for (const doc of invalidDocs) {
    const errors = collectDocumentErrors(doc);
    assert.ok(errors.length > 0, `expected validation error for ${JSON.stringify(doc)}`);
  }
  assert.throws(() => serializeMarkdown(invalidDocs[0]));
  assert.throws(() => serializeMarkdown(invalidDocs[1]));
  assert.throws(() => serializeMarkdown(invalidDocs[2]));
  assert.throws(() => serializeMarkdown(invalidDocs[3]));
});

test('editor schema exposes table nodes and Tiptap table commands', () => {
  const schema = getSchema(createEditorExtensions());
  for (const name of ['table', 'tableRow', 'tableCell', 'tableHeader']) {
    assert.ok(schema.nodes[name], `missing schema node ${name}`);
  }
  const table = schema.nodes.table.create(null, [
    schema.nodes.tableRow.create(null, [
      schema.nodes.tableHeader.create(null, [
        schema.nodes.paragraph.create(null, schema.text('A')),
      ]),
      schema.nodes.tableHeader.create(null, [schema.nodes.paragraph.create()]),
    ]),
    schema.nodes.tableRow.create(null, [
      schema.nodes.tableCell.create(null, [
        schema.nodes.paragraph.create(null, schema.text('1')),
      ]),
      schema.nodes.tableCell.create(null, [schema.nodes.paragraph.create()]),
    ]),
  ]);
  assert.equal(table.type.name, 'table');
  const json = { type: 'doc', content: [{ ...table.toJSON(), attrs: { blockId: 'block-t' } }] };
  assert.equal(validateDocument(json), true, collectDocumentErrors(json).join('\n'));
  assert.equal(serializeMarkdown(json), '| A |  |\n| --- | --- |\n| 1 |  |\n');
});
