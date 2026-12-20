// Pure-ish Mermaid rendering helpers shared by the lazy-loaded browser bundle
// (web/static/js/mermaid.bundle.js) and Node tests. No Mermaid import lives
// here so tests can exercise orchestration with a fake renderer.
//
// Security contract:
//   - Mermaid is always initialized with securityLevel: 'strict' and
//     startOnLoad: false (no click callbacks, no raw HTML labels).
//   - HTML labels are disabled for diagram families that support them.
//   - Rendered SVG is sanitized again before insertion into the live DOM:
//     scripts/embeds and event handler / javascript: attributes are removed.
//   - Error messages are written with textContent and never as HTML.

export const MERMAID_BLOCK_SELECTOR = '.mermaid-block';

const FORBIDDEN_SVG_TAGS = new Set([
  'script',
  'iframe',
  'object',
  'embed',
  'link',
  'meta',
  'base',
  'form',
  'input',
  'button',
  'textarea',
  'select',
  'audio',
  'video',
  'img',
  'picture',
  'source',
  // Embedded HTML and declarative animation can smuggle handlers or URLs.
  'foreignobject',
  'animate',
  'animatemotion',
  'animatetransform',
  'set',
  'discard',
  'handler',
  'listener',
  // SVG filters can load remote resources through href.
  'feimage',
]);

export function detectDarkTheme(win) {
  try {
    if (win && typeof win.matchMedia === 'function') {
      const media = win.matchMedia('(prefers-color-scheme: dark)');
      return Boolean(media && media.matches);
    }
  } catch {
    // Fall back to the light theme.
  }
  return false;
}

export function mermaidConfigForTheme(isDark) {
  return {
    startOnLoad: false,
    securityLevel: 'strict',
    theme: isDark ? 'dark' : 'default',
    suppressErrorRendering: true,
    // Global switch: Mermaid v11 otherwise renders flowchart labels in
    // <foreignObject>, which our SVG sanitizer removes for safety.
    htmlLabels: false,
    flowchart: { htmlLabels: false, useMaxWidth: true },
    class: { htmlLabels: false },
    sequence: { useMaxWidth: true },
    gantt: { useMaxWidth: true },
    journey: { useMaxWidth: true },
    timeline: { useMaxWidth: true },
    er: { useMaxWidth: true },
    state: { useMaxWidth: true },
    pie: { useMaxWidth: true },
    quadrantChart: { useMaxWidth: true },
    xyChart: { useMaxWidth: true },
  };
}

let diagramSequence = 0;

export function nextDiagramId(block) {
  diagramSequence += 1;
  let blockId = '';
  try {
    if (block && typeof block.getAttribute === 'function') {
      blockId = block.getAttribute('data-block-id') || '';
    } else if (block && block.dataset && typeof block.dataset.blockId === 'string') {
      blockId = block.dataset.blockId;
    }
  } catch {
    blockId = '';
  }
  const safe = String(blockId)
    .replace(/[^A-Za-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 64);
  return safe ? `mermaid-diagram-${safe}-${diagramSequence}` : `mermaid-diagram-${diagramSequence}`;
}

export function isUnsafeSvgUrl(value) {
  if (typeof value !== 'string') return false;
  const compact = value.replace(/[\u0000-\u0020\u007f]+/g, '').toLowerCase();
  return (
    compact.startsWith('javascript:') ||
    compact.startsWith('vbscript:') ||
    compact.startsWith('data:') ||
    compact.startsWith('file:')
  );
}

function isSafeLocalSvgHref(value) {
  if (typeof value !== 'string') return false;
  const trimmed = value.trim();
  return /^#[A-Za-z0-9_.:-]+$/.test(trimmed);
}

function hasUnsafeCss(text) {
  if (typeof text !== 'string') return false;
  const lower = text.toLowerCase();
  if (
    text.includes('</') ||
    text.includes('\\') ||
    lower.includes('@import') ||
    lower.includes('@font-face') ||
    lower.includes('expression(') ||
    lower.includes('javascript:') ||
    lower.includes('behavior:') ||
    lower.includes('-moz-binding') ||
    // CSS image functions can load external resources without url().
    lower.includes('image-set(') ||
    lower.includes('image(') ||
    lower.includes('cross-fade(')
  ) {
    return true;
  }
  let from = 0;
  for (;;) {
    const start = lower.indexOf('url(', from);
    if (start === -1) break;
    const end = lower.indexOf(')', start + 4);
    if (end === -1) return true;
    const raw = text
      .slice(start + 4, end)
      .trim()
      .replace(/^["']|["']$/g, '')
      .trim();
    if (!raw.startsWith('#') || raw.includes('\\')) return true;
    from = end + 1;
  }
  return false;
}

function hasUnsafeSvgUrlReference(value) {
  if (typeof value !== 'string') return false;
  const lower = value.toLowerCase();
  let from = 0;
  for (;;) {
    const start = lower.indexOf('url(', from);
    if (start === -1) break;
    const end = lower.indexOf(')', start + 4);
    if (end === -1) return true;
    const raw = value
      .slice(start + 4, end)
      .trim()
      .replace(/^["']|["']$/g, '')
      .trim();
    if (!raw.startsWith('#') || raw.includes('\\')) return true;
    from = end + 1;
  }
  return false;
}

// Removes dangerous nodes/attributes from a parsed SVG element tree in place.
// This is defense in depth on top of Mermaid's strict mode sanitizer.
export function sanitizeSvgElement(root) {
  if (!root) return root;
  const elements = [];
  if (typeof root.querySelectorAll === 'function') {
    elements.push(root);
    elements.push(...root.querySelectorAll('*'));
  } else {
    elements.push(root);
  }
  for (const element of elements) {
    if (!element || typeof element !== 'object') continue;
    const tagName = typeof element.tagName === 'string' ? element.tagName.toLowerCase() : '';
    if (FORBIDDEN_SVG_TAGS.has(tagName)) {
      if (typeof element.remove === 'function') element.remove();
      continue;
    }
    if (tagName === 'style') {
      const css = typeof element.textContent === 'string' ? element.textContent : '';
      if (hasUnsafeCss(css) && typeof element.remove === 'function') element.remove();
      continue;
    }
    if (typeof element.getAttributeNames === 'function') {
      for (const name of element.getAttributeNames()) {
        const lower = String(name).toLowerCase();
        const value = element.getAttribute(name);
        if (lower.startsWith('on') || lower === 'srcdoc') {
          element.removeAttribute(name);
          continue;
        }
        if (lower === 'style') {
          if (hasUnsafeCss(value)) element.removeAttribute(name);
          continue;
        }
        if (lower === 'href' || lower === 'xlink:href' || lower.endsWith(':href')) {
          // Links are stripped entirely; other hrefs (for example <use>) may
          // only reference a fragment local to the SVG document.
          if (tagName === 'a' || !isSafeLocalSvgHref(value)) {
            element.removeAttribute(name);
          }
          continue;
        }
        if (lower === 'src' || lower === 'srcdoc') {
          element.removeAttribute(name);
          continue;
        }
        if (hasUnsafeSvgUrlReference(value)) {
          element.removeAttribute(name);
          continue;
        }
        if (isUnsafeSvgUrl(value)) element.removeAttribute(name);
      }
    }
  }
  return root;
}

export function safeErrorMessage(error) {
  const raw =
    error && typeof error.message === 'string'
      ? error.message
      : typeof error === 'string'
        ? error
        : 'render failed';
  const cleaned = raw.replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]+/g, ' ').trim();
  if (cleaned === '') return 'render failed';
  return cleaned.length > 300 ? cleaned.slice(0, 297) + '…' : cleaned;
}

function parseSvgDocument(svgText, doc, ParserImpl) {
  const Parser =
    ParserImpl ||
    (typeof DOMParser === 'function'
      ? DOMParser
      : doc && doc.defaultView && typeof doc.defaultView.DOMParser === 'function'
        ? doc.defaultView.DOMParser
        : null);
  if (Parser) {
    try {
      const parsed = new Parser().parseFromString(svgText, 'image/svg+xml');
      const root = parsed && parsed.documentElement;
      const name = root && typeof root.tagName === 'string' ? root.tagName.toLowerCase() : '';
      if (
        root &&
        name === 'svg' &&
        !(typeof parsed.querySelector === 'function' && parsed.querySelector('parsererror'))
      ) {
        return root;
      }
    } catch {
      // Fall through to the inert template parser below.
    }
  }
  // Fallback for SVG strings that are not strict XML (for example unclosed
  // HTML void elements generated inside strict-sanitized labels) or for fake
  // DOMs in tests. The template is inert until sanitized and inserted.
  if (doc && typeof doc.createElement === 'function') {
    const template = doc.createElement('template');
    if (template && 'innerHTML' in template) {
      template.innerHTML = svgText;
      const svg = template.content && template.content.querySelector
        ? template.content.querySelector('svg')
        : null;
      if (svg) return svg;
    }
  }
  return null;
}

function getSourceElement(block) {
  if (!block || typeof block.querySelector !== 'function') return null;
  return (
    block.querySelector('.mermaid-source code') ||
    block.querySelector('.mermaid-source') ||
    null
  );
}

function getSourceContainer(block) {
  if (!block || typeof block.querySelector !== 'function') return null;
  return block.querySelector('.mermaid-source') || getSourceElement(block);
}

function showBlockError(block, sourceEl, outputEl, error) {
  const message = safeErrorMessage(error);
  if (outputEl) {
    outputEl.hidden = false;
    outputEl.textContent = `Could not render Mermaid diagram: ${message}`;
    if (outputEl.classList && typeof outputEl.classList.add === 'function') {
      outputEl.classList.add('mermaid-error');
    }
  }
  if (sourceEl) sourceEl.hidden = false;
  if (block && block.dataset) {
    block.dataset.mermaidError = 'true';
    delete block.dataset.mermaidRendered;
  }
}

export async function renderMermaidBlocks(root, options = {}) {
  const summary = { total: 0, rendered: 0, failed: 0 };
  if (!root || typeof root.querySelectorAll !== 'function') return summary;
  const blocks = Array.from(root.querySelectorAll(MERMAID_BLOCK_SELECTOR));
  summary.total = blocks.length;
  if (blocks.length === 0) return summary;

  const doc = options.document || (typeof document !== 'undefined' ? document : null);
  const win = options.window || (typeof window !== 'undefined' ? window : null);
  const mermaidApi = options.mermaid;

  if (
    !mermaidApi ||
    typeof mermaidApi.initialize !== 'function' ||
    typeof mermaidApi.render !== 'function'
  ) {
    const error = new Error('Mermaid renderer is unavailable');
    for (const block of blocks) {
      const sourceEl = getSourceContainer(block);
      const outputEl = block.querySelector ? block.querySelector('.mermaid-output') : null;
      showBlockError(block, sourceEl, outputEl, error);
      summary.failed += 1;
    }
    return summary;
  }

  try {
    mermaidApi.initialize(mermaidConfigForTheme(detectDarkTheme(win)));
  } catch (error) {
    for (const block of blocks) {
      const sourceEl = getSourceContainer(block);
      const outputEl = block.querySelector ? block.querySelector('.mermaid-output') : null;
      showBlockError(block, sourceEl, outputEl, error);
      summary.failed += 1;
    }
    return summary;
  }

  for (const block of blocks) {
    const sourceEl = getSourceElement(block);
    const sourceContainer = getSourceContainer(block);
    const outputEl = block.querySelector ? block.querySelector('.mermaid-output') : null;
    const source = sourceEl && typeof sourceEl.textContent === 'string' ? sourceEl.textContent : '';
    if (!outputEl) {
      summary.failed += 1;
      continue;
    }
    const id = nextDiagramId(block);
    try {
      if (source.trim() === '') throw new Error('empty diagram source');
      const result = await mermaidApi.render(id, source);
      const svgText = typeof result === 'string' ? result : result && result.svg;
      if (typeof svgText !== 'string' || svgText.trim() === '') {
        throw new Error('empty diagram output');
      }
      const parsed = parseSvgDocument(svgText, doc, options.DOMParser);
      if (!parsed) throw new Error('invalid diagram output');
      sanitizeSvgElement(parsed);
      const node = doc && typeof doc.importNode === 'function' ? doc.importNode(parsed, true) : parsed;
      if (typeof outputEl.replaceChildren === 'function') outputEl.replaceChildren(node);
      else {
        outputEl.textContent = '';
        if (typeof outputEl.appendChild === 'function') outputEl.appendChild(node);
      }
      outputEl.hidden = false;
      if (outputEl.classList && typeof outputEl.classList.remove === 'function') {
        outputEl.classList.remove('mermaid-error');
      }
      if (sourceContainer) sourceContainer.hidden = true;
      if (block.dataset) {
        block.dataset.mermaidRendered = 'true';
        delete block.dataset.mermaidError;
      }
      if (outputEl.setAttribute) {
        const blockId = block.getAttribute && block.getAttribute('data-block-id');
        if (blockId) outputEl.setAttribute('data-block-id', blockId);
      }
      summary.rendered += 1;
    } catch (error) {
      showBlockError(block, sourceContainer || sourceEl, outputEl, error);
      summary.failed += 1;
    }
  }
  return summary;
}
