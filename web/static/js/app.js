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
