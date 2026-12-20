import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

import { getSchema } from '@tiptap/core';
import { EditorState } from '@tiptap/pm/state';
import { history, redo, undo } from '@tiptap/pm/history';

import { createEditorExtensions } from './schema.js';
import {
  ensureBlockIds,
  getTopLevelBlockIds,
  parseMarkdown,
  serializeMarkdown,
  validateDocument,
} from './markdown.js';
import {
  detectDarkTheme,
  isUnsafeSvgUrl,
  mermaidConfigForTheme,
  nextDiagramId,
  renderMermaidBlocks,
  safeErrorMessage,
  sanitizeSvgElement,
} from './mermaid-logic.js';

const here = path.dirname(fileURLToPath(import.meta.url));
const appSource = fs.readFileSync(path.resolve(here, '../static/js/app.js'), 'utf8');
const mainSource = fs.readFileSync(path.join(here, 'main.js'), 'utf8');

function makeSvgNode(tagName, attrs = {}, options = {}) {
  const node = {
    tagName,
    attrs: { ...attrs },
    textContent: options.text || '',
    removed: false,
    classList: { add() {}, remove() {} },
    getAttribute(name) {
      return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null;
    },
    setAttribute(name, value) {
      this.attrs[name] = String(value);
    },
    removeAttribute(name) {
      delete this.attrs[name];
    },
    getAttributeNames() {
      return Object.keys(this.attrs);
    },
    remove() {
      this.removed = true;
    },
  };
  node.querySelectorAll = (selector) =>
    selector === '*' ? options.descendants || [] : options.descendants || [];
  return node;
}

function rendererBlock(id, source) {
  const code = { textContent: source };
  const sourceEl = {
    hidden: false,
    querySelector: (selector) => (selector.includes('code') ? code : null),
  };
  const classes = new Set();
  const outputEl = {
    hidden: true,
    textContent: '',
    children: [],
    attrs: {},
    classList: {
      add: (name) => classes.add(name),
      remove: (name) => classes.delete(name),
      contains: (name) => classes.has(name),
    },
    replaceChildren(node) {
      this.children = [node];
      this.textContent = '';
    },
    appendChild(node) {
      this.children.push(node);
    },
    setAttribute(name, value) {
      this.attrs[name] = value;
    },
  };
  const block = {
    dataset: {},
    sourceEl,
    code,
    outputEl,
    querySelector(selector) {
      if (selector === '.mermaid-source code') return code;
      if (selector === '.mermaid-source') return sourceEl;
      if (selector === '.mermaid-output') return outputEl;
      return null;
    },
    getAttribute(name) {
      return name === 'data-block-id' ? id : null;
    },
  };
  return block;
}

function makeFakeDocument(blocks) {
  return {
    adoptedStyleSheets: undefined,
    importNode(node) {
      return node;
    },
    querySelectorAll(selector) {
      if (selector === '.mermaid-block') return blocks;
      return [];
    },
  };
}

test('mermaid config enforces strict security, startOnLoad false and deterministic theme', () => {
  const light = mermaidConfigForTheme(false);
  assert.equal(light.startOnLoad, false);
  assert.equal(light.securityLevel, 'strict');
  assert.equal(light.theme, 'default');
  assert.equal(light.htmlLabels, false);
  assert.equal(light.flowchart.htmlLabels, false);
  assert.equal(light.flowchart.useMaxWidth, true);
  assert.equal(light.class.htmlLabels, false);
  assert.equal(light.suppressErrorRendering, true);

  const dark = mermaidConfigForTheme(true);
  assert.equal(dark.securityLevel, 'strict');
  assert.equal(dark.theme, 'dark');

  assert.equal(detectDarkTheme({ matchMedia: () => ({ matches: true }) }), true);
  assert.equal(detectDarkTheme({ matchMedia: () => ({ matches: false }) }), false);
  assert.equal(detectDarkTheme(null), false);
  assert.equal(detectDarkTheme({ matchMedia: () => { throw new Error('nope'); } }), false);
});

test('sanitizeSvgElement removes scripts, embeds, event handlers and javascript URLs', () => {
  const script = makeSvgNode('script', { src: 'https://evil.example/x.js' });
  const img = makeSvgNode('img', { src: 'x', onerror: 'alert(1)' });
  const link = makeSvgNode('a', { href: 'javascript:alert(1)' });
  const pathNode = makeSvgNode('path', {
    onclick: 'alert(2)',
    style: 'stroke-width: 1; stroke-dasharray: 1, 0;',
    fill: 'url(#gradient)',
  });
  const unsafePath = makeSvgNode('path', { style: 'background:url(https://evil.example/x)' });
  const useNode = makeSvgNode('use', { href: '#arrow' });
  const externalUse = makeSvgNode('use', { href: 'https://evil.example/icon.svg#x' });
  const animateNode = makeSvgNode('animate', { attributeName: 'href', to: 'javascript:alert(1)' });
  const setNode = makeSvgNode('set', { attributeName: 'onload', to: 'alert(1)' });
  const foreign = makeSvgNode('foreignObject', {});
  const feImage = makeSvgNode('feImage', { href: 'https://evil.example/pixel.svg' });
  const srcNode = makeSvgNode('rect', { src: 'https://evil.example/x' });
  const filterNode = makeSvgNode('rect', { filter: 'url(https://evil.example/f.svg#x)' });
  const clipNode = makeSvgNode('rect', { 'clip-path': 'url(#clip)' });
  const cssEscapeStyle = makeSvgNode('style', {}, { text: '.x { background: url(\\68 ttps://evil.example/x); }' });
  const cssImageSetStyle = makeSvgNode('style', {}, { text: '#x { background-image: image-set("https://evil.example/x.png" 1x); }' });
  const cssImageStyle = makeSvgNode('style', {}, { text: '#x { background: image("https://evil.example/x.png"); }' });
  const safeStyle = makeSvgNode('style', {}, { text: '#diagram .node rect { fill: #ECECFF; }' });
  const unsafeStyle = makeSvgNode('style', {}, { text: '@import url(https://evil.example/x.css);' });
  const descendants = [
    script,
    img,
    link,
    pathNode,
    unsafePath,
    useNode,
    externalUse,
    animateNode,
    setNode,
    foreign,
    feImage,
    srcNode,
    filterNode,
    clipNode,
    safeStyle,
    cssEscapeStyle,
    cssImageSetStyle,
    cssImageStyle,
    unsafeStyle,
  ];
  const root = makeSvgNode(
    'svg',
    { id: 'diagram', onload: 'alert(3)' },
    { descendants },
  );

  sanitizeSvgElement(root);

  assert.equal(root.removed, false);
  assert.equal(root.attrs.onload, undefined);
  assert.equal(script.removed, true);
  assert.equal(img.removed, true);
  assert.equal(link.attrs.href, undefined);
  assert.equal(pathNode.attrs.onclick, undefined);
  assert.equal(pathNode.attrs.style, 'stroke-width: 1; stroke-dasharray: 1, 0;');
  assert.equal(pathNode.attrs.fill, 'url(#gradient)');
  assert.equal(unsafePath.attrs.style, undefined);
  assert.equal(useNode.attrs.href, '#arrow');
  assert.equal(externalUse.attrs.href, undefined);
  assert.equal(animateNode.removed, true);
  assert.equal(setNode.removed, true);
  assert.equal(foreign.removed, true);
  assert.equal(feImage.removed, true);
  assert.equal(srcNode.attrs.src, undefined);
  assert.equal(filterNode.attrs.filter, undefined);
  assert.equal(clipNode.attrs['clip-path'], 'url(#clip)');
  assert.equal(safeStyle.removed, false);
  assert.equal(cssEscapeStyle.removed, true);
  assert.equal(cssImageSetStyle.removed, true);
  assert.equal(cssImageStyle.removed, true);
  assert.equal(unsafeStyle.removed, true);

  assert.equal(isUnsafeSvgUrl('javascript:alert(1)'), true);
  assert.equal(isUnsafeSvgUrl('  JaVaScRiPt:alert(1)'), true);
  assert.equal(isUnsafeSvgUrl('data:text/html,x'), true);
  assert.equal(isUnsafeSvgUrl('file:///etc/passwd'), true);
  assert.equal(isUnsafeSvgUrl('https://example.com'), false);
  assert.equal(isUnsafeSvgUrl('#arrow'), false);
  assert.equal(safeErrorMessage(new Error('<img src=x onerror=alert(1)>')), '<img src=x onerror=alert(1)>');
  assert.equal(safeErrorMessage(null), 'render failed');
});

test('renderMermaidBlocks renders successes, isolates failures and uses unique IDs', async () => {
  const first = rendererBlock('block-a', 'graph TD\n  A --> B');
  const broken = rendererBlock('block-b', 'BROKEN graph');
  const last = rendererBlock('block-c', 'sequenceDiagram\n  A->>B: hi');
  const blocks = [first, broken, last];
  const doc = makeFakeDocument(blocks);
  const initializeCalls = [];
  const renderCalls = [];
  const mermaid = {
    initialize(config) {
      initializeCalls.push(config);
    },
    async render(id, source) {
      renderCalls.push({ id, source });
      if (source.includes('BROKEN')) {
        throw new Error('Parse error: <img src=x onerror=alert(1)>');
      }
      return { svg: `<svg id="${id}"></svg>` };
    },
  };
  class FakeDOMParser {
    parseFromString(svgText) {
      const match = /id="([^"]+)"/.exec(svgText);
      const root = makeSvgNode('svg', { id: match ? match[1] : 'svg' });
      return { documentElement: root, querySelector: () => null };
    }
  }
  const win = { matchMedia: () => ({ matches: false }) };

  const summary = await renderMermaidBlocks(doc, {
    mermaid,
    document: doc,
    window: win,
    DOMParser: FakeDOMParser,
  });

  assert.deepEqual(summary, { total: 3, rendered: 2, failed: 1 });
  assert.equal(initializeCalls.length, 1);
  assert.equal(initializeCalls[0].securityLevel, 'strict');
  assert.equal(initializeCalls[0].startOnLoad, false);
  assert.equal(renderCalls.length, 3);
  assert.equal(new Set(renderCalls.map((call) => call.id)).size, 3);
  assert.ok(renderCalls.every((call) => /^mermaid-diagram-block-[abc]-\d+$/.test(call.id)));

  assert.equal(first.sourceEl.hidden, true);
  assert.equal(first.outputEl.hidden, false);
  assert.equal(first.outputEl.children.length, 1);
  assert.equal(first.outputEl.children[0].tagName, 'svg');
  assert.equal(first.outputEl.attrs['data-block-id'], 'block-a');
  assert.equal(first.dataset.mermaidRendered, 'true');

  // Broken diagram shows a text-only error and keeps the source visible.
  assert.equal(broken.sourceEl.hidden, false);
  assert.equal(broken.outputEl.hidden, false);
  assert.equal(broken.outputEl.children.length, 0);
  assert.equal(broken.outputEl.classList.contains('mermaid-error'), true);
  assert.match(broken.outputEl.textContent, /^Could not render Mermaid diagram: Parse error:/);
  assert.equal(broken.dataset.mermaidError, 'true');
  assert.equal(broken.dataset.mermaidRendered, undefined);

  // A failure in an earlier diagram does not block later diagrams.
  assert.equal(last.sourceEl.hidden, true);
  assert.equal(last.outputEl.children[0].tagName, 'svg');
  assert.equal(last.dataset.mermaidRendered, 'true');

  // Dark theme is passed deterministically on the next run.
  const extra = rendererBlock('block-dark', '');
  await renderMermaidBlocks(makeFakeDocument([extra]), {
    mermaid,
    document: doc,
    window: { matchMedia: () => ({ matches: true }) },
    DOMParser: FakeDOMParser,
  });
  assert.equal(initializeCalls.at(-1).theme, 'dark');
  assert.equal(extra.sourceEl.hidden, false);
  assert.equal(extra.outputEl.hidden, false);
  assert.match(extra.outputEl.textContent, /empty diagram source/);
  assert.equal(extra.outputEl.children.length, 0);
});

test('nextDiagramId is unique and sanitizes block IDs', () => {
  const block = (id) => ({ getAttribute: (name) => (name === 'data-block-id' ? id : null) });
  const a = nextDiagramId(block('block-a'));
  const b = nextDiagramId(block('block-a'));
  assert.notEqual(a, b);
  const evil = nextDiagramId(block('bad"<id>'));
  assert.match(evil, /^mermaid-diagram-bad-id-\d+$/);
});

test('editor CodeBlock keeps mermaid language, block ID and Markdown across edit/undo/redo', () => {
  const extensions = createEditorExtensions();
  const schema = getSchema(extensions);
  assert.ok(schema.nodes.codeBlock.attrs.language);
  const blockIdExtension = extensions.find((extension) => extension.name === 'blockId');
  const blockIdPlugins = blockIdExtension.config.addProseMirrorPlugins.call(blockIdExtension);

  const parsed = parseMarkdown('```mermaid\ngraph TD\n  A --> B\n```\n');
  ensureBlockIds(parsed, ['block-mermaid']);
  const doc = schema.nodeFromJSON(parsed);
  assert.equal(doc.firstChild.type.name, 'codeBlock');
  assert.equal(doc.firstChild.attrs.language, 'mermaid');
  assert.equal(doc.firstChild.attrs.blockId, 'block-mermaid');

  const [preTag, preAttrs, codeSpec] = schema.nodes.codeBlock.spec.toDOM(doc.firstChild);
  assert.equal(preTag, 'pre');
  assert.equal(preAttrs['data-block-id'], 'block-mermaid');
  assert.equal(codeSpec[0], 'code');
  assert.equal(codeSpec[1].class, 'language-mermaid');

  let state = EditorState.create({
    schema,
    doc,
    plugins: [...blockIdPlugins, history()],
  });
  const initialJson = state.doc.toJSON();
  const initialMd = serializeMarkdown(initialJson);
  assert.equal(initialMd, '```mermaid\ngraph TD\n  A --> B\n```\n');

  // Edit inside the block: language and ID are preserved.
  state = state.applyTransaction(state.tr.insertText('!', 1)).state;
  const editedJson = state.toJSON();
  assert.equal(editedJson.doc.content[0].attrs.language, 'mermaid');
  assert.equal(editedJson.doc.content[0].attrs.blockId, 'block-mermaid');
  assert.match(serializeMarkdown(editedJson.doc), /^```mermaid\n!/);
  assert.equal(validateDocument(editedJson.doc), true);

  // Undo restores the original source with the same language/ID; redo reapplies.
  let undoneTr = null;
  assert.equal(undo(state, (tr) => { undoneTr = tr; }), true, 'expected an undo step');
  assert.ok(undoneTr);
  state = state.applyTransaction(undoneTr).state;
  assert.equal(serializeMarkdown(state.doc.toJSON()), initialMd);
  assert.equal(state.doc.firstChild.attrs.language, 'mermaid');
  assert.equal(state.doc.firstChild.attrs.blockId, 'block-mermaid');

  let redoneTr = null;
  assert.equal(redo(state, (tr) => { redoneTr = tr; }), true, 'expected a redo step');
  assert.ok(redoneTr);
  state = state.applyTransaction(redoneTr).state;
  assert.equal(state.doc.firstChild.attrs.language, 'mermaid');
  assert.equal(state.doc.firstChild.attrs.blockId, 'block-mermaid');
  assert.match(serializeMarkdown(state.doc.toJSON()), /^```mermaid\n!/);

  // Inserting a new mermaid block gets a stable fresh block ID and round-trips.
  const withNew = parseMarkdown('Intro paragraph.\n');
  ensureBlockIds(withNew, ['block-intro']);
  const newDoc = schema.nodeFromJSON(withNew);
  const mermaidNode = schema.nodes.codeBlock.create(
    { language: 'mermaid', blockId: null },
    schema.text('sequenceDiagram\n  Alice->>Bob: Hi'),
  );
  const tr = state.tr.insert(state.doc.content.size, mermaidNode);
  state = state.applyTransaction(tr).state;
  const ids = getTopLevelBlockIds(state.doc.toJSON());
  assert.equal(ids.length, 2);
  assert.equal(ids[0], 'block-mermaid');
  assert.match(ids[1], /^block-[0-9a-f]{12}$/);
  assert.match(serializeMarkdown(state.doc.toJSON()), /```mermaid\nsequenceDiagram/);
  assert.ok(newDoc);
});

test('editor main.js wires the mermaid command and language selector', () => {
  assert.match(mainSource, /case 'mermaid':/);
  assert.match(mainSource, /setCodeBlock\(\{\s*language:\s*'mermaid'\s*\}\)/);
  assert.match(mainSource, /mobiki-toolbar-language/);
  assert.match(mainSource, /updateAttributes\('codeBlock',\s*\{\s*language\s*\}\)/);
  assert.match(mainSource, /updateLanguageSelect\(\)/);
});

function makeLoaderBlock(id, source) {
  const sourceEl = { hidden: false, textContent: source };
  const classes = new Set();
  const outputEl = {
    hidden: true,
    textContent: '',
    classList: {
      add: (name) => classes.add(name),
      contains: (name) => classes.has(name),
    },
  };
  return {
    dataset: {},
    sourceEl,
    outputEl,
    querySelector(selector) {
      if (selector === '.mermaid-source') return sourceEl;
      if (selector === '.mermaid-output') return outputEl;
      return null;
    },
  };
}

function loadApp({ blocks = [], readyState = 'complete' } = {}) {
  const created = [];
  const listeners = {};
  const doc = {
    readyState,
    head: {
      appendChild(element) {
        created.push(element);
        return element;
      },
    },
    body: { appendChild: (element) => element },
    documentElement: { appendChild: (element) => element },
    createElement(tag) {
      if (tag === 'script') {
        return {
          tagName: 'SCRIPT',
          src: '',
          async: false,
          attrs: {},
          onload: null,
          onerror: null,
          setAttribute(name, value) {
            this.attrs[name] = value;
          },
        };
      }
      return {
        tagName: tag.toUpperCase(),
        textContent: '',
        setAttribute() {},
        appendChild() {},
      };
    },
    querySelectorAll(selector) {
      if (selector === '.mermaid-block') return blocks;
      return [];
    },
    querySelector() {
      return null;
    },
    addEventListener(type, callback) {
      listeners[type] = callback;
    },
  };
  const win = {
    addEventListener() {},
    matchMedia: () => ({ matches: false }),
  };
  const sandbox = {
    window: win,
    document: doc,
    navigator: {},
    console,
    Promise,
    setTimeout,
    clearTimeout,
  };
  vm.runInNewContext(appSource, sandbox);
  return { win, doc, created, listeners };
}

const flush = () => new Promise((resolve) => setImmediate(resolve));

test('app.js makes zero Mermaid requests on pages without .mermaid-block', async () => {
  const { win, doc, created } = loadApp({ blocks: [], readyState: 'complete' });
  await flush();
  assert.equal(created.length, 0);
  assert.equal(win.MobikiMermaidLoader.scriptSrc, '/static/js/mermaid.bundle.js');
  const summary = await win.MobikiMermaidLoader.init(doc);
  assert.equal(summary.total, 0);
  assert.equal(summary.rendered, 0);
  assert.equal(summary.failed, 0);
  assert.equal(created.length, 0);
});

test('app.js loads the Mermaid bundle once for multiple blocks and concurrent calls', async () => {
  const blocks = [
    makeLoaderBlock('block-1', 'graph TD\n A-->B'),
    makeLoaderBlock('block-2', 'graph TD\n C-->D'),
  ];
  const { win, doc, created } = loadApp({ blocks, readyState: 'loading' });
  assert.equal(created.length, 0, 'script must not load before DOM ready');

  const first = win.MobikiMermaidLoader.loadScript();
  const second = win.MobikiMermaidLoader.loadScript();
  assert.equal(first, second, 'concurrent loads share one promise');
  assert.equal(created.length, 1);
  assert.equal(created[0].tagName, 'SCRIPT');
  assert.equal(created[0].src, '/static/js/mermaid.bundle.js');
  assert.equal(created[0].async, true);
  assert.equal(created[0].attrs['data-mermaid-loader'], '');

  const renderCalls = [];
  win.MobikiMermaid = {
    renderAll(root) {
      renderCalls.push(root);
      return Promise.resolve({ total: 2, rendered: 2, failed: 0 });
    },
  };
  created[0].onload();
  const [libA, libB] = await Promise.all([first, second]);
  assert.equal(libA, win.MobikiMermaid);
  assert.equal(libB, win.MobikiMermaid);
  assert.equal(renderCalls.length, 0);

  const initA = win.MobikiMermaidLoader.init(doc);
  const initB = win.MobikiMermaidLoader.init(doc);
  const [sumA, sumB] = await Promise.all([initA, initB]);
  assert.equal(sumA.rendered, 2);
  assert.equal(sumB.rendered, 2);
  assert.equal(renderCalls.length, 2);
  assert.equal(created.length, 1, 'second init must reuse the loaded bundle');
});

test('app.js failed Mermaid load shows text errors and keeps sources visible', async () => {
  const block = makeLoaderBlock('block-x', 'graph TD\n  A-->B');
  const { win, doc, created } = loadApp({ blocks: [block], readyState: 'complete' });
  assert.equal(created.length, 1);
  created[0].onerror();
  const summary = await win.MobikiMermaidLoader.init(doc);
  await flush();
  assert.equal(summary.failed, 1);
  assert.equal(block.sourceEl.hidden, false);
  assert.equal(block.outputEl.hidden, false);
  assert.match(block.outputEl.textContent, /^Could not render Mermaid diagram: Could not load Mermaid renderer/);
  assert.equal(block.outputEl.classList.contains('mermaid-error'), true);
  assert.equal(block.dataset.mermaidError, 'true');
  assert.equal(created.length, 1, 'failed load is not retried on every call');
});
