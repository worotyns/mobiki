import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { TOOLBAR_COMMANDS, TOOLBAR_GROUPS } from './editor-logic.js';
import {
  TOOLBAR_ICONS,
  renderToolbarButtonContent,
  renderToolbarIcon,
} from './icons.js';

const here = path.dirname(fileURLToPath(import.meta.url));

test('every toolbar command has a non-empty inline SVG icon', () => {
  assert.deepEqual(
    Object.keys(TOOLBAR_ICONS).sort(),
    [...TOOLBAR_COMMANDS].sort(),
  );
  for (const command of TOOLBAR_COMMANDS) {
    const icon = renderToolbarIcon(command);
    assert.ok(icon.startsWith('<svg'), `${command} icon must start with <svg>`);
    assert.ok(icon.endsWith('</svg>'), `${command} icon must close </svg>`);
    assert.match(icon, /viewBox="0 0 24 24"/, command);
    assert.match(icon, /aria-hidden="true"/, command);
    assert.match(icon, /focusable="false"/, command);
    assert.match(icon, /stroke="currentColor"/, command);
    assert.match(icon, /<path|<circle|<rect/, `${command} icon must draw shapes`);
    assert.ok(icon.length > 120, `${command} icon looks empty`);
  }
});

test('icons contain no scripts, event handlers or remote resources', () => {
  for (const [command, icon] of Object.entries(TOOLBAR_ICONS)) {
    assert.doesNotMatch(icon, /<script|on[a-z]+\s*=|javascript:/i, command);
    assert.doesNotMatch(icon, /href=|<image|xlink:/i, command);
    assert.doesNotMatch(icon, /url\s*\(|@import/i, command);
    assert.doesNotMatch(icon, /https?:\/\/(?!www\.w3\.org\/2000\/svg)/i, command);
    assert.equal(renderToolbarIcon(command), icon);
  }
  assert.equal(renderToolbarIcon('unknown-command'), '');
});

test('toolbar buttons render icon + hidden accessible label, no visible label text', () => {
  for (const group of TOOLBAR_GROUPS) {
    for (const item of group.items) {
      assert.ok(item.ariaLabel && item.ariaLabel.trim(), `${item.command} aria-label`);
      assert.ok(item.title && item.title.trim(), `${item.command} title`);
      const html = renderToolbarButtonContent(item);
      assert.match(
        html,
        /^<svg[\s\S]*<\/svg><span class="visually-hidden">[^<]+<\/span>$/,
        item.command,
      );
      assert.ok(html.includes(item.ariaLabel), `${item.command} accessible name`);

      // Remove the decorative icon and the screen-reader-only span: no text
      // may remain visible on the button itself.
      const visible = html
        .replace(/<svg[\s\S]*?<\/svg>/g, '')
        .replace(/<span class="visually-hidden">[\s\S]*?<\/span>/g, '')
        .trim();
      assert.equal(visible, '', `${item.command} must not show visible label text`);
    }
  }
  assert.throws(() => renderToolbarButtonContent({ command: 'missing', ariaLabel: 'X' }), /Missing toolbar icon/);
});

test('main.js builds buttons from icon helper without textContent labels', () => {
  const source = fs.readFileSync(path.join(here, 'main.js'), 'utf8');
  assert.match(source, /import\s*\{\s*renderToolbarButtonContent\s*\}\s*from\s*'\.\/icons\.js'/);
  assert.match(source, /button\.innerHTML\s*=\s*renderToolbarButtonContent\(item\)/);
  assert.doesNotMatch(source, /button\.textContent\s*=\s*item\.label/);
  assert.match(source, /button\.setAttribute\('aria-label',\s*item\.ariaLabel\)/);
  assert.match(source, /button\.title\s*=\s*item\.title/);
  assert.match(source, /button\.type\s*=\s*'button'/);
  assert.match(source, /button\.dataset\.command\s*=\s*item\.command/);
});

test('toolbar CSS styles icons, active/disabled states and touch targets', () => {
  const css = fs.readFileSync(path.join(here, '..', 'static', 'css', 'app.css'), 'utf8');
  assert.match(css, /\.mobiki-toolbar-button\s*\{[^}]*min-height:\s*44px/);
  assert.match(css, /\.mobiki-toolbar-button\s*\{[^}]*min-width:\s*44px/);
  assert.match(css, /\.mobiki-toolbar-button svg\s*\{[^}]*width:\s*(20|21|22)px/);
  assert.match(css, /\.mobiki-toolbar-button svg\s*\{[^}]*flex-shrink:\s*0/);
  assert.match(css, /\.mobiki-toolbar-button\.is-active\s*\{/);
  assert.match(css, /\.mobiki-toolbar-button:disabled\s*\{/);
  assert.match(css, /\.mobiki-toolbar\s*\{[^}]*flex-wrap:\s*nowrap/);
  assert.match(css, /\.mobiki-toolbar\s*\{[^}]*overflow-x:\s*auto/);
});
