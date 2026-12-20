import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { getSchema } from '@tiptap/core';
import { EditorState, TextSelection } from '@tiptap/pm/state';

import { createEditorExtensions } from './schema.js';
import {
  VIDEO_DIALOG_COPY,
  planUploadedAssetInsertion,
  planVideoInsertion,
  runAssetUpload,
  VIDEO_URL_ERROR,
} from './editor-logic.js';
import { createEditorApi } from './client.js';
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

test('planUploadedAssetInsertion builds video/image/attachment content and rejects invalid responses', () => {
  const videoContent = planUploadedAssetInsertion(
    'video',
    { name: 'clip.webm' },
    { url: '/assets/asset-video123456', kind: 'video' },
  );
  assert.deepEqual(videoContent, {
    type: 'video',
    attrs: { src: '/assets/asset-video123456' },
  });
  assert.throws(
    () => planUploadedAssetInsertion('video', { name: 'clip.webm' }, { url: '/assets/asset-video123456', kind: 'image' }),
    /not a video/,
  );
  assert.throws(
    () => planUploadedAssetInsertion('video', { name: 'clip.webm' }, { url: 'https://evil.example/x', kind: 'video' }),
    /invalid asset URL/,
  );
  assert.throws(
    () => planUploadedAssetInsertion('video', { name: 'clip.webm' }, { kind: 'video' }),
    /did not include a URL/,
  );
  assert.deepEqual(
    planUploadedAssetInsertion('image', { name: 'pic.png' }, { url: '/assets/asset-image123456', kind: 'image' }),
    { type: 'image', attrs: { src: '/assets/asset-image123456', alt: 'pic.png' } },
  );
  assert.deepEqual(
    planUploadedAssetInsertion('attachment', { name: 'notes.txt' }, { url: '/assets/asset-note123456', kind: 'attachment' }),
    {
      type: 'text',
      text: 'notes.txt',
      marks: [{ type: 'link', attrs: { href: '/assets/asset-note123456' } }],
    },
  );
});

test('video upload success inserts local video block and serializes :::video', async () => {
  const statuses = [];
  const inserted = [];
  const file = new File(['webm-bytes'], 'clip.webm', { type: 'video/webm' });
  const result = await runAssetUpload({
    kind: 'video',
    file,
    upload: async () => ({
      id: 'asset-video123456',
      url: '/assets/asset-video123456',
      kind: 'video',
      content_type: 'video/webm',
      size: 10,
    }),
    insertContent: (content) => inserted.push(content),
    setStatus: (text, state) => statuses.push({ text, state }),
  });
  assert.equal(result.kind, 'uploaded');
  assert.equal(inserted.length, 1);
  assert.deepEqual(inserted[0], {
    type: 'video',
    attrs: { src: '/assets/asset-video123456' },
  });
  assert.equal(statuses[0].state, 'uploading');
  assert.match(statuses[0].text, /clip\.webm/);
  assert.equal(statuses[1].state, 'saved');
  assert.match(statuses[1].text, /Uploaded clip\.webm/);

  const doc = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        attrs: { blockId: 'block-intro' },
        content: [{ type: 'text', text: 'Intro paragraph.' }],
      },
      { type: 'video', attrs: { src: inserted[0].attrs.src, blockId: 'block-video' } },
    ],
  };
  const md = serializeMarkdown(doc);
  assert.equal(md, 'Intro paragraph.\n\n:::video\n/assets/asset-video123456\n:::\n');
  assert.equal(validateDocument(doc), true);

  // Rendering stays a local <video controls> element.
  const [tag, attrs] = renderVideo({ src: '/assets/asset-video123456', blockId: 'block-video' });
  assert.equal(tag, 'video');
  assert.equal(attrs.controls, '');
  assert.equal(attrs.src, '/assets/asset-video123456');
});

test('async upload reports Processing status and inserts the returned asset', async () => {
  const statuses = [];
  const inserted = [];
  const file = new File(['png-bytes'], 'pic.png', { type: 'image/png' });
  const result = await runAssetUpload({
    kind: 'image',
    file,
    upload: async (f, onStatus) => {
      if (typeof onStatus === 'function') onStatus('processing');
      return {
        id: 'asset-image123456',
        url: '/assets/asset-image123456',
        kind: 'image',
        content_type: 'image/png',
        size: 9,
      };
    },
    insertContent: (content) => inserted.push(content),
    setStatus: (text, state) => statuses.push({ text, state }),
  });
  assert.equal(result.kind, 'uploaded');
  assert.deepEqual(inserted, [
    { type: 'image', attrs: { src: '/assets/asset-image123456', alt: 'pic.png' } },
  ]);
  assert.deepEqual(
    statuses.map((s) => s.state),
    ['uploading', 'processing', 'saved'],
  );
  assert.match(statuses[0].text, /Uploading pic\.png/);
  assert.match(statuses[1].text, /Processing pic\.png/);
  assert.match(statuses[2].text, /Uploaded pic\.png/);
});

test('video upload failure reports error status and inserts nothing', async () => {
  const statuses = [];
  const inserted = [];
  const api = createEditorApi({
    config: {
      endpoints: { assets: '/api/assets' },
      csrfToken: 'csrf',
    },
    fetchImpl: async () => ({
      ok: false,
      status: 413,
      text: async () => JSON.stringify({ error: 'File too large', code: 'too_large' }),
    }),
  });
  const file = new File(['x'], 'huge.webm', { type: 'video/webm' });
  const result = await runAssetUpload({
    kind: 'video',
    file,
    upload: (f) => api.uploadAsset(f),
    insertContent: (content) => inserted.push(content),
    setStatus: (text, state) => statuses.push({ text, state }),
  });
  assert.equal(result.kind, 'error');
  assert.equal(inserted.length, 0);
  assert.equal(statuses[0].state, 'uploading');
  assert.equal(statuses[1].state, 'error');
  assert.match(statuses[1].text, /File too large/);

  // Network/unknown error also surfaces a readable message.
  const networkStatuses = [];
  const networkResult = await runAssetUpload({
    kind: 'video',
    file,
    upload: async () => {
      throw new TypeError('fetch failed');
    },
    insertContent: () => assert.fail('must not insert on failure'),
    setStatus: (text, state) => networkStatuses.push({ text, state }),
  });
  assert.equal(networkResult.kind, 'error');
  assert.equal(networkStatuses.at(-1).state, 'error');
  assert.match(networkStatuses.at(-1).text, /Network error/);
});

test('video upload cancellation is a no-op', async () => {
  let called = false;
  const result = await runAssetUpload({
    kind: 'video',
    file: null,
    upload: async () => {
      called = true;
      return {};
    },
    insertContent: () => assert.fail('must not insert'),
    setStatus: () => assert.fail('must not update status'),
  });
  assert.deepEqual(result, { kind: 'noop' });
  assert.equal(called, false);
  // Cancelling the URL prompt is also a no-op.
  assert.deepEqual(planVideoInsertion(null), { kind: 'noop' });
});

test('video dialog offers Embed / URL and Upload video choices safely', () => {
  assert.equal(VIDEO_DIALOG_COPY.embedLabel, 'Embed / URL');
  assert.equal(VIDEO_DIALOG_COPY.uploadLabel, 'Upload video');
  assert.equal(VIDEO_DIALOG_COPY.cancelLabel, 'Cancel');
  assert.match(VIDEO_DIALOG_COPY.title, /video/i);

  const here = path.dirname(fileURLToPath(import.meta.url));
  const mainSource = fs.readFileSync(path.join(here, 'main.js'), 'utf8');
  assert.match(mainSource, /case 'video':\s*openVideoDialog\(\)/);
  assert.match(mainSource, /VIDEO_DIALOG_COPY\.embedLabel/);
  assert.match(mainSource, /VIDEO_DIALOG_COPY\.uploadLabel/);
  assert.match(mainSource, /handleUpload\('video'\)/);
  assert.match(mainSource, /role',\s*'dialog'/);
  assert.match(mainSource, /aria-modal',\s*'true'/);
  assert.match(mainSource, /key === 'Escape'/);
  assert.match(mainSource, /mobiki-video-dialog/);
  assert.doesNotMatch(mainSource, /onclick\s*=/);
  assert.match(mainSource, /UPLOAD_ACCEPT\.video|UPLOAD_ACCEPT\[kind\]/);

  const css = fs.readFileSync(path.join(here, '..', 'static', 'css', 'app.css'), 'utf8');
  assert.match(css, /\.mobiki-video-dialog-backdrop\s*\{/);
  assert.match(css, /\.mobiki-video-dialog-option[\s\S]*?min-height:\s*44px/);
  assert.match(css, /@media \(max-width: 480px\)\s*\{[^}]*\.mobiki-video-dialog/s);
  assert.match(css, /@media \(prefers-color-scheme: dark\)\s*\{[^}]*\.mobiki-video-dialog/s);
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
