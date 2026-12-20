// Tiptap/ProseMirror schema for the supported Mobiki subset.
//
// Enabled nodes/marks: doc, paragraph, text, heading (1-3), bold, italic,
// link, wikiLink, bulletList, orderedList, listItem (single paragraph),
// blockquote (single paragraph), codeBlock, horizontalRule, image (block),
// video (block atom), table (rows/cells, single paragraph per cell), plus
// undo/redo and a blockId plugin.
//
// Disabled from StarterKit: strike, underline, inline code, hardBreak, link
// (replaced by our validating Link), blockquote/list defaults (replaced by
// single-paragraph variants) and trailingNode.

import { Extension, Mark, Node, mergeAttributes } from '@tiptap/core';
import StarterKit from '@tiptap/starter-kit';
import Link from '@tiptap/extension-link';
import Image from '@tiptap/extension-image';
import { BulletList, OrderedList, ListItem } from '@tiptap/extension-list';
import Blockquote from '@tiptap/extension-blockquote';
import { Table, TableRow, TableCell, TableHeader } from '@tiptap/extension-table';
import { Plugin, PluginKey, TextSelection } from '@tiptap/pm/state';

import {
  VIDEO_EMBED_SANDBOX,
  isValidBlockId,
  newBlockId,
  validateAssetUrl,
  validateLinkUrl,
  validateWikiTarget,
  videoEmbedInfo,
} from './markdown.js';
import { resolveBlockquoteEnter } from './editor-logic.js';

export const BLOCK_ID_TYPES = [
  'paragraph',
  'heading',
  'bulletList',
  'orderedList',
  'blockquote',
  'codeBlock',
  'horizontalRule',
  'image',
  'video',
  'table',
];

export const WikiLink = Mark.create({
  name: 'wikiLink',
  inclusive: false,
  excludes: 'link',

  addAttributes() {
    return {
      target: {
        default: '',
        parseHTML: (element) => {
          const dataTarget = element.getAttribute('data-target');
          if (dataTarget) return dataTarget;
          const href = element.getAttribute('href') || '';
          if (href.startsWith('/') && !href.startsWith('//')) return href.slice(1);
          return href;
        },
        renderHTML: () => ({}),
      },
    };
  },

  parseHTML() {
    return [
      {
        tag: 'a[data-wiki-link]',
        getAttrs: (element) => {
          const href = element.getAttribute('href') || '';
          const target =
            element.getAttribute('data-target') ||
            (href.startsWith('/') && !href.startsWith('//') ? href.slice(1) : href);
          return validateWikiTarget(target) ? null : false;
        },
      },
    ];
  },

  renderHTML({ mark }) {
    const target = mark.attrs && typeof mark.attrs.target === 'string' ? mark.attrs.target : '';
    if (!validateWikiTarget(target)) {
      return ['span', { 'data-invalid-wiki-link': 'true' }, 0];
    }
    return ['a', { href: '/' + target, 'data-wiki-link': '' }, 0];
  },
});

const MobikiLink = Link.extend({
  excludes: 'wikiLink',

  renderHTML({ HTMLAttributes }) {
    const href = typeof HTMLAttributes.href === 'string' ? HTMLAttributes.href : '';
    if (!validateLinkUrl(href)) {
      return ['span', { 'data-invalid-link': 'true' }, 0];
    }
    const attrs = { href, rel: 'noopener noreferrer' };
    if (/^https?:\/\//i.test(href)) attrs.class = 'external-link';
    return ['a', attrs, 0];
  },
}).configure({
  openOnClick: false,
  autolink: true,
  linkOnPaste: false,
  defaultProtocol: 'https',
  isAllowedUri: (url) => validateLinkUrl(url),
  shouldAutoLink: (url) => validateLinkUrl(url),
  HTMLAttributes: {
    rel: 'noopener noreferrer',
    target: null,
  },
});

const AssetImage = Image.extend({
  addAttributes() {
    return {
      src: {
        default: null,
        parseHTML: (element) => element.getAttribute('src'),
        renderHTML: (attributes) => (attributes.src ? { src: attributes.src } : {}),
      },
      alt: {
        default: null,
        parseHTML: (element) => element.getAttribute('alt'),
        renderHTML: (attributes) => (attributes.alt ? { alt: attributes.alt } : {}),
      },
    };
  },

  parseHTML() {
    return [
      {
        tag: 'img[src]',
        getAttrs: (element) => {
          const src = element.getAttribute('src');
          return validateAssetUrl(src) ? null : false;
        },
      },
    ];
  },

  renderHTML({ node }) {
    const src = node.attrs.src;
    const alt = node.attrs.alt === null || node.attrs.alt === undefined ? '' : String(node.attrs.alt);
    const blockId = node.attrs.blockId;
    const idAttrs = blockId ? { 'data-block-id': blockId } : {};
    if (!validateAssetUrl(src)) {
      return [
        'span',
        { ...idAttrs, 'data-invalid-asset': 'true', title: alt },
        alt || '[invalid image]',
      ];
    }
    return ['img', mergeAttributes({ src, alt }, idAttrs)];
  },
}).configure({
  inline: false,
  allowBase64: false,
});

export const Video = Node.create({
  name: 'video',
  group: 'block',
  atom: true,
  selectable: true,
  draggable: true,

  addAttributes() {
    return {
      src: {
        default: null,
        parseHTML: (element) => element.getAttribute('src'),
        renderHTML: (attributes) => (attributes.src ? { src: attributes.src } : {}),
      },
    };
  },

  parseHTML() {
    return [
      {
        tag: 'video[src]',
        getAttrs: (element) => {
          const src = element.getAttribute('src');
          return validateAssetUrl(src) ? null : false;
        },
      },
      {
        tag: 'iframe[src]',
        getAttrs: (element) => {
          const src = element.getAttribute('src');
          return videoEmbedInfo(src) ? null : false;
        },
      },
    ];
  },

  renderHTML({ node }) {
    const src = node.attrs.src;
    const blockId = node.attrs.blockId;
    const idAttrs = blockId ? { 'data-block-id': blockId } : {};
    if (validateAssetUrl(src)) {
      return ['video', mergeAttributes({ controls: '', preload: 'metadata', src }, idAttrs)];
    }
    const embed = videoEmbedInfo(src);
    if (embed) {
      return [
        'iframe',
        mergeAttributes(
          {
            src: embed.src,
            title: embed.title,
            loading: 'lazy',
            referrerpolicy: 'strict-origin-when-cross-origin',
            sandbox: VIDEO_EMBED_SANDBOX,
            allowfullscreen: '',
            'data-provider': embed.provider,
          },
          idAttrs,
        ),
      ];
    }
    return ['div', { ...idAttrs, 'data-invalid-video': 'true' }];
  },
});

export const BlockId = Extension.create({
  name: 'blockId',

  addGlobalAttributes() {
    return [
      {
        types: BLOCK_ID_TYPES,
        attributes: {
          blockId: {
            default: null,
            parseHTML: (element) => element.getAttribute('data-block-id'),
            renderHTML: (attributes) => {
              if (!attributes.blockId) return {};
              return { 'data-block-id': attributes.blockId };
            },
          },
        },
      },
    ];
  },

  addProseMirrorPlugins() {
    return [
      new Plugin({
        key: new PluginKey('mobikiBlockIds'),
        appendTransaction(transactions, _oldState, newState) {
          if (!transactions.some((tr) => tr.docChanged)) return null;

          const reserved = new Set();
          newState.doc.forEach((node) => {
            const id = node.attrs && node.attrs.blockId;
            if (isValidBlockId(id)) reserved.add(id);
          });

          const seen = new Set();
          const updates = [];
          newState.doc.forEach((node, offset) => {
            const id = node.attrs && node.attrs.blockId;
            if (isValidBlockId(id) && !seen.has(id)) {
              seen.add(id);
              return;
            }
            let next;
            do {
              next = newBlockId();
            } while (reserved.has(next) || seen.has(next));
            reserved.add(next);
            seen.add(next);
            updates.push({ offset, attrs: node.attrs || {}, id: next });
          });
          if (updates.length === 0) return null;

          const tr = newState.tr;
          for (const update of updates) {
            tr.setNodeMarkup(update.offset, undefined, {
              ...update.attrs,
              blockId: update.id,
            });
          }
          return tr;
        },
      }),
    ];
  },
});

// Plans Enter inside a single-paragraph blockquote without touching the DOM.
// Returns null when not in a blockquote (or when the selection is not a text
// selection), otherwise { action: 'exit' | 'split', tr }.
//
// 'exit' inserts a fresh empty paragraph immediately after the blockquote and
// places the caret inside it; the quote's content and blockId stay untouched.
// 'split' replaces the quote with two blockquotes at the caret. The first keeps
// the original blockId, the second gets blockId null and is assigned a fresh
// stable id by the BlockId plugin's appendTransaction. The caret goes to the
// start of the second quote's paragraph.
export function planBlockquoteEnter(state, { modifier = false } = {}) {
  const selection = state.selection;
  if (!(selection instanceof TextSelection)) return null;
  const { $from, $to } = selection;

  let quoteDepth = -1;
  for (let depth = $from.depth; depth > 0; depth -= 1) {
    if ($from.node(depth).type.name === 'blockquote') {
      quoteDepth = depth;
      break;
    }
  }
  if (quoteDepth < 0) return null;
  if ($from.depth !== quoteDepth + 1) return null;

  const paragraph = $from.parent;
  if (!paragraph || paragraph.type.name !== 'paragraph') return null;

  const action = resolveBlockquoteEnter({
    inBlockquote: true,
    selectionEmpty: selection.empty,
    atParagraphEnd:
      selection.empty &&
      $from.parentOffset >= paragraph.content.size,
    hasModifier: Boolean(modifier),
  });
  if (!action) return null;

  const makeParagraphAfterQuote = () => {
    const tr = state.tr;
    const insertPos = $from.after(quoteDepth);
    const emptyParagraph = state.schema.nodes.paragraph.create();
    tr.insert(insertPos, emptyParagraph);
    tr.setSelection(TextSelection.create(tr.doc, insertPos + 1));
    tr.scrollIntoView();
    return { action: 'exit', tr };
  };

  if (action === 'exit') return makeParagraphAfterQuote();
  // A selection spanning multiple blocks: leave the quote without deleting any
  // content instead of attempting a cross-block split.
  if (!selection.empty && !$from.sameParent($to)) {
    return makeParagraphAfterQuote();
  }

  const blockquote = $from.node(quoteDepth);
  const quoteStart = $from.before(quoteDepth);
  const quoteEnd = $from.after(quoteDepth);
  const fromOffset = $from.parentOffset;
  const toOffset = selection.empty ? $from.parentOffset : $to.parentOffset;
  const before = paragraph.content.cut(0, fromOffset);
  const after = paragraph.content.cut(toOffset);

  const firstParagraph = paragraph.type.create(paragraph.attrs, before, null);
  const secondParagraph = paragraph.type.create(
    { ...paragraph.attrs, blockId: null },
    after,
    null,
  );
  const firstQuote = blockquote.type.create(blockquote.attrs, firstParagraph, null);
  const secondQuote = blockquote.type.create(
    { ...blockquote.attrs, blockId: null },
    secondParagraph,
    null,
  );

  const tr = state.tr;
  tr.replaceWith(quoteStart, quoteEnd, [firstQuote, secondQuote]);
  const secondQuoteStart = quoteStart + firstQuote.nodeSize;
  tr.setSelection(TextSelection.create(tr.doc, secondQuoteStart + 2));
  tr.scrollIntoView();
  return { action: 'split', tr };
}

export function createEditorExtensions() {
  const SingleParagraphListItem = ListItem.extend({ content: 'paragraph' });
  const SingleParagraphBlockquote = Blockquote.extend({
    content: 'paragraph',

    addKeyboardShortcuts() {
      const parentShortcuts = this.parent ? this.parent() : {};
      const enter = (modifier) => ({ editor }) => {
        if (!editor || !editor.state || !editor.view) return false;
        const plan = planBlockquoteEnter(editor.state, { modifier });
        if (!plan) return false;
        editor.view.dispatch(plan.tr);
        return true;
      };
      return {
        ...parentShortcuts,
        Enter: enter(false),
        'Mod-Enter': enter(true),
        'Ctrl-Enter': enter(true),
      };
    },
  });

  return [
    StarterKit.configure({
      bold: {},
      italic: {},
      document: {},
      paragraph: {},
      text: {},
      heading: { levels: [1, 2, 3] },
      codeBlock: {},
      horizontalRule: {},
      undoRedo: {},
      // Unsupported / replaced extensions:
      code: false,
      hardBreak: false,
      strike: false,
      underline: false,
      link: false,
      blockquote: false,
      bulletList: false,
      orderedList: false,
      listItem: false,
      trailingNode: false,
    }),
    SingleParagraphBlockquote,
    BulletList,
    OrderedList,
    SingleParagraphListItem,
    MobikiLink,
    AssetImage,
    WikiLink,
    Video,
    Table.configure({
      resizable: false,
      renderWrapper: true,
      lastColumnResizable: false,
      allowTableNodeSelection: true,
    }),
    TableRow,
    TableCell,
    TableHeader,
    BlockId,
  ];
}
