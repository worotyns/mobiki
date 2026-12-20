import test from 'node:test';
import assert from 'node:assert/strict';

import { createTranslator, pageTranslator, readPageI18n } from './i18n.js';
import {
  describeHttpError,
  describeUploadError,
  formatLockStatus,
  formatSavedStatus,
  planUploadedAssetInsertion,
  planVideoInsertion,
  runAssetUpload,
} from './editor-logic.js';

test('createTranslator resolves keys, falls back and interpolates safely', () => {
  const t = createTranslator({
    'js.editor.saving': 'Zapisywanie…',
    'js.editor.saved_at': 'Zapisano {time}',
    'js.editor.greeting': 'Cześć {name}, {missing}',
  });
  assert.equal(t('js.editor.saving', 'Saving…'), 'Zapisywanie…');
  assert.equal(t('js.editor.saved_at', 'Saved {time}', { time: '12:00' }), 'Zapisano 12:00');
  assert.equal(t('js.editor.greeting', 'Hi {name}'), 'Cześć {name}, {missing}');
  assert.equal(t('js.editor.greeting', 'Hi {name}', { name: 'Ala' }), 'Cześć Ala, {missing}');
  assert.equal(t('missing.key', 'Fallback'), 'Fallback');
  assert.equal(t('missing.key', undefined), 'missing.key');
  assert.equal(t('js.editor.saved_at', 'Saved {time}', { time: '<script>' }), 'Zapisano <script>');
});

test('readPageI18n reads escaped JSON and tolerates missing or hostile values', () => {
  const el = { textContent: JSON.stringify({ 'js.app.reindex_done': 'Indeksy przebudowane.' }) };
  const doc = { getElementById: (id) => (id === 'i18n' ? el : null) };
  assert.deepEqual(readPageI18n(doc), { 'js.app.reindex_done': 'Indeksy przebudowane.' });
  assert.equal(pageTranslator(doc)('js.app.reindex_done', 'Indexes rebuilt.'), 'Indeksy przebudowane.');
  assert.deepEqual(readPageI18n({ getElementById: () => null }), {});
  assert.deepEqual(readPageI18n({ getElementById: () => ({ textContent: '{bad json' }) }), {});
  assert.deepEqual(readPageI18n({ getElementById: () => ({ textContent: '["array"]' }) }), {});
  assert.deepEqual(readPageI18n(null), {});
});

test('editor helpers accept translator and localize visible messages', async () => {
  const t = createTranslator({
    'js.editor.session_expired': 'Sesja wygasła — zaloguj się ponownie',
    'js.editor.uploading': 'Przesyłanie {name}…',
    'js.editor.processing': 'Przetwarzanie {name}…',
    'js.editor.uploaded': 'Przesłano {name}',
    'js.editor.file_too_large': 'Plik zbyt duży (413)',
    'js.editor.draft_conflict': 'Konflikt szkicu — odśwież stronę',
    'js.editor.saved_at': 'Zapisano {time}',
    'js.editor.lock_until': 'Blokada aktywna do {time}',
    'js.editor.invalid_video_url': 'Nieprawidłowy adres URL wideo',
    'js.editor.upload_not_image': 'Przesłany plik nie jest obrazem',
  });
  assert.equal(describeHttpError(401, {}, t), 'Sesja wygasła — zaloguj się ponownie');
  assert.equal(describeHttpError(413, {}, t), 'Plik zbyt duży (413)');
  assert.equal(describeHttpError(409, {}, t), 'Konflikt szkicu — odśwież stronę');
  assert.equal(planVideoInsertion('javascript:alert(1)', t('js.editor.invalid_video_url', 'x')).error, 'Nieprawidłowy adres URL wideo');
  assert.throws(
    () => planUploadedAssetInsertion('image', { name: 'x' }, { url: '/assets/asset-x', kind: 'video' }, t),
    /Przesłany plik nie jest obrazem/,
  );
  assert.match(formatSavedStatus({ updated_at: '2026-01-01T12:00:00Z' }, t), /^Zapisano /);
  assert.match(formatLockStatus('2026-01-01T12:00:00Z', '', t), /^Blokada aktywna do /);
  assert.equal(describeUploadError({ status: 413 }, t), 'Plik zbyt duży (413)');

  const statuses = [];
  const result = await runAssetUpload({
    kind: 'image',
    file: { name: 'pic.png' },
    upload: async (_file, onStatus) => {
      onStatus('processing');
      return { url: '/assets/asset-image123456', kind: 'image' };
    },
    insertContent: () => {},
    setStatus: (text, state) => statuses.push({ text, state }),
    t,
  });
  assert.equal(result.kind, 'uploaded');
  assert.deepEqual(statuses.map((s) => s.text), [
    'Przesyłanie pic.png…',
    'Przetwarzanie pic.png…',
    'Przesłano pic.png',
  ]);
});
