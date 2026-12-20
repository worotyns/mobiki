import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { toolbarScrollState } from './editor-logic.js';

const editorDir = path.dirname(fileURLToPath(import.meta.url));
const webDir = path.resolve(editorDir, '..');
const css = fs.readFileSync(path.join(webDir, 'static/css/app.css'), 'utf8');
const template = fs.readFileSync(path.join(webDir, 'templates/editor.html'), 'utf8');
const main = fs.readFileSync(path.join(editorDir, 'main.js'), 'utf8');

test('toolbarScrollState reports left/right arrow visibility', () => {
  assert.deepEqual(toolbarScrollState({ scrollLeft: 0, clientWidth: 300, scrollWidth: 300 }), {
    maxScroll: 0,
    canScrollLeft: false,
    canScrollRight: false,
  });
  assert.deepEqual(toolbarScrollState({ scrollLeft: 0, clientWidth: 300, scrollWidth: 900 }), {
    maxScroll: 600,
    canScrollLeft: false,
    canScrollRight: true,
  });
  assert.deepEqual(toolbarScrollState({ scrollLeft: 250, clientWidth: 300, scrollWidth: 900 }), {
    maxScroll: 600,
    canScrollLeft: true,
    canScrollRight: true,
  });
  assert.deepEqual(toolbarScrollState({ scrollLeft: 600, clientWidth: 300, scrollWidth: 900 }), {
    maxScroll: 600,
    canScrollLeft: true,
    canScrollRight: false,
  });
  assert.deepEqual(toolbarScrollState({ scrollLeft: 1, clientWidth: 300, scrollWidth: 900 }), {
    maxScroll: 600,
    canScrollLeft: false,
    canScrollRight: true,
  });
});

test('editor template provides accessible toolbar scroll arrows', () => {
  assert.match(template, /id="editor-toolbar-prev"/);
  assert.match(template, /id="editor-toolbar-next"/);
  assert.match(template, /aria-label="\{\{ta "editor\.scroll_left_aria"\}\}"/);
  assert.match(template, /aria-label="\{\{ta "editor\.scroll_right_aria"\}\}"/);
  assert.match(template, /aria-controls="editor-toolbar"/);
  assert.match(template, /id="editor-toolbar-prev"[\s\S]*?hidden/);
  assert.match(template, /id="editor-toolbar-next"[\s\S]*?hidden/);
  // Arrows live outside #editor-toolbar so toolbar command counts stay stable.
  const prevIndex = template.indexOf('id="editor-toolbar-prev"');
  const toolbarIndex = template.indexOf('id="editor-toolbar"');
  const nextIndex = template.indexOf('id="editor-toolbar-next"');
  assert.ok(prevIndex >= 0 && toolbarIndex > prevIndex && nextIndex > toolbarIndex);
});

test('toolbar and checkbox CSS enforce single-row scroll and sane checkbox size', () => {
  assert.match(css, /\.mobiki-toolbar\s*\{[^}]*flex-wrap:\s*nowrap/s);
  assert.match(css, /\.mobiki-toolbar\s*\{[^}]*overflow-x:\s*auto/s);
  assert.match(css, /\.mobiki-toolbar-group\s*\{[^}]*flex-wrap:\s*nowrap/s);
  assert.match(css, /\.editor-toolbar-scroll\[hidden\]\s*\{\s*display:\s*none/s);
  assert.match(css, /\.editor-toolbar-scroll\s*\{[^}]*min-width:\s*44px/s);
  assert.match(css, /input\[type="checkbox"\],\s*input\[type="radio"\]\s*\{[^}]*width:\s*1\.15rem/s);
  assert.match(css, /input\[type="checkbox"\],\s*input\[type="radio"\]\s*\{[^}]*min-height:\s*0/s);
  assert.match(css, /input\[type="checkbox"\],\s*input\[type="radio"\]\s*\{[^}]*padding:\s*0/s);
});

test('editor wires scroll arrow updates on scroll, resize and toolbar build', () => {
  assert.match(main, /toolbarPrev\.hidden\s*=\s*!state\.canScrollLeft/);
  assert.match(main, /toolbarNext\.hidden\s*=\s*!state\.canScrollRight/);
  assert.match(main, /toolbarEl\.addEventListener\('scroll'/);
  assert.match(main, /window\.addEventListener\('resize'/);
  assert.match(main, /scrollBy\(\{\s*left:\s*step/s);
});
