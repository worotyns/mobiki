// Static, trusted inline SVG icons for the editor toolbar.
// No DOM dependencies, no external requests, no eval: every icon is a
// compile-time string using `currentColor` so it follows the theme.

function svg(body) {
  return (
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" ' +
    'width="20" height="20" fill="none" stroke="currentColor" ' +
    'stroke-width="2" stroke-linecap="round" stroke-linejoin="round" ' +
    'aria-hidden="true" focusable="false" class="mobiki-toolbar-icon">' +
    body +
    '</svg>'
  );
}

export const TOOLBAR_ICONS = Object.freeze({
  undo: svg(
    '<path d="M9 14 4 9l5-5"/>' +
      '<path d="M4 9h10a6 6 0 0 1 0 12h-3"/>',
  ),
  redo: svg(
    '<path d="m15 14 5-5-5-5"/>' +
      '<path d="M20 9H10a6 6 0 0 0 0 12h3"/>',
  ),
  h1: svg(
    '<path d="M4 5v14M11 5v14M4 12h7"/>' +
      '<path d="m15 8 3-2v13"/>' +
      '<path d="M15 19h6"/>',
  ),
  h2: svg(
    '<path d="M4 5v14M11 5v14M4 12h7"/>' +
      '<path d="M15 9a2.5 2.5 0 0 1 5 0c0 1.3-.8 2.3-2 3.5L15 19h5"/>',
  ),
  h3: svg(
    '<path d="M4 5v14M11 5v14M4 12h7"/>' +
      '<path d="M15 7.5a2.5 2.5 0 0 1 5 .8c0 1.2-1 2-2.5 2 1.5 0 2.5.8 2.5 2.1a2.6 2.6 0 0 1-5 1.3"/>',
  ),
  bold: svg(
    '<path d="M7 5h6a3.5 3.5 0 0 1 0 7H7z"/>' +
      '<path d="M7 12h7a3.5 3.5 0 0 1 0 7H7z"/>',
  ),
  italic: svg('<path d="M19 4h-9M14 20H5M15 4 9 20"/>'),
  'bullet-list': svg(
    '<path d="M9 6h11M9 12h11M9 18h11"/>' +
      '<circle cx="4" cy="6" r="1.5" fill="currentColor" stroke="none"/>' +
      '<circle cx="4" cy="12" r="1.5" fill="currentColor" stroke="none"/>' +
      '<circle cx="4" cy="18" r="1.5" fill="currentColor" stroke="none"/>',
  ),
  'ordered-list': svg(
    '<path d="M10 6h11M10 12h11M10 18h11"/>' +
      '<path d="M4 6h1v4M4 10h2M6 18H4c0-1 2-2 2-3s-1-1.5-2-1"/>',
  ),
  blockquote: svg(
    '<path d="M5 5v14"/>' +
      '<path d="M10 8h9M10 12h9M10 16h6"/>',
  ),
  'code-block': svg(
    '<path d="m8 7-5 5 5 5M16 7l5 5-5 5"/>' +
      '<path d="m13.5 5-3 14"/>',
  ),
  mermaid: svg(
    '<rect x="8" y="3" width="8" height="5" rx="1"/>' +
      '<rect x="2" y="16" width="8" height="5" rx="1"/>' +
      '<rect x="14" y="16" width="8" height="5" rx="1"/>' +
      '<path d="M12 8v3M6 16v-2a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v2"/>',
  ),
  divider: svg(
    '<path d="M3 12h18"/>' +
      '<circle cx="12" cy="6" r="1" fill="currentColor" stroke="none"/>' +
      '<circle cx="12" cy="18" r="1" fill="currentColor" stroke="none"/>',
  ),
  link: svg(
    '<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/>' +
      '<path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/>',
  ),
  'wiki-link': svg(
    '<path d="M8 4H4v16h4"/>' +
      '<path d="M11 4H7v16h4"/>' +
      '<path d="M13 4h4v16h-4"/>' +
      '<path d="M16 4h4v16h-4"/>',
  ),
  image: svg(
    '<rect x="3" y="3" width="18" height="18" rx="2"/>' +
      '<circle cx="9" cy="9" r="2"/>' +
      '<path d="m21 15-3.1-3.1a2 2 0 0 0-2.8 0L6 21"/>',
  ),
  video: svg(
    '<rect x="2" y="6" width="14" height="12" rx="2"/>' +
      '<path d="m16 10 6-3v10l-6-3z"/>',
  ),
  attachment: svg(
    '<path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57' +
      'A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/>',
  ),
  table: svg(
    '<rect x="3" y="4" width="18" height="16" rx="2"/>' +
      '<path d="M3 10h18M3 15h18M9 4v16M15 4v16"/>',
  ),
  'table-add-row': svg(
    '<rect x="3" y="3" width="18" height="9" rx="2"/>' +
      '<path d="M3 8h18M12 15v6M9 18h6"/>',
  ),
  'table-del-row': svg(
    '<rect x="3" y="3" width="18" height="9" rx="2"/>' +
      '<path d="M3 8h18M9 18h6"/>',
  ),
  'table-add-col': svg(
    '<rect x="3" y="4" width="10" height="16" rx="2"/>' +
      '<path d="M8 4v16M16 8v8M12 12h8"/>',
  ),
  'table-del-col': svg(
    '<rect x="3" y="4" width="10" height="16" rx="2"/>' +
      '<path d="M8 4v16M13 12h8"/>',
  ),
  'table-del': svg(
    '<rect x="3" y="4" width="18" height="16" rx="2"/>' +
      '<path d="M3 10h18M3 15h18M9 4v16M15 4v16M9 11l6 4M15 11l-6 4"/>',
  ),
  'table-align-left': svg(
    '<path d="M4 6h16M4 10h10M4 14h16M4 18h8"/>',
  ),
  'table-align-center': svg(
    '<path d="M4 6h16M7 10h10M4 14h16M8 18h8"/>',
  ),
  'table-align-right': svg(
    '<path d="M4 6h16M10 10h10M4 14h16M12 18h8"/>',
  ),
});

function escapeHtml(value) {
  return String(value).replace(/[&<>"']/g, (char) => {
    switch (char) {
      case '&':
        return '&amp;';
      case '<':
        return '&lt;';
      case '>':
        return '&gt;';
      case '"':
        return '&quot;';
      default:
        return '&#39;';
    }
  });
}

export function renderToolbarIcon(command) {
  return TOOLBAR_ICONS[command] || '';
}

export function renderToolbarButtonContent(item) {
  const data = item && typeof item === 'object' ? item : {};
  const icon = renderToolbarIcon(data.command);
  if (!icon) {
    throw new Error(`Missing toolbar icon for command: ${String(data.command || '')}`);
  }
  const label = escapeHtml(data.ariaLabel || data.label || '');
  return `${icon}<span class="visually-hidden">${label}</span>`;
}
