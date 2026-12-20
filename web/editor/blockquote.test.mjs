import test from 'node:test';
import assert from 'node:assert/strict';

import { getSchema } from '@tiptap/core';
import { EditorState, TextSelection } from '@tiptap/pm/state';

import {
  createEditorExtensions,
  planBlockquoteEnter,
} from './schema.js';
import { resolveBlockquoteEnter } from './editor-logic.js';
import {
  ensureBlockIds,
  getTopLevelBlockIds,
  isValidBlockId,
  parseMarkdown,
  serializeMarkdown,
  validateDocument,
} from './markdown.js';

const extensions = createEditorExtensions();
const schema = getSchema(extensions);
const blockIdExtension = extensions.find((extension) => extension.name === 'blockId');
const blockIdPlugins = blockIdExtension.config.addProseMirrorPlugins.call(blockIdExtension);

function loadMarkdown(markdown) {
  const json = parseMarkdown(markdown);
  ensureBlockIds(json);
  return schema.nodeFromJSON(json);
}

function createState(doc, position) {
  return EditorState.create({
    schema,
    doc,
    plugins: blockIdPlugins,
    selection: TextSelection.create(doc, position),
  });
}

function findTextRange(doc, needle) {
  let start = -1;
  doc.descendants((node, pos) => {
    if (start >= 0) return false;
    if (node.isText && node.text && node.text.includes(needle)) {
      start = pos + node.text.indexOf(needle);
    }
    return true;
  });
  assert.ok(start >= 0, `text ${JSON.stringify(needle)} not found`);
  return { start, end: start + needle.length };
}

function applyPlan(state, plan) {
  assert.ok(plan, 'expected an Enter plan');
  return state.applyTransaction(plan.tr).state;
}

function quoteText(node) {
  return node.firstChild ? node.firstChild.textContent : '';
}

test('resolveBlockquoteEnter decides exit vs split only inside blockquotes', () => {
  assert.equal(
    resolveBlockquoteEnter({ inBlockquote: false, atParagraphEnd: true }),
    null,
  );
  assert.equal(
    resolveBlockquoteEnter({ inBlockquote: false, atParagraphEnd: false }),
    null,
  );

  assert.equal(
    resolveBlockquoteEnter({
      inBlockquote: true,
      selectionEmpty: true,
      atParagraphEnd: true,
    }),
    'exit',
  );
  assert.equal(
    resolveBlockquoteEnter({
      inBlockquote: true,
      selectionEmpty: true,
      atParagraphEnd: false,
    }),
    'split',
  );
  assert.equal(
    resolveBlockquoteEnter({
      inBlockquote: true,
      selectionEmpty: false,
      atParagraphEnd: true,
    }),
    'split',
  );
  assert.equal(
    resolveBlockquoteEnter({
      inBlockquote: true,
      selectionEmpty: true,
      atParagraphEnd: false,
      hasModifier: true,
    }),
    'exit',
  );
  assert.equal(
    resolveBlockquoteEnter({
      inBlockquote: true,
      selectionEmpty: false,
      atParagraphEnd: false,
      hasModifier: true,
    }),
    'exit',
  );
});

test('Enter at the end of the last blockquote creates an empty paragraph after it', () => {
  const doc = loadMarkdown('> hello');
  const quote = doc.child(0);
  const quoteId = quote.attrs.blockId;
  assert.ok(isValidBlockId(quoteId));
  const state = createState(doc, 2 + 'hello'.length);

  const plan = planBlockquoteEnter(state);
  assert.equal(plan.action, 'exit');
  const next = applyPlan(state, plan);
  const json = next.doc.toJSON();

  assert.deepEqual(
    json.content.map((block) => block.type),
    ['blockquote', 'paragraph'],
  );
  assert.equal(json.content[0].attrs.blockId, quoteId);
  assert.equal(quoteText(next.doc.child(0)), 'hello');
  assert.equal(next.doc.child(1).textContent, '');

  const newId = json.content[1].attrs.blockId;
  assert.ok(isValidBlockId(newId));
  assert.notEqual(newId, quoteId);

  assert.equal(next.selection.$from.parent.type.name, 'paragraph');
  assert.equal(next.selection.$from.depth, 1);
  assert.equal(next.selection.from, quote.nodeSize + 1);
  assert.equal(validateDocument(json), true);

  const markdown = serializeMarkdown(json);
  assert.match(markdown, /^> hello/m);
  const reparsed = parseMarkdown(markdown);
  assert.deepEqual(
    reparsed.content.map((block) => block.type),
    ['blockquote', 'paragraph'],
  );
});

test('Enter at the end of a middle blockquote inserts the paragraph before the next block', () => {
  const doc = loadMarkdown('before\n\n> quoted\n\nafter');
  const beforeIds = getTopLevelBlockIds(doc.toJSON());
  assert.equal(beforeIds.length, 3);
  const quote = doc.child(1);
  const quoteId = quote.attrs.blockId;
  const range = findTextRange(doc, 'quoted');
  const state = createState(doc, range.end);

  const next = applyPlan(state, planBlockquoteEnter(state));
  const json = next.doc.toJSON();

  assert.deepEqual(
    json.content.map((block) => block.type),
    ['paragraph', 'blockquote', 'paragraph', 'paragraph'],
  );
  assert.equal(json.content[0].attrs.blockId, beforeIds[0]);
  assert.equal(json.content[1].attrs.blockId, quoteId);
  assert.equal(quoteText(next.doc.child(1)), 'quoted');
  assert.equal(json.content[3].attrs.blockId, beforeIds[2]);
  assert.equal(next.doc.child(3).textContent, 'after');

  const newId = json.content[2].attrs.blockId;
  assert.ok(isValidBlockId(newId));
  assert.ok(!beforeIds.includes(newId));
  assert.equal(json.content[2].content, undefined);
  assert.equal(next.selection.$from.parent.type.name, 'paragraph');
  assert.equal(next.selection.$from.depth, 1);
  assert.equal(next.selection.$from.parentOffset, 0);
  assert.equal(next.selection.$from.index(0), 2);
});

test('Enter in an empty blockquote exits to a paragraph after it', () => {
  const json = {
    type: 'doc',
    content: [
      {
        type: 'blockquote',
        attrs: {},
        content: [{ type: 'paragraph' }],
      },
    ],
  };
  ensureBlockIds(json);
  const quoteId = json.content[0].attrs.blockId;
  const doc = schema.nodeFromJSON(json);
  const state = createState(doc, 2);

  const plan = planBlockquoteEnter(state);
  assert.equal(plan.action, 'exit');
  assert.ok(!plan.tr.doc.textContent);
  const next = state.applyTransaction(plan.tr).state;
  const nextJson = next.doc.toJSON();

  assert.deepEqual(
    nextJson.content.map((block) => block.type),
    ['blockquote', 'paragraph'],
  );
  assert.equal(nextJson.content[0].attrs.blockId, quoteId);
  assert.equal(quoteText(next.doc.child(0)), '');
  assert.ok(isValidBlockId(nextJson.content[1].attrs.blockId));
  assert.notEqual(nextJson.content[1].attrs.blockId, quoteId);
  assert.equal(next.selection.$from.parent.type.name, 'paragraph');
  assert.equal(next.selection.from, doc.child(0).nodeSize + 1);
});

test('Mod/Ctrl+Enter in the middle of a quote exits without changing its text', () => {
  const doc = loadMarkdown('before\n\n> hello world\n\nafter');
  const beforeIds = getTopLevelBlockIds(doc.toJSON());
  const range = findTextRange(doc, 'hello');
  const state = createState(doc, range.end);

  const plan = planBlockquoteEnter(state, { modifier: true });
  assert.equal(plan.action, 'exit');
  const next = applyPlan(state, plan);
  const json = next.doc.toJSON();

  assert.deepEqual(
    json.content.map((block) => block.type),
    ['paragraph', 'blockquote', 'paragraph', 'paragraph'],
  );
  assert.equal(quoteText(next.doc.child(1)), 'hello world');
  assert.equal(json.content[1].attrs.blockId, beforeIds[1]);
  assert.equal(json.content[3].attrs.blockId, beforeIds[2]);
  assert.ok(isValidBlockId(json.content[2].attrs.blockId));
  assert.notEqual(json.content[2].attrs.blockId, beforeIds[1]);
  assert.equal(next.selection.$from.parent.type.name, 'paragraph');
  assert.equal(next.doc.child(2).textContent, '');
});

test('Enter in the middle of a quote splits it into two quotes preserving content and IDs', () => {
  const doc = loadMarkdown('before\n\n> hello world\n\nafter');
  const beforeIds = getTopLevelBlockIds(doc.toJSON());
  const range = findTextRange(doc, 'hello');
  const state = createState(doc, range.end);

  const plan = planBlockquoteEnter(state);
  assert.equal(plan.action, 'split');
  const next = applyPlan(state, plan);
  const json = next.doc.toJSON();

  assert.deepEqual(
    json.content.map((block) => block.type),
    ['paragraph', 'blockquote', 'blockquote', 'paragraph'],
  );
  assert.equal(json.content[0].attrs.blockId, beforeIds[0]);
  assert.equal(json.content[1].attrs.blockId, beforeIds[1]);
  assert.equal(json.content[3].attrs.blockId, beforeIds[2]);

  const secondQuoteId = json.content[2].attrs.blockId;
  assert.ok(isValidBlockId(secondQuoteId));
  assert.ok(!beforeIds.includes(secondQuoteId));

  assert.equal(quoteText(next.doc.child(1)), 'hello');
  assert.equal(quoteText(next.doc.child(2)), ' world');
  assert.equal(quoteText(next.doc.child(1)) + quoteText(next.doc.child(2)), 'hello world');

  assert.equal(next.selection.$from.parent.type.name, 'paragraph');
  assert.equal(next.selection.$from.depth, 2);
  assert.equal(next.selection.$from.parentOffset, 0);
  assert.equal(next.selection.$from.index(0), 2);
  assert.equal(next.selection.$from.start(), doc.child(0).nodeSize + next.doc.child(1).nodeSize + 2);

  const markdown = serializeMarkdown(json);
  assert.match(markdown, /^> hello$/m);
  assert.match(markdown, /^>  world$/m);
  const reparsed = parseMarkdown(markdown);
  assert.deepEqual(
    reparsed.content.filter((block) => block.type === 'blockquote').map((block) => block.content[0].content[0].text),
    ['hello', ' world'],
  );
});

test('Enter at the start of a quote still splits without losing text', () => {
  const doc = loadMarkdown('> hello');
  const range = findTextRange(doc, 'hello');
  const state = createState(doc, range.start);

  const next = applyPlan(state, planBlockquoteEnter(state));
  const json = next.doc.toJSON();

  assert.deepEqual(
    json.content.map((block) => block.type),
    ['blockquote', 'blockquote'],
  );
  assert.equal(quoteText(next.doc.child(0)), '');
  assert.equal(quoteText(next.doc.child(1)), 'hello');
  assert.equal(next.selection.$from.parent.type.name, 'paragraph');
  assert.equal(next.selection.$from.parentOffset, 0);
});

test('Enter in other block types is left to the default behavior', () => {
  const paragraphDoc = loadMarkdown('plain text');
  const paragraphState = createState(paragraphDoc, paragraphDoc.content.size - 1);
  assert.equal(planBlockquoteEnter(paragraphState), null);

  const headingDoc = loadMarkdown('# Heading');
  const headingState = createState(headingDoc, headingDoc.content.size - 1);
  assert.equal(planBlockquoteEnter(headingState), null);
});

test('blockquote extension registers Enter shortcuts and keeps parent shortcuts', () => {
  const blockquoteExtension = extensions.find((extension) => extension.name === 'blockquote');
  const parentShortcuts = {
    Backspace: () => false,
    'Mod-Shift-b': () => false,
  };
  const shortcuts = blockquoteExtension.config.addKeyboardShortcuts.call({
    parent: () => parentShortcuts,
    editor: null,
  });

  assert.equal(shortcuts.Backspace, parentShortcuts.Backspace);
  assert.equal(shortcuts['Mod-Shift-b'], parentShortcuts['Mod-Shift-b']);
  assert.equal(typeof shortcuts.Enter, 'function');
  assert.equal(typeof shortcuts['Mod-Enter'], 'function');
  assert.equal(typeof shortcuts['Ctrl-Enter'], 'function');

  const doc = loadMarkdown('> hello world');
  const range = findTextRange(doc, 'hello');
  const state = createState(doc, range.end);
  let dispatched = null;
  const fakeEditor = {
    state,
    view: {
      dispatch(tr) {
        dispatched = tr;
      },
    },
  };

  assert.equal(shortcuts.Enter({ editor: fakeEditor }), true);
  assert.ok(dispatched);
  assert.deepEqual(
    dispatched.doc.toJSON().content.map((block) => block.type),
    ['blockquote', 'blockquote'],
  );

  let exitDispatched = null;
  const exitEditor = {
    state,
    view: {
      dispatch(tr) {
        exitDispatched = tr;
      },
    },
  };
  assert.equal(shortcuts['Mod-Enter']({ editor: exitEditor }), true);
  assert.deepEqual(
    exitDispatched.doc.toJSON().content.map((block) => block.type),
    ['blockquote', 'paragraph'],
  );

  const paragraphDoc = loadMarkdown('plain');
  const outsideState = createState(paragraphDoc, paragraphDoc.content.size - 1);
  assert.equal(
    shortcuts.Enter({
      editor: { state: outsideState, view: { dispatch() {} } },
    }),
    false,
  );
});
