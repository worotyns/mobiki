/* Mobiki passkey (WebAuthn) client. Works without build tooling and under strict CSP. */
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

  var CEREMONY_COOKIE_PATH = '/api/auth';

  function csrfToken() {
    var meta = document.querySelector('meta[name="csrf-token"]');
    return meta ? (meta.getAttribute('content') || '') : '';
  }

  function base64urlToBuffer(value) {
    if (value instanceof ArrayBuffer) return value;
    if (ArrayBuffer.isView(value)) return value.buffer.slice(value.byteOffset, value.byteOffset + value.byteLength);
    var str = String(value || '').replace(/-/g, '+').replace(/_/g, '/');
    while (str.length % 4 !== 0) str += '=';
    var binary = window.atob(str);
    var bytes = new Uint8Array(binary.length);
    for (var i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
    return bytes.buffer;
  }

  function bufferToBase64url(buffer) {
    if (buffer === null || buffer === undefined) return '';
    var bytes = buffer instanceof ArrayBuffer
      ? new Uint8Array(buffer)
      : new Uint8Array(buffer.buffer, buffer.byteOffset, buffer.byteLength);
    var binary = '';
    for (var i = 0; i < bytes.length; i += 1) binary += String.fromCharCode(bytes[i]);
    return window.btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '');
  }

  function bytesToBase64url(value) {
    if (value === null || value === undefined) return '';
    if (typeof value === 'string') return value;
    return bufferToBase64url(value);
  }

  function prepareCreationOptions(options) {
    var publicKey = options && options.publicKey ? options.publicKey : options;
    if (!publicKey) throw new Error(t('js.auth.invalid_options', 'Invalid passkey options'));
    if (window.PublicKeyCredential && typeof window.PublicKeyCredential.parseCreationOptionsFromJSON === 'function') {
      return window.PublicKeyCredential.parseCreationOptionsFromJSON(publicKey);
    }
    var copy = Object.assign({}, publicKey);
    copy.challenge = base64urlToBuffer(publicKey.challenge);
    if (publicKey.user) {
      copy.user = Object.assign({}, publicKey.user, {
        id: base64urlToBuffer(publicKey.user.id),
      });
    }
    if (publicKey.excludeCredentials) {
      copy.excludeCredentials = publicKey.excludeCredentials.map(function (cred) {
        return Object.assign({}, cred, { id: base64urlToBuffer(cred.id) });
      });
    }
    return copy;
  }

  function prepareRequestOptions(options) {
    var publicKey = options && options.publicKey ? options.publicKey : options;
    if (!publicKey) throw new Error(t('js.auth.invalid_options', 'Invalid passkey options'));
    if (window.PublicKeyCredential && typeof window.PublicKeyCredential.parseRequestOptionsFromJSON === 'function') {
      return window.PublicKeyCredential.parseRequestOptionsFromJSON(publicKey);
    }
    var copy = Object.assign({}, publicKey);
    copy.challenge = base64urlToBuffer(publicKey.challenge);
    if (publicKey.allowCredentials) {
      copy.allowCredentials = publicKey.allowCredentials.map(function (cred) {
        return Object.assign({}, cred, { id: base64urlToBuffer(cred.id) });
      });
    }
    return copy;
  }

  function serializeCreationCredential(credential) {
    var response = credential.response || {};
    var body = {
      id: credential.id,
      rawId: bufferToBase64url(credential.rawId),
      type: credential.type || 'public-key',
      clientExtensionResults: typeof credential.getClientExtensionResults === 'function'
        ? credential.getClientExtensionResults()
        : {},
      response: {
        clientDataJSON: bufferToBase64url(response.clientDataJSON),
        attestationObject: bufferToBase64url(response.attestationObject),
      },
    };
    if (credential.authenticatorAttachment) body.authenticatorAttachment = credential.authenticatorAttachment;
    if (typeof response.getTransports === 'function') {
      try {
        var transports = response.getTransports();
        if (transports && transports.length) body.response.transports = transports;
      } catch (err) {
        // Optional browser API.
      }
    }
    return body;
  }

  function serializeAssertionCredential(credential) {
    var response = credential.response || {};
    var body = {
      id: credential.id,
      rawId: bufferToBase64url(credential.rawId),
      type: credential.type || 'public-key',
      clientExtensionResults: typeof credential.getClientExtensionResults === 'function'
        ? credential.getClientExtensionResults()
        : {},
      response: {
        clientDataJSON: bufferToBase64url(response.clientDataJSON),
        authenticatorData: bufferToBase64url(response.authenticatorData),
        signature: bufferToBase64url(response.signature),
      },
    };
    if (response.userHandle !== null && response.userHandle !== undefined) {
      body.response.userHandle = bufferToBase64url(response.userHandle);
    }
    if (credential.authenticatorAttachment) body.authenticatorAttachment = credential.authenticatorAttachment;
    return body;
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

  function postJson(url, payload) {
    var init = {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken(),
      },
    };
    if (payload !== undefined) init.body = JSON.stringify(payload);
    return fetch(url, init).then(function (response) {
      return parseJsonSafe(response).then(function (body) {
        if (!response.ok) {
          var message = body && body.error ? body.error : t('js.auth.request_failed', 'Request failed (HTTP {status})', { status: response.status });
          var error = new Error(message);
          error.status = response.status;
          error.code = body && body.code ? body.code : '';
          throw error;
        }
        return body;
      });
    });
  }

  function fullErrorText(error) {
    if (!error) return t('js.auth.passkey_request_failed', 'Passkey request failed.');
    if (error.name === 'NotAllowedError') return t('js.auth.cancelled', 'Passkey request was cancelled or timed out.');
    if (error.name === 'InvalidStateError') return t('js.auth.already_registered', 'A passkey is already registered on this device.');
    if (error.name === 'SecurityError') return t('js.auth.not_allowed', 'Passkey is not allowed for this site.');
    if (error.name === 'NotSupportedError') return t('js.auth.not_supported', 'Passkeys are not supported in this browser.');
    return error.message || t('js.auth.passkey_request_failed', 'Passkey request failed.');
  }

  function setStatus(text, isError) {
    var nodes = document.querySelectorAll('[data-auth-status], #auth-status, #passkey-add-status');
    for (var i = 0; i < nodes.length; i += 1) {
      nodes[i].textContent = text;
      if (isError) nodes[i].setAttribute('data-state', 'error');
      else nodes[i].removeAttribute('data-state');
    }
  }

  function setButtonsBusy(busy) {
    var buttons = document.querySelectorAll('[data-auth-action]');
    for (var i = 0; i < buttons.length; i += 1) {
      buttons[i].disabled = busy;
    }
  }

  function ensureSupported() {
    if (!window.PublicKeyCredential || !navigator.credentials || typeof navigator.credentials.create !== 'function' || typeof navigator.credentials.get !== 'function') {
      throw new Error(t('js.auth.not_supported', 'Passkeys are not supported in this browser.'));
    }
  }

  function currentNext() {
    var holder = document.querySelector('[data-auth-next]');
    if (holder && holder.getAttribute('data-auth-next')) {
      return holder.getAttribute('data-auth-next');
    }
    try {
      var params = new URLSearchParams(window.location.search);
      var next = params.get('next') || '';
      if (next.charAt(0) === '/' && next.charAt(1) !== '/') return next;
    } catch (err) {
      // Ignore malformed query strings.
    }
    return '/';
  }

  function withNext(url, next) {
    if (!next) return url;
    return url + '?next=' + encodeURIComponent(next);
  }

  function normalizeDisplayNameInput(value) {
    return String(value || '').trim().replace(/\s+/g, ' ');
  }

  function validateDisplayName(value) {
    var raw = String(value || '');
    if (/[\u0000-\u001f\u007f-\u009f]/.test(raw)) {
      return t('js.auth.name_control', 'Name must not contain control characters.');
    }
    var name = normalizeDisplayNameInput(raw);
    if (!name) return t('js.auth.name_required', 'Enter your first and last name.');
    if (Array.from(name).length > 80) return t('js.auth.name_too_long', 'Name must be at most 80 characters.');
    if (name.indexOf('#') !== -1) return t('js.auth.name_hash', 'Do not include # in the name; a number is added automatically when needed.');
    if (/\d/.test(name)) return t('js.auth.name_digits', 'Name must not contain digits.');
    var words = name.split(' ');
    if (words.length < 2) return t('js.auth.name_two_words', 'Enter your first and last name (at least two words).');
    var wordPattern = /^[\p{L}\p{M}]+(?:[-'’\u2010\u2011][\p{L}\p{M}]+)*$/u;
    for (var i = 0; i < words.length; i += 1) {
      if (!wordPattern.test(words[i])) {
        return t('js.auth.name_letters', 'Use letters, hyphens and apostrophes only in each name.');
      }
    }
    return '';
  }

  function registerPasskey(displayName, next) {
    return postJson('/api/auth/register/begin', { display_name: displayName })
      .then(function (options) {
        var publicKey = prepareCreationOptions(options);
        return navigator.credentials.create({ publicKey: publicKey });
      })
      .then(function (credential) {
        var payload = serializeCreationCredential(credential);
        return postJson(withNext('/api/auth/register/finish', next), payload);
      })
      .then(function (result) {
        window.location.href = (result && result.redirect) || '/';
      });
  }

  function loginWithPasskey(next) {
    return postJson('/api/auth/login/begin', {})
      .then(function (options) {
        var publicKey = prepareRequestOptions(options);
        return navigator.credentials.get({ publicKey: publicKey });
      })
      .then(function (credential) {
        var payload = serializeAssertionCredential(credential);
        return postJson(withNext('/api/auth/login/finish', next), payload);
      })
      .then(function (result) {
        window.location.href = (result && result.redirect) || '/';
      });
  }

  function addPasskey() {
    return postJson('/api/auth/passkeys/begin', {})
      .then(function (options) {
        var publicKey = prepareCreationOptions(options);
        return navigator.credentials.create({ publicKey: publicKey });
      })
      .then(function (credential) {
        var payload = serializeCreationCredential(credential);
        return postJson('/api/auth/passkeys/finish', payload);
      });
  }

  function runAction(fn) {
    setButtonsBusy(true);
    setStatus(t('js.auth.waiting', 'Waiting for passkey…'), false);
    Promise.resolve()
      .then(function () {
        ensureSupported();
        return fn();
      })
      .then(function () {
        // Successful navigation handles login/register; add passkey reports below.
      })
      .catch(function (error) {
        setStatus(fullErrorText(error), true);
      })
      .then(function () {
        setButtonsBusy(false);
      });
  }

  document.addEventListener('click', function (event) {
    var target = event.target && event.target.closest ? event.target.closest('[data-auth-action]') : null;
    if (!target) return;
    var action = target.getAttribute('data-auth-action');
    if (action === 'login') {
      event.preventDefault();
      runAction(function () { return loginWithPasskey(currentNext()); });
    } else if (action === 'register') {
      event.preventDefault();
      var input = document.getElementById('register-display-name');
      var name = input ? input.value : '';
      var validationError = validateDisplayName(name);
      if (validationError) {
        setStatus(validationError, true);
        if (input) input.focus();
        return;
      }
      runAction(function () { return registerPasskey(normalizeDisplayNameInput(name), currentNext()); });
    } else if (action === 'add-passkey') {
      event.preventDefault();
      runAction(function () {
        return addPasskey().then(function () {
          setStatus(t('js.auth.passkey_added', 'Passkey added.'), false);
        });
      });
    }
  });

  window.MobikiAuth = {
    base64urlToBuffer: base64urlToBuffer,
    bufferToBase64url: bufferToBase64url,
    bytesToBase64url: bytesToBase64url,
    prepareCreationOptions: prepareCreationOptions,
    prepareRequestOptions: prepareRequestOptions,
    serializeCreationCredential: serializeCreationCredential,
    serializeAssertionCredential: serializeAssertionCredential,
    normalizeDisplayNameInput: normalizeDisplayNameInput,
    validateDisplayName: validateDisplayName,
    registerPasskey: registerPasskey,
    loginWithPasskey: loginWithPasskey,
    addPasskey: addPasskey,
    CEREMONY_COOKIE_PATH: CEREMONY_COOKIE_PATH,
  };
})();
