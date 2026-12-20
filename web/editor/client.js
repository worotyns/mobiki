// HTTP client and serialized debounced autosave queue for the editor.
// Pure ESM with injectable fetch/timers so it can be tested in Node.

import {
  DEFAULT_AUTOSAVE_DEBOUNCE_MS,
  describeHttpError,
  snapshotKey,
} from './editor-logic.js';

export class ApiError extends Error {
  constructor(status, message, body = null) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.body = body;
    this.code =
      body && typeof body === 'object' && typeof body.code === 'string'
        ? body.code
        : null;
  }
}

async function readResponseBody(response) {
  if (response === null || response === undefined) return null;
  if (typeof response.text === 'function') {
    let text = '';
    try {
      text = await response.text();
    } catch {
      return null;
    }
    if (!text) return null;
    try {
      return JSON.parse(text);
    } catch {
      const trimmed = text.trim();
      if (trimmed !== '' && !trimmed.startsWith('<')) {
        return { error: trimmed.slice(0, 300) };
      }
      return null;
    }
  }
  if (typeof response.json === 'function') {
    try {
      return await response.json();
    } catch {
      return null;
    }
  }
  if (response.body && typeof response.body === 'object') return response.body;
  return null;
}

function responseIsOk(response) {
  if (response && typeof response.ok === 'boolean') return response.ok;
  if (response && typeof response.status === 'number') {
    return response.status >= 200 && response.status < 300;
  }
  return false;
}

function normalizeBlockIdsPayload(blockIds, snakeFallback) {
  const value = blockIds === undefined ? snakeFallback : blockIds;
  if (value === undefined || value === null) return undefined;
  return Array.isArray(value) ? value.slice() : [];
}

function safeStatusUrl(raw) {
  if (typeof raw !== 'string' || raw === '') return '';
  if (!raw.startsWith('/api/assets/uploads/')) return '';
  if (raw.startsWith('//') || raw.includes('\\') || raw.includes('..')) return '';
  if (/[\r\n\x00]/.test(raw)) return '';
  return raw;
}

export function createEditorApi({
  config,
  fetchImpl,
  sleepFn,
  nowFn,
  pollInitialDelayMs = 500,
  pollMaxDelayMs = 2000,
  uploadTimeoutMs = 15 * 60 * 1000,
} = {}) {
  if (!config || typeof config !== 'object') {
    throw new TypeError('createEditorApi requires a normalized config');
  }
  const doFetch =
    typeof fetchImpl === 'function'
      ? fetchImpl
      : (url, options) => globalThis.fetch(url, options);
  const sleep =
    typeof sleepFn === 'function'
      ? sleepFn
      : (ms) => new Promise((resolve) => globalThis.setTimeout(resolve, ms));
  const now = typeof nowFn === 'function' ? nowFn : () => Date.now();

  async function handleJsonResponse(response) {
    const body = await readResponseBody(response);
    if (!responseIsOk(response)) {
      const status = response && typeof response.status === 'number' ? response.status : 0;
      throw new ApiError(status, describeHttpError(status, body), body);
    }
    return body && typeof body === 'object' ? body : {};
  }

  async function postJson(url, payload) {
    const response = await doFetch(url, {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': config.csrfToken || '',
      },
      body: JSON.stringify(payload),
    });
    return handleJsonResponse(response);
  }

  async function pollUploadStatus(statusUrl, { onStatus } = {}) {
    const deadline = now() + uploadTimeoutMs;
    let delay = pollInitialDelayMs;
    for (;;) {
      if (now() >= deadline) {
        throw new ApiError(0, 'Upload processing timed out — try again', {
          code: 'upload_timeout',
        });
      }
      const response = await doFetch(statusUrl, {
        method: 'GET',
        credentials: 'same-origin',
        headers: { Accept: 'application/json' },
      });
      const body = await readResponseBody(response);
      if (!responseIsOk(response)) {
        const status =
          response && typeof response.status === 'number' ? response.status : 0;
        if (status === 404) {
          throw new ApiError(404, 'Upload job expired or not found', body);
        }
        throw new ApiError(status, describeHttpError(status, body), body);
      }
      const data = body && typeof body === 'object' ? body : {};
      const jobStatus = typeof data.status === 'string' ? data.status : '';
      if (jobStatus === 'ready') {
        if (!data.asset || typeof data.asset !== 'object') {
          throw new ApiError(0, 'Upload response did not include asset details', data);
        }
        return data.asset;
      }
      if (jobStatus === 'error') {
        const message =
          typeof data.error === 'string' && data.error.trim() !== ''
            ? data.error.trim()
            : 'Upload processing failed';
        throw new ApiError(0, message, data);
      }
      if (jobStatus !== 'pending' && jobStatus !== 'processing') {
        throw new ApiError(0, 'Upload returned an unexpected status', data);
      }
      if (typeof onStatus === 'function') onStatus(jobStatus);
      const remaining = deadline - now();
      if (remaining <= 0) {
        throw new ApiError(0, 'Upload processing timed out — try again', {
          code: 'upload_timeout',
        });
      }
      await sleep(Math.min(delay, remaining));
      delay = Math.min(delay * 2, pollMaxDelayMs);
    }
  }

  return {
    saveDraft({ title, tags, content, baseDraftVersion, blockIds, block_ids }) {
      const payload = {
        page_id: config.pageId,
        token: config.token,
        base_draft_version: baseDraftVersion,
        title,
        tags,
        content,
      };
      const ids = normalizeBlockIdsPayload(blockIds, block_ids);
      if (ids !== undefined) payload.block_ids = ids;
      return postJson(config.endpoints.draft, payload);
    },

    publish({ title, tags, content, expectedRevision, draftVersion, blockIds, block_ids }) {
      const payload = {
        page_id: config.pageId,
        token: config.token,
        expected_revision: expectedRevision,
        draft_version: draftVersion,
        title,
        tags,
        content,
      };
      const ids = normalizeBlockIdsPayload(blockIds, block_ids);
      if (ids !== undefined) payload.block_ids = ids;
      return postJson(config.endpoints.publish, payload);
    },

    heartbeat() {
      return postJson(config.endpoints.heartbeat, {
        page_id: config.pageId,
        token: config.token,
      });
    },

    async uploadAsset(file, options = {}) {
      const form = new FormData();
      form.append('file', file);
      const response = await doFetch(config.endpoints.assets, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
          Accept: 'application/json',
          'X-CSRF-Token': config.csrfToken || '',
        },
        body: form,
      });
      const body = await readResponseBody(response);
      const status =
        response && typeof response.status === 'number' ? response.status : 0;
      if (status === 202) {
        const data = body && typeof body === 'object' ? body : {};
        if (typeof options.onStatus === 'function') options.onStatus('processing');
        let statusUrl = safeStatusUrl(data.status_url);
        if (!statusUrl) {
          if (typeof data.id !== 'string' || data.id === '') {
            throw new ApiError(0, 'Upload response did not include a status URL', data);
          }
          statusUrl = '/api/assets/uploads/' + encodeURIComponent(data.id);
        }
        return pollUploadStatus(statusUrl, options);
      }
      if (!responseIsOk(response)) {
        throw new ApiError(status, describeHttpError(status, body), body);
      }
      return body && typeof body === 'object' ? body : {};
    },
  };
}

// A debounced, strictly serialized save queue:
// - only one save request is in flight at a time,
// - changes made during a request are saved after it finishes,
// - a state equal to the last saved baseline does not trigger a request,
// - flush() forces saving the current snapshot (used before publishing).
export function createSaveQueue({
  save,
  debounceMs = DEFAULT_AUTOSAVE_DEBOUNCE_MS,
  setTimeoutFn = (fn, ms) => globalThis.setTimeout(fn, ms),
  clearTimeoutFn = (id) => globalThis.clearTimeout(id),
  keyOf = snapshotKey,
  onStateChange = () => {},
} = {}) {
  if (typeof save !== 'function') throw new TypeError('save must be a function');

  let savedKey = null;
  let savedResult = undefined;
  let latestPayload = null;
  let latestKey = null;
  let timer = null;
  let inFlight = null;
  let triggerPending = false;
  let suspended = false;
  let flushing = false;
  let lastSaveFailed = false;

  function emit(state, extra = {}) {
    onStateChange({ state, ...extra });
  }

  function clearTimer() {
    if (timer !== null) {
      clearTimeoutFn(timer);
      timer = null;
    }
  }

  function scheduleTimer() {
    if (suspended || flushing) return;
    clearTimer();
    if (latestKey === savedKey && !inFlight) return;
    timer = setTimeoutFn(() => {
      timer = null;
      if (suspended || flushing) return;
      if (inFlight) {
        triggerPending = true;
        return;
      }
      if (latestKey !== savedKey) {
        startSave().catch(() => {});
      } else {
        emit('clean');
      }
    }, debounceMs);
  }

  function startSave() {
    if (inFlight) return inFlight;
    if (latestKey === savedKey) return Promise.resolve(savedResult);
    const payload = latestPayload;
    const key = latestKey;
    emit('saving', { payload });

    const run = async () => {
      let failed = false;
      try {
        const result = await Promise.resolve().then(() => save(payload));
        savedKey = key;
        savedResult = result;
        lastSaveFailed = false;
        emit('saved', { payload, result });
        return result;
      } catch (error) {
        failed = true;
        lastSaveFailed = true;
        emit('error', { payload, error });
        throw error;
      } finally {
        inFlight = null;
        if (failed) {
          triggerPending = false;
          clearTimer();
          return;
        }
        if (suspended || flushing) return;
        if (triggerPending) {
          triggerPending = false;
          clearTimer();
          if (latestKey !== savedKey) {
            startSave().catch(() => {});
          } else {
            emit('clean');
          }
        } else if (latestKey === savedKey) {
          clearTimer();
        } else if (timer === null) {
          scheduleTimer();
        }
      }
    };

    inFlight = run();
    return inFlight;
  }

  return {
    setBaseline(payload) {
      clearTimer();
      latestPayload = payload;
      latestKey = keyOf(payload);
      savedKey = latestKey;
      savedResult = undefined;
      triggerPending = false;
      lastSaveFailed = false;
    },

    notify(payload) {
      latestPayload = payload;
      latestKey = keyOf(payload);
      lastSaveFailed = false;
      if (suspended) return;
      if (flushing) {
        emit('dirty');
        return;
      }
      if (latestKey === savedKey && !inFlight) {
        clearTimer();
        emit('clean');
        return;
      }
      emit('dirty');
      scheduleTimer();
    },

    async flush(payload) {
      if (payload !== undefined) {
        latestPayload = payload;
        latestKey = keyOf(payload);
        lastSaveFailed = false;
      }
      clearTimer();
      if (suspended) throw new Error('Autosave is suspended');
      flushing = true;
      try {
        for (;;) {
          if (suspended) throw new Error('Autosave is suspended');
          if (inFlight) {
            await inFlight;
            continue;
          }
          if (latestKey === savedKey) return savedResult;
          await startSave();
        }
      } finally {
        flushing = false;
        if (
          !suspended &&
          !lastSaveFailed &&
          latestKey !== null &&
          latestKey !== savedKey &&
          !inFlight &&
          timer === null
        ) {
          scheduleTimer();
        }
      }
    },

    suspend() {
      suspended = true;
      triggerPending = false;
      clearTimer();
    },

    isSuspended() {
      return suspended;
    },

    isDirty() {
      if (latestKey === null) return false;
      return latestKey !== savedKey || inFlight !== null;
    },

    isSaving() {
      return inFlight !== null;
    },

    hasPendingTimer() {
      return timer !== null;
    },

    getLatestPayload() {
      return latestPayload;
    },
  };
}
