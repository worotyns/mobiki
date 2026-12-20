/* Mobiki service worker — caches ONLY static assets, never HTML/API/assets/drafts. */
'use strict';

const CACHE_NAME = 'mobiki-static-v3';
// Mermaid (mermaid.bundle.js) is intentionally NOT precached: it is only
// fetched on demand by app.js on pages containing .mermaid-block, and the
// runtime /static/ cache below stores it after the first request.
const PRECACHE_URLS = [
  '/static/css/app.css',
  '/static/js/app.js',
  '/static/js/auth.js',
  '/static/js/editor.bundle.js',
  '/static/vendor/alpine.csp.min.js',
  '/static/icons/icon-192.png',
  '/static/icons/icon-512.png',
  '/manifest.webmanifest',
];

function isCacheablePath(pathname) {
  return (
    pathname.startsWith('/static/') ||
    pathname === '/manifest.webmanifest' ||
    pathname === '/favicon.ico'
  );
}

self.addEventListener('install', function (event) {
  event.waitUntil(
    caches
      .open(CACHE_NAME)
      .then(function (cache) {
        return Promise.all(
          PRECACHE_URLS.map(function (url) {
            return fetch(url, { credentials: 'same-origin', cache: 'reload' })
              .then(function (response) {
                if (response && response.ok) return cache.put(url, response);
                return undefined;
              })
              .catch(function () {
                return undefined;
              });
          })
        );
      })
      .then(function () {
        return self.skipWaiting();
      })
  );
});

self.addEventListener('activate', function (event) {
  event.waitUntil(
    caches
      .keys()
      .then(function (keys) {
        return Promise.all(
          keys
            .filter(function (key) {
              return key !== CACHE_NAME;
            })
            .map(function (key) {
              return caches.delete(key);
            })
        );
      })
      .then(function () {
        return self.clients.claim();
      })
  );
});

self.addEventListener('fetch', function (event) {
  var request = event.request;
  if (!request || request.method !== 'GET') return;

  var url;
  try {
    url = new URL(request.url);
  } catch (err) {
    return;
  }
  if (url.origin !== self.location.origin) return;
  if (!isCacheablePath(url.pathname)) return;

  // Network-first for static assets so a new deployment is picked up on the
  // next load; the cache is the offline fallback. This avoids serving stale
  // CSS/JS forever when the service worker itself has not changed.
  event.respondWith(
    fetch(request, { cache: 'no-cache' })
      .then(function (response) {
        if (response && response.ok && response.type === 'basic') {
          const copy = response.clone();
          caches.open(CACHE_NAME).then(function (cache) {
            cache.put(request, copy).catch(function () {});
          });
        }
        return response;
      })
      .catch(function () {
        return caches.open(CACHE_NAME).then(function (cache) {
          return cache.match(request);
        });
      })
  );
});
