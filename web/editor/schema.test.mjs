import test from 'node:test';
import assert from 'node:assert/strict';

import { getSchema } from '@tiptap/core';

import { createEditorExtensions } from './schema.js';
import { parseMarkdown, serializeMarkdown } from './markdown.js';

const schema = getSchema(createEditorExtensions());

function renderLinkMark(attrs) {
  const mark = schema.marks.link.create(attrs);
  return schema.marks.link.spec.toDOM(mark);
}

function renderWikiLinkMark(attrs) {
  const mark = schema.marks.wikiLink.create(attrs);
  return schema.marks.wikiLink.spec.toDOM(mark);
}

test('link renderHTML marks only http/https links as external-link', () => {
  for (const href of ['https://example.com/a?b=1', 'http://example.org', 'HTTPS://Example.com']) {
    const [tag, attrs, content] = renderLinkMark({ href });
    assert.equal(tag, 'a', href);
    assert.equal(attrs.href, href);
    assert.equal(attrs.rel, 'noopener noreferrer', href);
    assert.equal(attrs.class, 'external-link', href);
    assert.equal(content, 0);
  }
});

test('link renderHTML leaves internal and mailto links unclassed', () => {
  for (const href of ['/getting-started', '/topics/example?x=1', 'mailto:a@example.com']) {
    const [tag, attrs] = renderLinkMark({ href });
    assert.equal(tag, 'a', href);
    assert.equal(attrs.href, href);
    assert.equal(attrs.rel, 'noopener noreferrer', href);
    assert.equal(Object.hasOwn(attrs, 'class'), false, href);
  }
});

test('link renderHTML still renders unsafe URLs as non-link spans', () => {
  for (const href of ['javascript:alert(1)', 'data:text/html,x', '//evil.example/x']) {
    const [tag, attrs] = renderLinkMark({ href });
    assert.equal(tag, 'span', href);
    assert.equal(attrs['data-invalid-link'], 'true', href);
    assert.equal(Object.hasOwn(attrs, 'href'), false, href);
  }
});

test('wiki links never get the external-link class', () => {
  const [tag, attrs] = renderWikiLinkMark({ target: 'getting-started' });
  assert.equal(tag, 'a');
  assert.equal(attrs.href, '/getting-started');
  assert.equal(Object.hasOwn(attrs, 'class'), false);
});

test('presentation class stays out of parsed JSON and Markdown serialization', () => {
  const src =
    'See [external](https://example.com/docs), [local](/getting-started) and [mail](mailto:a@example.com).\n';
  const doc = parseMarkdown(src);
  const links = doc.content[0].content
    .filter((node) => node.marks && node.marks.some((mark) => mark.type === 'link'))
    .map((node) => node.marks.find((mark) => mark.type === 'link'));
  assert.deepEqual(
    links.map((mark) => mark.attrs),
    [
      { href: 'https://example.com/docs' },
      { href: '/getting-started' },
      { href: 'mailto:a@example.com' },
    ],
  );
  assert.equal(serializeMarkdown(doc), src);
  assert.equal(serializeMarkdown(doc).includes('external-link'), false);
});
