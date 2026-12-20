import test from 'node:test';
import assert from 'node:assert/strict';

import { getSchema } from '@tiptap/core';
import { EditorState, TextSelection } from '@tiptap/pm/state';

import { createEditorExtensions } from './schema.js';
import { planVideoInsertion, VIDEO_URL_ERROR } from './editor-logic.js';
import {
  VIDEO_EMBED_SANDBOX,
  ensureBlockIds,
  getTopLevelBlockIds,
  parseMarkdown,
  serializeMarkdown,
  validateDocument,
} from './markdown.js';

const extensions = createEditorExtensions();
const schema = getSchema(extensions);
const blockIdExtension = extensions.find((extension) => extension.name === 'blockId');
const blockIdPlugins = blockIdExtension.config.addProseMirrorPlugins.call(blockIdExtension);

const youtube = 'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ';
const vimeo = 'https://player.vimeo.com/video/76979871';

function renderVideo(attrs) {
  const node = schema.nodes.video.create(attrs);
  return schema.nodes.video.spec.toDOM(node);
}

function iframeRule() {
  return schema.nodes.video.spec.parseDOM.find((rule) => rule.tag === 'iframe[src]');
}

function videoRule() {
  return schema.nodes.video.spec.parseDOM.find((rule) => rule.tag === 'video[src]');
}

test('planVideoInsertion builds video nodes, external links, errors and no-ops', () => {
  const yt = planVideoInsertion('https://youtu.be/dQw4w9WgXcQ');
  assert.deepEqual(yt, {
    kind: 'video',
    provider: 'youtube',
    content: { type: 'video', attrs: { src: youtube } },
  });
  const vm = planVideoInsertion('https://vimeo.com/76979871');
  assert.deepEqual(vm, {
    kind: 'video',
    provider: 'vimeo',
    content: { type: 'video', attrs: { src: vimeo } },
  });
  assert.deepEqual(planVideoInsertion('https://example.com/docs'), {
    kind: 'link',
    content: {
      type: 'text',
      text: 'https://example.com/docs',
      marks: [{ type: 'link', attrs: { href: 'https://example.com/docs' } }],
    },
  });
  assert.deepEqual(planVideoInsertion('javascript:alert(1)'), {
    kind: 'error',
    error: VIDEO_URL_ERROR,
  });
  assert.deepEqual(planVideoInsertion(''), { kind: 'noop' });
  assert.deepEqual(planVideoInsertion('   '), { kind: 'noop' });
});

test('video node renders safe local video and canonical embed iframes', () => {
  const [videoTag, videoAttrs] = renderVideo({
    src: '/assets/asset-video123456',
    blockId: 'block-local',
  });
  assert.equal(videoTag, 'video');
  assert.equal(videoAttrs.src, '/assets/asset-video123456');
  assert.equal(videoAttrs.controls, '');
  assert.equal(videoAttrs.preload, 'metadata');
  assert.equal(videoAttrs['data-block-id'], 'block-local');

  const [iframeTag, iframeAttrs] = renderVideo({ src: youtube, blockId: 'block-yt' });
  assert.equal(iframeTag, 'iframe');
  assert.equal(iframeAttrs.src, youtube);
  assert.equal(iframeAttrs.title, 'YouTube video');
  assert.equal(iframeAttrs.loading, 'lazy');
  assert.equal(iframeAttrs.referrerpolicy, 'strict-origin-when-cross-origin');
  assert.equal(iframeAttrs.sandbox, VIDEO_EMBED_SANDBOX);
  assert.equal(iframeAttrs.allowfullscreen, '');
  assert.equal(iframeAttrs['data-provider'], 'youtube');
  assert.equal(iframeAttrs['data-block-id'], 'block-yt');
  assert.equal(iframeAttrs.sandbox.includes('allow-top-navigation'), false);

  const [vimeoTag, vimeoAttrs] = renderVideo({ src: vimeo });
  assert.equal(vimeoTag, 'iframe');
  assert.equal(vimeoAttrs.title, 'Vimeo video');
  assert.equal(vimeoAttrs['data-provider'], 'vimeo');
  assert.equal(vimeoAttrs.sandbox, VIDEO_EMBED_SANDBOX);

  // Invalid or non-allowlisted sources never render a raw iframe/video or
  // user-controlled attributes.
  for (const bad of [
    'javascript:alert(1)',
    'https://evil.example/embed/dQw4w9WgXcQ',
    'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ" srcdoc="<script>alert(1)</script>',
    'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?autoplay=1',
    'http://player.vimeo.com/video/76979871',
  ]) {
    const [tag, attrs] = renderVideo({ src: bad });
    assert.equal(tag, 'div', bad);
    assert.equal(attrs['data-invalid-video'], 'true', bad);
    assert.equal(Object.hasOwn(attrs, 'src'), false, bad);
    assert.equal(Object.hasOwn(attrs, 'srcdoc'), false, bad);
  }
});

test('video parseHTML accepts only local video and allowlisted iframe sources', () => {
  const fakeElement = (src) => ({
    getAttribute: (name) => (name === 'src' ? src : null),
  });

  const video = videoRule();
  assert.ok(video);
  assert.deepEqual(video.getAttrs(fakeElement('/assets/asset-video123456')), {
    src: '/assets/asset-video123456',
  });
  assert.equal(video.getAttrs(fakeElement(youtube)), false);
  assert.equal(video.getAttrs(fakeElement('javascript:alert(1)')), false);

  const iframe = iframeRule();
  assert.ok(iframe);
  assert.deepEqual(iframe.getAttrs(fakeElement(youtube)), { src: youtube });
  assert.deepEqual(iframe.getAttrs(fakeElement(vimeo)), { src: vimeo });
  assert.equal(iframe.getAttrs(fakeElement('https://evil.example/embed/dQw4w9WgXcQ')), false);
  assert.equal(iframe.getAttrs(fakeElement('https://www.youtube.com/embed/dQw4w9WgXcQ')), false);
  assert.equal(iframe.getAttrs(fakeElement('/assets/asset-video123456')), false);
  assert.equal(iframe.getAttrs(fakeElement('javascript:alert(1)')), false);
});

test('editor command inserts a video node with a stable block ID and serializes :::video', () => {
  const plan = planVideoInsertion('https://www.youtube.com/watch?v=dQw4w9WgXcQ');
  assert.equal(plan.kind, 'video');

  const initial = parseMarkdown('Intro paragraph.\n');
  ensureBlockIds(initial, ['block-intro']);
  let doc = schema.nodeFromJSON(initial);
  let state = EditorState.create({
    schema,
    doc,
    plugins: blockIdPlugins,
    selection: TextSelection.create(doc, 1),
  });

  const videoNode = schema.nodes.video.create({ src: plan.content.attrs.src, blockId: null });
  const insertPos = state.doc.content.size;
  state = state.applyTransaction(state.tr.insert(insertPos, videoNode)).state;
  doc = state.doc;

  const json = doc.toJSON();
  const ids = getTopLevelBlockIds(json);
  assert.equal(json.content.map((node) => node.type).join(','), 'paragraph,video');
  assert.equal(ids[0], 'block-intro');
  assert.match(ids[1], /^block-[0-9a-f]{12}$/);
  assert.equal(json.content[1].attrs.src, youtube);
  assert.equal(validateDocument(json), true);

  const md = serializeMarkdown(json);
  assert.equal(
    md,
    `Intro paragraph.\n\n:::video\n${youtube}\n:::\n`,
  );
  const reparsed = parseMarkdown(md);
  ensureBlockIds(reparsed, ids);
  assert.deepEqual(getTopLevelBlockIds(reparsed), ids);
  assert.equal(serializeMarkdown(reparsed), md);
  assert.equal(validateDocument(reparsed), true);
});
