// Tiptap/ProseMirror schema for the supported Mobiki subset.
//
// Enabled nodes/marks: doc, paragraph, text, heading (1-3), bold, italic,
// link, wikiLink, bulletList, orderedList, listItem (single paragraph),
// blockquote (single paragraph), codeBlock, horizontalRule, image (block),
// video (block atom), plus undo/redo and a blockId plugin.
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
import { Plugin, PluginKey } from '@tiptap/pm/state';

import {
  isValidBlockId,
  newBlockId,
  validateAssetUrl,
  validateLinkUrl,
  validateWikiTarget,
} from './markdown.js';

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
    return ['a', { href, rel: 'noopener noreferrer' }, 0];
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
    ];
  },

  renderHTML({ node }) {
    const src = node.attrs.src;
    const blockId = node.attrs.blockId;
    const idAttrs = blockId ? { 'data-block-id': blockId } : {};
    if (!validateAssetUrl(src)) {
      return ['div', { ...idAttrs, 'data-invalid-asset': 'true' }];
    }
    return ['video', mergeAttributes({ controls: '', preload: 'metadata', src }, idAttrs)];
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

export function createEditorExtensions() {
  const SingleParagraphListItem = ListItem.extend({ content: 'paragraph' });
  const SingleParagraphBlockquote = Blockquote.extend({ content: 'paragraph' });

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
    BlockId,
  ];
}
