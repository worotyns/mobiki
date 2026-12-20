import test from 'node:test';
import assert from 'node:assert/strict';

import {
  ApiError,
  createEditorApi,
  createSaveQueue,
} from './client.js';
import { normalizeConfig } from './editor-logic.js';

const tick = () => new Promise((resolve) => setImmediate(resolve));

function makeConfig(overrides = {}) {
  return normalizeConfig({
    pageId: 'page-abcdef',
    path: 'getting-started',
    token: 'lock-token',
    draftVersion: 1,
    expectedRevision: 0,
    title: 'Getting started',
    tags: ['tag'],
    content: '',
    csrfToken: 'csrf-token',
    autosaveDebounceMs: 100,
    heartbeatIntervalMs: 60000,
    endpoints: {
      draft: '/api/draft',
      publish: '/api/publish',
      heartbeat: '/api/heartbeat',
      assets: '/api/assets',
    },
    ...overrides,
  });
}

function jsonResponse(status, body) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

test('saveDraft sends exact field names, CSRF header and returns parsed JSON', async () => {
  const requests = [];
  const api = createEditorApi({
    config: makeConfig(),
    fetchImpl: async (url, options) => {
      requests.push({ url, options });
      return jsonResponse(200, {
        draft_version: 2,
        expires_at: '2026-01-01T12:10:00Z',
        updated_at: '2026-01-01T12:00:00Z',
      });
    },
  });
  const result = await api.saveDraft({
    title: 'Title',
    tags: ['a', 'b'],
    content: 'Hi\n',
    blockIds: ['block-1'],
    baseDraftVersion: 1,
  });
  assert.equal(result.draft_version, 2);
  assert.equal(requests.length, 1);
  assert.equal(requests[0].url, '/api/draft');
  assert.equal(requests[0].options.method, 'POST');
  assert.equal(requests[0].options.credentials, 'same-origin');
  assert.equal(requests[0].options.headers['X-CSRF-Token'], 'csrf-token');
  assert.equal(requests[0].options.headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(requests[0].options.body), {
    page_id: 'page-abcdef',
    token: 'lock-token',
    base_draft_version: 1,
    title: 'Title',
    tags: ['a', 'b'],
    content: 'Hi\n',
    block_ids: ['block-1'],
  });
});

test('publish and heartbeat send the documented payloads', async () => {
  const requests = [];
  const api = createEditorApi({
    config: makeConfig({ expectedRevision: 4 }),
    fetchImpl: async (url, options) => {
      requests.push({ url, options });
      if (url === '/api/publish') {
        return jsonResponse(200, { revision: 5, url: '/getting-started', redirect: '/getting-started' });
      }
      return jsonResponse(200, { expires_at: '2026-01-01T12:10:00Z' });
    },
  });
  await api.publish({
    title: 'T',
    tags: ['x'],
    content: 'C\n',
    blockIds: ['block-a', 'block-b'],
    expectedRevision: 4,
    draftVersion: 7,
  });
  await api.heartbeat();
  assert.deepEqual(JSON.parse(requests[0].options.body), {
    page_id: 'page-abcdef',
    token: 'lock-token',
    expected_revision: 4,
    draft_version: 7,
    title: 'T',
    tags: ['x'],
    content: 'C\n',
    block_ids: ['block-a', 'block-b'],
  });
  assert.deepEqual(JSON.parse(requests[1].options.body), {
    page_id: 'page-abcdef',
    token: 'lock-token',
  });
  assert.equal(requests[1].url, '/api/heartbeat');
  assert.equal(requests[1].options.headers['X-CSRF-Token'], 'csrf-token');
});

test('saveDraft and publish omit block_ids only when callers do not supply them', async () => {
  const requests = [];
  const api = createEditorApi({
    config: makeConfig(),
    fetchImpl: async (url, options) => {
      requests.push({ url, options });
      return jsonResponse(200, { draft_version: 2, redirect: '/' });
    },
  });
  await api.saveDraft({ title: 'T', tags: [], content: 'C\n', baseDraftVersion: 1 });
  await api.publish({
    title: 'T',
    tags: [],
    content: 'C\n',
    expectedRevision: 1,
    draftVersion: 2,
  });
  for (const request of requests) {
    const body = JSON.parse(request.options.body);
    assert.equal(Object.prototype.hasOwnProperty.call(body, 'block_ids'), false);
  }
});

test('uploadAsset posts multipart FormData with CSRF and no manual Content-Type', async () => {
  const requests = [];
  const api = createEditorApi({
    config: makeConfig(),
    fetchImpl: async (url, options) => {
      requests.push({ url, options });
      return jsonResponse(201, {
        id: 'asset-abcdef123456',
        url: '/assets/asset-abcdef123456',
        kind: 'image',
        content_type: 'image/png',
        size: 4,
      });
    },
  });
  const file = new File(['abcd'], 'pic.png', { type: 'image/png' });
  const result = await api.uploadAsset(file);
  assert.equal(result.url, '/assets/asset-abcdef123456');
  assert.equal(requests[0].url, '/api/assets');
  assert.equal(requests[0].options.headers['X-CSRF-Token'], 'csrf-token');
  assert.equal(requests[0].options.headers['Content-Type'], undefined);
  assert.ok(requests[0].options.body instanceof FormData);
  const uploaded = requests[0].options.body.get('file');
  assert.equal(uploaded.name, 'pic.png');
  assert.equal(await uploaded.text(), 'abcd');
});

test('uploadAsset polls 202 job status until ready with bounded backoff', async () => {
  const requests = [];
  const delays = [];
  const stages = [];
  const asset = {
    id: 'asset-abcdef123456',
    url: '/assets/asset-abcdef123456',
    kind: 'video',
    content_type: 'video/webm',
    size: 10,
  };
  let poll = 0;
  const api = createEditorApi({
    config: makeConfig(),
    sleepFn: async (ms) => {
      delays.push(ms);
    },
    fetchImpl: async (url, options) => {
      requests.push({ url, options });
      if (options.method === 'POST') {
        return jsonResponse(202, {
          id: 'job-abcdef1234567890abcdef12',
          status: 'pending',
          status_url: '/api/assets/uploads/job-abcdef1234567890abcdef12',
        });
      }
      poll += 1;
      if (poll === 1) {
        return jsonResponse(200, { id: 'job-abcdef1234567890abcdef12', status: 'pending' });
      }
      if (poll === 2) {
        return jsonResponse(200, { id: 'job-abcdef1234567890abcdef12', status: 'processing' });
      }
      return jsonResponse(200, {
        id: 'job-abcdef1234567890abcdef12',
        status: 'ready',
        asset,
      });
    },
  });
  const result = await api.uploadAsset(new File(['webm'], 'clip.webm', { type: 'video/webm' }), {
    onStatus: (status) => stages.push(status),
  });
  assert.deepEqual(result, asset);
  assert.equal(requests.length, 4);
  assert.equal(requests[0].options.method, 'POST');
  assert.equal(requests[0].options.headers['X-CSRF-Token'], 'csrf-token');
  for (const request of requests.slice(1)) {
    assert.equal(request.url, '/api/assets/uploads/job-abcdef1234567890abcdef12');
    assert.equal(request.options.method, 'GET');
    assert.equal(request.options.credentials, 'same-origin');
    assert.equal(request.options.headers['X-CSRF-Token'], undefined);
  }
  assert.deepEqual(delays, [500, 1000]);
  assert.equal(stages[0], 'processing');
  assert.ok(stages.includes('pending'));
});

test('uploadAsset rejects 202 job error responses with readable messages', async () => {
  const api = createEditorApi({
    config: makeConfig(),
    sleepFn: async () => {},
    fetchImpl: async (url, options) => {
      if (options.method === 'POST') {
        return jsonResponse(202, {
          id: 'job-abcdef1234567890abcdef12',
          status: 'pending',
          status_url: '/api/assets/uploads/job-abcdef1234567890abcdef12',
        });
      }
      return jsonResponse(200, {
        id: 'job-abcdef1234567890abcdef12',
        status: 'error',
        error: 'Unsupported file type',
        code: 'unsupported_media_type',
      });
    },
  });
  await assert.rejects(
    () => api.uploadAsset(new File(['x'], 'x.html')),
    (error) => {
      assert.ok(error instanceof ApiError);
      assert.equal(error.message, 'Unsupported file type');
      assert.equal(error.code, 'unsupported_media_type');
      return true;
    },
  );
});

test('uploadAsset times out while polling a pending job', async () => {
  let now = 0;
  let polls = 0;
  const api = createEditorApi({
    config: makeConfig(),
    uploadTimeoutMs: 1000,
    pollInitialDelayMs: 500,
    pollMaxDelayMs: 500,
    nowFn: () => now,
    sleepFn: async (ms) => {
      now += ms;
    },
    fetchImpl: async (url, options) => {
      if (options.method === 'POST') {
        return jsonResponse(202, {
          id: 'job-abcdef1234567890abcdef12',
          status: 'pending',
          status_url: '/api/assets/uploads/job-abcdef1234567890abcdef12',
        });
      }
      polls += 1;
      return jsonResponse(200, { id: 'job-abcdef1234567890abcdef12', status: 'pending' });
    },
  });
  await assert.rejects(
    () => api.uploadAsset(new File(['x'], 'x.png')),
    /timed out/i,
  );
  assert.equal(polls, 2);
});

test('uploadAsset maps 413 responses and expired job status polls', async () => {
  const api413 = createEditorApi({
    config: makeConfig(),
    fetchImpl: async () =>
      jsonResponse(413, { error: 'File too large', code: 'too_large' }),
  });
  await assert.rejects(
    () => api413.uploadAsset(new File(['x'], 'huge.webm')),
    /File too large/,
  );

  let calls = 0;
  const api404 = createEditorApi({
    config: makeConfig(),
    sleepFn: async () => {},
    fetchImpl: async (url, options) => {
      calls += 1;
      if (options.method === 'POST') {
        return jsonResponse(202, {
          id: 'job-abcdef1234567890abcdef12',
          status: 'pending',
          status_url: '/api/assets/uploads/job-abcdef1234567890abcdef12',
        });
      }
      return jsonResponse(404, { error: 'Not found', code: 'not_found' });
    },
  });
  await assert.rejects(
    () => api404.uploadAsset(new File(['x'], 'x.png')),
    /expired or not found/i,
  );
  assert.equal(calls, 2);
});

test('API maps HTTP errors to ApiError with readable messages', async () => {
  const api = createEditorApi({
    config: makeConfig(),
    fetchImpl: async () => jsonResponse(410, { error: 'lock expired', code: 'lock_expired' }),
  });
  await assert.rejects(
    () => api.saveDraft({ title: 'T', tags: [], content: '', baseDraftVersion: 1 }),
    (error) => {
      assert.ok(error instanceof ApiError);
      assert.equal(error.status, 410);
      assert.equal(error.code, 'lock_expired');
      assert.equal(error.message, 'Edit lock expired/lost — reload the page');
      return true;
    },
  );

  const api401 = createEditorApi({
    config: makeConfig(),
    fetchImpl: async () => jsonResponse(401, { error: 'unauthenticated' }),
  });
  await assert.rejects(
    () => api401.heartbeat(),
    /Session expired — sign in again/,
  );

  const api415 = createEditorApi({
    config: makeConfig(),
    fetchImpl: async () => jsonResponse(415, { error: 'unsupported media' }),
  });
  await assert.rejects(
    () => api415.uploadAsset(new File(['x'], 'x.exe')),
    /Unsupported file type: unsupported media/,
  );
});

function createScheduler() {
  let now = 0;
  let nextId = 1;
  const timers = new Map();
  return {
    setTimeoutFn(fn, ms) {
      const id = nextId++;
      timers.set(id, { fn, at: now + ms });
      return id;
    },
    clearTimeoutFn(id) {
      timers.delete(id);
    },
    advance(ms) {
      now += ms;
      for (;;) {
        let due = null;
        for (const [id, timer] of timers) {
          if (timer.at <= now && (!due || timer.at < due.at)) {
            due = { id, ...timer };
          }
        }
        if (!due) break;
        timers.delete(due.id);
        due.fn();
      }
    },
    get pending() {
      return timers.size;
    },
  };
}

test('save queue debounces changes and ignores snapshots equal to baseline', async () => {
  const scheduler = createScheduler();
  const calls = [];
  const states = [];
  const queue = createSaveQueue({
    debounceMs: 100,
    setTimeoutFn: scheduler.setTimeoutFn,
    clearTimeoutFn: scheduler.clearTimeoutFn,
    onStateChange: (event) => states.push(event.state),
    save: async (payload) => {
      calls.push(payload);
      return { draft_version: calls.length };
    },
  });
  const baseline = { title: 'T', tags: [], content: 'A' };
  queue.setBaseline(baseline);
  queue.notify({ ...baseline });
  assert.equal(scheduler.pending, 0);
  assert.equal(calls.length, 0);

  queue.notify({ ...baseline, content: 'B' });
  assert.equal(scheduler.pending, 1);
  assert.equal(calls.length, 0);
  scheduler.advance(99);
  await tick();
  assert.equal(calls.length, 0);
  scheduler.advance(1);
  await tick();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].content, 'B');
  assert.equal(queue.isDirty(), false);
  assert.ok(states.includes('saving'));
  assert.ok(states.includes('saved'));
});

test('save queue serializes requests and saves changes made during a request last', async () => {
  const scheduler = createScheduler();
  const calls = [];
  const pending = [];
  const queue = createSaveQueue({
    debounceMs: 100,
    setTimeoutFn: scheduler.setTimeoutFn,
    clearTimeoutFn: scheduler.clearTimeoutFn,
    save: (payload) => {
      calls.push(payload);
      return new Promise((resolve, reject) => pending.push({ resolve, reject }));
    },
  });
  queue.setBaseline({ title: 'T', tags: [], content: 'A' });
  queue.notify({ title: 'T', tags: [], content: 'B' });
  scheduler.advance(100);
  await tick();
  assert.equal(calls.length, 1);
  assert.equal(queue.isSaving(), true);

  queue.notify({ title: 'T', tags: [], content: 'C' });
  scheduler.advance(100);
  await tick();
  // Second timer fired while first request is still in flight.
  assert.equal(calls.length, 1);
  assert.equal(queue.isSaving(), true);

  pending.shift().resolve({ draft_version: 2 });
  await tick();
  await tick();
  assert.equal(calls.length, 2);
  assert.equal(calls[1].content, 'C');
  assert.equal(queue.isSaving(), true);

  pending.shift().resolve({ draft_version: 3 });
  await tick();
  await tick();
  assert.equal(calls.length, 2);
  assert.equal(queue.isDirty(), false);
});

test('save queue flush saves dirty state immediately and waits for completion', async () => {
  const scheduler = createScheduler();
  const calls = [];
  let resolveSave;
  const queue = createSaveQueue({
    debounceMs: 5000,
    setTimeoutFn: scheduler.setTimeoutFn,
    clearTimeoutFn: scheduler.clearTimeoutFn,
    save: (payload) => {
      calls.push(payload);
      return new Promise((resolve) => {
        resolveSave = resolve;
      });
    },
  });
  queue.setBaseline({ title: 'T', tags: [], content: 'A' });
  queue.notify({ title: 'T', tags: [], content: 'B' });
  assert.equal(scheduler.pending, 1);
  const flushing = queue.flush({ title: 'T', tags: [], content: 'B' });
  assert.equal(scheduler.pending, 0);
  await tick();
  assert.equal(calls.length, 1);
  resolveSave({ draft_version: 2 });
  const result = await flushing;
  assert.equal(result.draft_version, 2);
  assert.equal(queue.isDirty(), false);

  // Flushing a clean state does not issue another request.
  await queue.flush({ title: 'T', tags: [], content: 'B' });
  assert.equal(calls.length, 1);
});

test('save queue emit errors, stay dirty, and suspend on demand', async () => {
  const scheduler = createScheduler();
  const events = [];
  let fail = true;
  const queue = createSaveQueue({
    debounceMs: 50,
    setTimeoutFn: scheduler.setTimeoutFn,
    clearTimeoutFn: scheduler.clearTimeoutFn,
    onStateChange: (event) => events.push(event),
    save: async () => {
      if (fail) throw Object.assign(new Error('network down'), { status: 0 });
      return { draft_version: 2 };
    },
  });
  queue.setBaseline({ title: 'T', tags: [], content: 'A' });
  queue.notify({ title: 'T', tags: [], content: 'B' });
  scheduler.advance(50);
  await tick();
  await tick();
  assert.equal(queue.isDirty(), true);
  assert.ok(events.some((event) => event.state === 'error'));

  // A new change retries after the debounce.
  fail = false;
  queue.notify({ title: 'T', tags: [], content: 'C' });
  scheduler.advance(50);
  await tick();
  await tick();
  assert.equal(queue.isDirty(), false);

  queue.suspend();
  queue.notify({ title: 'T', tags: [], content: 'D' });
  assert.equal(scheduler.pending, 0);
  assert.equal(queue.isSuspended(), true);
  await assert.rejects(() => queue.flush(), /suspended/);
});
