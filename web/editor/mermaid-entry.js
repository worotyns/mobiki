// Entry point for the lazy-loaded Mermaid bundle. Only loaded by app.js on
// pages that actually contain .mermaid-block elements.

import mermaid from 'mermaid';

import {
  MERMAID_BLOCK_SELECTOR,
  detectDarkTheme,
  mermaidConfigForTheme,
  nextDiagramId,
  renderMermaidBlocks,
  sanitizeSvgElement,
} from './mermaid-logic.js';

export function renderAll(root, options = {}) {
  const target = root || (typeof document !== 'undefined' ? document : null);
  return renderMermaidBlocks(target, {
    ...options,
    mermaid,
    document: options.document || (typeof document !== 'undefined' ? document : null),
    window: options.window || (typeof window !== 'undefined' ? window : null),
  });
}

export {
  MERMAID_BLOCK_SELECTOR,
  detectDarkTheme,
  mermaidConfigForTheme,
  nextDiagramId,
  renderMermaidBlocks,
  sanitizeSvgElement,
};

export default { renderAll };
