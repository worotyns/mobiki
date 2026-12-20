/* Mobiki frontend enhancements: Alpine CSP components, service worker and small UI helpers. */
(function () {
  'use strict';

  var I18N = null;
  function i18nDict() {
    if (I18N) return I18N;
    I18N = {};
    try {
      if (typeof document !== 'undefined' && typeof document.getElementById === 'function') {
        var el = document.getElementById('i18n');
        if (el && el.textContent) {
          var parsed = JSON.parse(el.textContent);
          if (parsed && typeof parsed === 'object') I18N = parsed;
        }
      }
    } catch (err) {
      I18N = {};
    }
    return I18N;
  }
  function t(key, fallback, vars) {
    var dict = i18nDict();
    var text = Object.prototype.hasOwnProperty.call(dict, key) && typeof dict[key] === 'string'
      ? dict[key]
      : (fallback || key);
    if (vars) {
      text = text.replace(/\{(\w+)\}/g, function (match, name) {
        return Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : match;
      });
    }
    return text;
  }

  function registerAlpineComponents() {
    if (!window.Alpine || typeof window.Alpine.data !== 'function') return;

    window.Alpine.data('confirmSubmit', function () {
      return {
        confirm: function (event) {
          var form = event && event.target ? event.target : null;
          var message = form && form.dataset ? form.dataset.confirm : '';
          if (message && !window.confirm(message)) {
            event.preventDefault();
          }
        },
      };
    });

    window.Alpine.data('searchBox', function () {
      return {
        focus: function (event) {
          var root = event && event.target && event.target.closest
            ? event.target.closest('[data-search-box]')
            : document.querySelector('[data-search-box]');
          if (!root) return;
          var input = root.querySelector('input[type="search"], input[name="q"]');
          if (input && typeof input.focus === 'function') input.focus();
        },
      };
    });
  }

  document.addEventListener('alpine:init', registerAlpineComponents);
  if (window.Alpine) {
    registerAlpineComponents();
  }

  function registerServiceWorker() {
    if (!('serviceWorker' in navigator)) return;
    window.addEventListener('load', function () {
      try {
        navigator.serviceWorker.register('/sw.js', { scope: '/' }).catch(function () {});
      } catch (err) {
        // Service workers are an enhancement; ignore registration failures.
      }
    });
  }

  var MERMAID_SCRIPT_SRC = '/static/js/mermaid.bundle.js';
  var MERMAID_BLOCK_SELECTOR = '.mermaid-block';

  function queryMermaidBlocks(root) {
    if (!root || typeof root.querySelectorAll !== 'function') return [];
    var list = root.querySelectorAll(MERMAID_BLOCK_SELECTOR);
    if (!list) return [];
    return Array.prototype.slice.call(list);
  }

  function showMermaidLoadError(blocks, error) {
    var message = error && typeof error.message === 'string' && error.message.trim() !== ''
      ? error.message.trim().slice(0, 300)
      : t('js.app.mermaid_load_error', 'Mermaid renderer could not be loaded');
    for (var i = 0; i < blocks.length; i += 1) {
      var block = blocks[i];
      if (!block || (block.dataset && block.dataset.mermaidRendered === 'true')) continue;
      var source = block.querySelector ? block.querySelector('.mermaid-source') : null;
      var output = block.querySelector ? block.querySelector('.mermaid-output') : null;
      if (output) {
        output.hidden = false;
        output.textContent = t('js.app.mermaid_render_error', 'Could not render Mermaid diagram: {message}', { message: message });
        if (output.classList && typeof output.classList.add === 'function') {
          output.classList.add('mermaid-error');
        }
      }
      if (source) source.hidden = false;
      if (block.dataset) block.dataset.mermaidError = 'true';
    }
  }

  function loadMermaidScript(win, doc) {
    if (
      win &&
      win.MobikiMermaid &&
      typeof win.MobikiMermaid.renderAll === 'function'
    ) {
      return Promise.resolve(win.MobikiMermaid);
    }
    if (win && win.__mobikiMermaidLoadPromise) return win.__mobikiMermaidLoadPromise;
    if (!doc || typeof doc.createElement !== 'function') {
      return Promise.reject(new Error(t('js.app.document_not_available', 'Document is not available')));
    }
    var promise = new Promise(function (resolve, reject) {
      var script = doc.createElement('script');
      script.src = MERMAID_SCRIPT_SRC;
      script.async = true;
      if (script.setAttribute) script.setAttribute('data-mermaid-loader', '');
      script.onload = function () {
        if (
          win &&
          win.MobikiMermaid &&
          typeof win.MobikiMermaid.renderAll === 'function'
        ) {
          resolve(win.MobikiMermaid);
        } else {
          reject(new Error(t('js.app.mermaid_bundle_not_initialized', 'Mermaid bundle did not initialize')));
        }
      };
      script.onerror = function () {
        reject(new Error(t('js.app.mermaid_load_failed', 'Could not load Mermaid renderer')));
      };
      var parent = doc.head || doc.body || doc.documentElement;
      if (!parent || typeof parent.appendChild !== 'function') {
        reject(new Error(t('js.app.document_not_ready', 'Document is not ready')));
        return;
      }
      parent.appendChild(script);
    });
    if (win) win.__mobikiMermaidLoadPromise = promise;
    return promise;
  }

  function initMermaidBlocks(root, win, doc) {
    var blocks = queryMermaidBlocks(root);
    if (blocks.length === 0) {
      return Promise.resolve({ total: 0, rendered: 0, failed: 0 });
    }
    return loadMermaidScript(win, doc)
      .then(function (lib) {
        if (!lib || typeof lib.renderAll !== 'function') {
          throw new Error(t('js.app.mermaid_unavailable', 'Mermaid renderer is unavailable'));
        }
        return lib.renderAll(root);
      })
      .catch(function (error) {
        showMermaidLoadError(blocks, error);
        return { total: blocks.length, rendered: 0, failed: blocks.length };
      });
  }

  function initMermaid() {
    if (typeof document === 'undefined') return;
    initMermaidBlocks(document, window, document);
  }

  if (typeof window !== 'undefined') {
    window.MobikiMermaidLoader = {
      scriptSrc: MERMAID_SCRIPT_SRC,
      queryBlocks: queryMermaidBlocks,
      loadScript: function () {
        return loadMermaidScript(window, document);
      },
      init: function (root) {
        return initMermaidBlocks(root || document, window, document);
      },
    };
  }

  if (typeof document !== 'undefined') {
    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', initMermaid, { once: true });
    } else {
      initMermaid();
    }
  }

  function csrfToken() {
    var meta = document.querySelector('meta[name="csrf-token"]');
    return meta ? (meta.getAttribute('content') || '') : '';
  }

  function bindReindexButtons() {
    var buttons = document.querySelectorAll('[data-reindex-button]');
    for (var i = 0; i < buttons.length; i += 1) {
      (function (button) {
        button.addEventListener('click', function () {
          var status = document.querySelector('[data-reindex-status]');
          button.disabled = true;
          if (status) status.textContent = t('js.app.reindex_rebuilding', 'Rebuilding indexes…');
          fetch('/api/reindex', {
            method: 'POST',
            credentials: 'same-origin',
            headers: {
              Accept: 'application/json',
              'X-CSRF-Token': csrfToken(),
            },
          })
            .then(function (response) {
              return response.json().catch(function () { return {}; }).then(function (body) {
                if (!response.ok) {
                  throw new Error((body && body.error) || t('js.app.reindex_failed', 'Reindex failed'));
                }
                return body;
              });
            })
            .then(function () {
              if (status) status.textContent = t('js.app.reindex_done', 'Indexes rebuilt.');
            })
            .catch(function (error) {
              if (status) status.textContent = error && error.message ? error.message : t('js.app.reindex_failed', 'Reindex failed');
            })
            .then(function () {
              button.disabled = false;
            });
        });
      })(buttons[i]);
    }
  }

  // Register Alpine CSP components on alpine:init; app.js loads before Alpine
  // so the listener is installed before Alpine's auto-start microtask runs.
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', bindReindexButtons);
  } else {
    bindReindexButtons();
  }
  registerServiceWorker();
})();
