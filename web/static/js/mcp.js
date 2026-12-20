/* Mobiki MCP token management. CSP-safe, no inline handlers. */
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

  function csrfToken() {
    var meta = document.querySelector('meta[name="csrf-token"]');
    return meta ? (meta.getAttribute('content') || '') : '';
  }

  function parseJsonSafe(response) {
    return response.text().then(function (text) {
      if (!text) return {};
      try {
        return JSON.parse(text);
      } catch (err) {
        return {};
      }
    });
  }

  function requestJson(method, url, payload) {
    var init = {
      method: method,
      credentials: 'same-origin',
      headers: {
        Accept: 'application/json',
        'X-CSRF-Token': csrfToken(),
      },
    };
    if (payload !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(payload);
    }
    return fetch(url, init).then(function (response) {
      return parseJsonSafe(response).then(function (body) {
        if (!response.ok) {
          var message = body && body.error ? body.error : t('js.mcp.request_failed', 'Request failed (HTTP {status})', { status: response.status });
          var error = new Error(message);
          error.status = response.status;
          error.code = body && body.code ? body.code : '';
          throw error;
        }
        return body;
      });
    });
  }

  function statusNode() {
    return document.querySelector('[data-mcp-status]');
  }

  function setStatus(text, isError) {
    var node = statusNode();
    if (!node) return;
    node.textContent = text;
    if (isError) node.setAttribute('data-state', 'error');
    else node.removeAttribute('data-state');
  }

  function formatUtc(value) {
    if (!value) return '';
    var date = new Date(value);
    if (isNaN(date.getTime())) return '';
    var pad = function (n) { return n < 10 ? '0' + n : '' + n; };
    return date.getUTCFullYear() + '-' + pad(date.getUTCMonth() + 1) + '-' + pad(date.getUTCDate()) +
      ' ' + pad(date.getUTCHours()) + ':' + pad(date.getUTCMinutes()) + ' UTC';
  }

  function copyText(text) {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      return navigator.clipboard.writeText(text);
    }
    return new Promise(function (resolve, reject) {
      var area = document.createElement('textarea');
      area.value = text;
      area.setAttribute('readonly', 'readonly');
      area.style.position = 'fixed';
      area.style.left = '-9999px';
      document.body.appendChild(area);
      area.select();
      var ok = false;
      try {
        ok = document.execCommand('copy');
      } catch (err) {
        ok = false;
      }
      document.body.removeChild(area);
      if (ok) resolve();
      else reject(new Error('copy failed'));
    });
  }

  function buildTokenRow(data) {
    var li = document.createElement('li');
    li.className = 'mcp-token-item';
    li.setAttribute('data-mcp-token-id', data.id || '');

    var main = document.createElement('div');
    main.className = 'mcp-token-main';
    var name = document.createElement('strong');
    name.className = 'mcp-token-name';
    name.textContent = data.name ? data.name : t('js.mcp.unnamed_token', 'Unnamed token');
    var prefix = document.createElement('code');
    prefix.className = 'token-prefix';
    prefix.textContent = (data.prefix || '') + '…';
    main.appendChild(name);
    main.appendChild(prefix);
    li.appendChild(main);

    var meta = document.createElement('div');
    meta.className = 'mcp-token-meta';
    if (data.scopes && data.scopes.length) {
      var scopes = document.createElement('span');
      scopes.className = 'scope-list';
      for (var i = 0; i < data.scopes.length; i += 1) {
        var badge = document.createElement('span');
        badge.className = 'scope-badge';
        badge.textContent = data.scopes[i];
        scopes.appendChild(badge);
      }
      meta.appendChild(scopes);
    }
    var created = document.createElement('span');
    created.textContent = t('js.mcp.created', 'Created {time}', { time: formatUtc(data.created_at) || t('js.mcp.just_now', 'just now') });
    meta.appendChild(created);
    var used = document.createElement('span');
    used.textContent = t('js.mcp.last_used', 'Last used {time}', { time: data.last_used_at ? formatUtc(data.last_used_at) : t('js.mcp.never', 'never') });
    meta.appendChild(used);
    li.appendChild(meta);

    var form = document.createElement('form');
    form.method = 'post';
    form.className = 'mcp-revoke-form';
    form.setAttribute('data-mcp-revoke', data.id || '');
    var authorMatch = window.location.pathname.match(/^\/author\/([^/]+)/);
    if (authorMatch) {
      form.action = '/author/' + authorMatch[1] + '/mcp-tokens/' + encodeURIComponent(data.id || '') + '/revoke';
    }
    var csrf = document.createElement('input');
    csrf.type = 'hidden';
    csrf.name = 'csrf_token';
    csrf.value = csrfToken();
    form.appendChild(csrf);
    var button = document.createElement('button');
    button.type = 'submit';
    button.className = 'button button-danger';
    button.setAttribute('data-mcp-revoke-button', '');
    button.textContent = t('js.mcp.revoke', 'Revoke');
    form.appendChild(button);
    li.appendChild(form);
    return li;
  }

  function prependTokenRow(data) {
    var list = document.querySelector('[data-mcp-token-list]');
    var section = document.querySelector('.mcp-section');
    if (!list) {
      if (!section) return;
      list = document.createElement('ul');
      list.className = 'mcp-token-list';
      list.setAttribute('data-mcp-token-list', '');
      var empty = section.querySelector('[data-mcp-empty]');
      if (empty && empty.parentNode) {
        empty.parentNode.insertBefore(list, empty);
        empty.parentNode.removeChild(empty);
      } else {
        section.appendChild(list);
      }
    }
    list.insertBefore(buildTokenRow(data), list.firstChild);
  }

  function initGenerateForm() {
    var form = document.querySelector('[data-mcp-token-form]');
    if (!form) return;
    form.addEventListener('submit', function (event) {
      event.preventDefault();
      var checked = form.querySelectorAll('input[name="scopes"]:checked');
      var scopes = [];
      for (var i = 0; i < checked.length; i += 1) scopes.push(checked[i].value);
      if (!scopes.length) {
        setStatus(t('js.mcp.select_scope', 'Select at least one scope: Search or Edit.'), true);
        var first = form.querySelector('input[name="scopes"]');
        if (first) first.focus();
        return;
      }
      var nameInput = form.querySelector('input[name="name"], input[name="mcp_token_name"]');
      var name = nameInput ? nameInput.value.trim() : '';
      var submit = form.querySelector('button[type="submit"]');
      if (submit) submit.disabled = true;
      setStatus(t('js.mcp.generating', 'Generating token…'), false);
      requestJson('POST', '/api/mcp/tokens', { name: name, scopes: scopes })
        .then(function (data) {
          var result = document.getElementById('mcp-token-result');
          var tokenEl = document.getElementById('mcp-token-value');
          var configEl = document.getElementById('mcp-config-value');
          var scopesEl = document.getElementById('mcp-result-scopes');
          if (tokenEl) tokenEl.textContent = data.token || '';
          if (configEl) configEl.textContent = data.config_snippet || '';
          if (scopesEl) scopesEl.textContent = t('js.mcp.scopes_prefix', 'Scopes: {scopes}', { scopes: (data.scopes || scopes).join(', ') });
          if (result) {
            result.hidden = false;
            if (typeof result.scrollIntoView === 'function') {
              result.scrollIntoView({ block: 'nearest' });
            }
          }
          prependTokenRow(data);
          setStatus(t('js.mcp.generated', 'MCP token generated. Copy it now — it will not be shown again.'), false);
        })
        .catch(function (error) {
          setStatus(error.message || t('js.mcp.generate_failed', 'Could not generate MCP token.'), true);
        })
        .then(function () {
          if (submit) submit.disabled = false;
        });
    });
  }

  function initCopyButtons() {
    document.addEventListener('click', function (event) {
      var button = event.target && event.target.closest ? event.target.closest('[data-mcp-copy]') : null;
      if (!button) return;
      var kind = button.getAttribute('data-mcp-copy');
      var targetId = kind === 'token' ? 'mcp-token-value' : 'mcp-config-value';
      var target = document.getElementById(targetId);
      if (!target) return;
      event.preventDefault();
      copyText(target.textContent || '')
        .then(function () {
          setStatus(kind === 'token' ? t('js.mcp.copied_token', 'Copied token to clipboard.') : t('js.mcp.copied_config', 'Copied config to clipboard.'), false);
        })
        .catch(function () {
          setStatus(t('js.mcp.copy_failed', 'Copy failed — select the text and copy it manually.'), true);
        });
    });
  }

  function initRevokeForms() {
    document.addEventListener('submit', function (event) {
      var form = event.target && event.target.matches ? event.target.matches('[data-mcp-revoke]') ? event.target : null : null;
      if (!form) return;
      event.preventDefault();
      var id = form.getAttribute('data-mcp-revoke') || '';
      if (!id) return;
      if (typeof window.confirm === 'function' &&
          !window.confirm(t('js.mcp.revoke_confirm', 'Revoke this MCP token? Any client using it will stop working immediately.'))) {
        return;
      }
      var button = form.querySelector('[data-mcp-revoke-button]');
      if (button) button.disabled = true;
      requestJson('POST', '/api/mcp/tokens/' + encodeURIComponent(id) + '/revoke', {})
        .then(function () {
          var item = form.closest ? form.closest('[data-mcp-token-id]') : null;
          if (item && item.parentNode) item.parentNode.removeChild(item);
          var list = document.querySelector('[data-mcp-token-list]');
          if (list && !list.querySelector('[data-mcp-token-id]')) {
            var section = document.querySelector('.mcp-section');
            if (section) {
              if (list.parentNode) list.parentNode.removeChild(list);
              if (!section.querySelector('[data-mcp-empty]')) {
                var empty = document.createElement('p');
                empty.className = 'empty-state';
                empty.setAttribute('data-mcp-empty', '');
                empty.textContent = t('js.mcp.empty', 'No MCP tokens yet. Generate a token above to connect an MCP client to /mcp.');
                section.appendChild(empty);
              }
            }
          }
          setStatus(t('js.mcp.revoked', 'MCP token revoked.'), false);
        })
        .catch(function (error) {
          if (button) button.disabled = false;
          setStatus(error.message || t('js.mcp.revoke_failed', 'Could not revoke MCP token.'), true);
        });
    });
  }

  initGenerateForm();
  initCopyButtons();
  initRevokeForms();
})();
