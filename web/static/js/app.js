/* Mobiki frontend enhancements: Alpine CSP components, service worker and small UI helpers. */
(function () {
  'use strict';

  function registerAlpineComponents() {
    if (!window.Alpine || typeof window.Alpine.data !== 'function') return;

    window.Alpine.data('mobileNav', function () {
      return {
        open: false,
        get headerClass() {
          return 'js-nav' + (this.open ? ' nav-open' : '');
        },
        get ariaExpanded() {
          return this.open ? 'true' : 'false';
        },
        toggle: function () {
          this.open = !this.open;
        },
        close: function () {
          this.open = false;
        },
      };
    });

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
      : 'Mermaid renderer could not be loaded';
    for (var i = 0; i < blocks.length; i += 1) {
      var block = blocks[i];
      if (!block || (block.dataset && block.dataset.mermaidRendered === 'true')) continue;
      var source = block.querySelector ? block.querySelector('.mermaid-source') : null;
      var output = block.querySelector ? block.querySelector('.mermaid-output') : null;
      if (output) {
        output.hidden = false;
        output.textContent = 'Could not render Mermaid diagram: ' + message;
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
      return Promise.reject(new Error('Document is not available'));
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
          reject(new Error('Mermaid bundle did not initialize'));
        }
      };
      script.onerror = function () {
        reject(new Error('Could not load Mermaid renderer'));
      };
      var parent = doc.head || doc.body || doc.documentElement;
      if (!parent || typeof parent.appendChild !== 'function') {
        reject(new Error('Document is not ready'));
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
          throw new Error('Mermaid renderer is unavailable');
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
          if (status) status.textContent = 'Rebuilding indexes…';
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
                  throw new Error((body && body.error) || 'Reindex failed');
                }
                return body;
              });
            })
            .then(function () {
              if (status) status.textContent = 'Indexes rebuilt.';
            })
            .catch(function (error) {
              if (status) status.textContent = error && error.message ? error.message : 'Reindex failed';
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
