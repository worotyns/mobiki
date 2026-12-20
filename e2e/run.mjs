#!/usr/bin/env node
// Mobiki end-to-end test runner (1.0, issue #38).
//
// Runs against a fresh temporary data directory seeded with `mobiki seed -lang pl`,
// using the system Chrome/Chromium through playwright-core (no bundled browser).
// Authentication uses a CDP virtual WebAuthn authenticator (no test-only bypass).
// Screenshots are written to docs/e2e/1.0.0/.

import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { chromium } from 'playwright-core';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const fixturesDir = path.join(repoRoot, 'e2e', 'fixtures');
const shotsDir = path.join(repoRoot, 'docs', 'e2e', '1.0.0');
const MOD = process.platform === 'darwin' ? 'Meta' : 'Control';

fs.mkdirSync(shotsDir, { recursive: true });

const results = [];
const allConsoleErrors = [];
let tmpDir = '';
let binPath = '';
let configPath = '';
let dataDir = '';
let server = null;
let serverLog = '';
let baseUrl = '';
let browser = null;
let context = null;
let page = null;
let cdp = null;
let authenticatorId = '';
let mainAuthorId = '';
let token1 = '';
let token2 = '';
let stepConsoleErrors = [];
let stepRequests = [];
let stepDialogs = [];

function log(message) {
  process.stdout.write(`${message}\n`);
}

function runCommand(command, args, options = {}) {
  const result = spawnSync(command, args, {
    cwd: options.cwd || repoRoot,
    encoding: 'utf8',
    env: { ...process.env, ...(options.env || {}) },
    timeout: options.timeout || 120000,
  });
  return {
    status: result.status,
    stdout: result.stdout || '',
    stderr: result.stderr || '',
    error: result.error ? String(result.error.message || result.error) : '',
  };
}

async function findFreePort() {
  return await new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, '127.0.0.1', () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
    srv.on('error', reject);
  });
}

function findChrome() {
  const candidates = [
    process.env.CHROME_PATH,
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/Applications/Chromium.app/Contents/MacOS/Chromium',
    '/opt/homebrew/bin/chromium',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
    '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable',
  ].filter(Boolean);
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) return candidate;
  }
  throw new Error('Chrome/Chromium not found; set CHROME_PATH to the browser executable');
}

function assertNoOverflow(label) {
  return page.evaluate(() => {
    const visualWidth = window.visualViewport ? window.visualViewport.width : window.innerWidth;
    const viewport = Math.min(window.innerWidth, visualWidth || window.innerWidth);
    const overflowers = [...document.querySelectorAll('body *')]
      .map((el) => ({ el, rect: el.getBoundingClientRect() }))
      .filter(({ rect }) => rect.right > viewport + 1 || rect.width > viewport + 1)
      .slice(0, 8)
      .map(({ el, rect }) => `${el.tagName.toLowerCase()}${el.id ? '#' + el.id : ''}${typeof el.className === 'string' && el.className ? '.' + el.className.trim().replace(/\s+/g, '.') : ''} (w=${Math.round(rect.width)}, right=${Math.round(rect.right)})`);
    return {
      innerWidth: window.innerWidth,
      viewport,
      docScrollWidth: document.documentElement.scrollWidth,
      bodyScrollWidth: document.body ? document.body.scrollWidth : 0,
      overflowers,
    };
  }).then((dims) => {
    // On mobile emulation window.innerWidth can expand to the layout viewport
    // when content overflows; visualViewport stays at the device width.
    const detail = dims.overflowers.length ? `; overflowing: ${dims.overflowers.join(', ')}` : '';
    assert.ok(
      dims.docScrollWidth <= dims.viewport + 1,
      `${label}: horizontal overflow (document ${dims.docScrollWidth} > viewport ${dims.viewport}${detail})`,
    );
    assert.ok(
      dims.bodyScrollWidth <= dims.viewport + 1,
      `${label}: horizontal overflow (body ${dims.bodyScrollWidth} > viewport ${dims.viewport}${detail})`,
    );
  });
}

async function goto(urlPath, options = {}) {
  const target = urlPath.startsWith('http') ? urlPath : baseUrl + urlPath;
  const response = await page.goto(target, { waitUntil: 'load', timeout: options.timeout || 30000 });
  await page.waitForTimeout(options.settle ?? 120);
  return response;
}

async function shot(name, options = {}) {
  const useJpeg = Boolean(options.jpeg);
  const filePath = path.join(shotsDir, `${name}.${useJpeg ? 'jpg' : 'png'}`);
  const screenshotOptions = {
    path: filePath,
    animations: 'disabled',
    type: useJpeg ? 'jpeg' : 'png',
    ...(useJpeg ? { quality: 80 } : {}),
  };
  if (options.locator) {
    const locator = page.locator(options.locator);
    await locator.scrollIntoViewIfNeeded();
    await page.waitForTimeout(80);
    await locator.screenshot(screenshotOptions);
  } else {
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.waitForTimeout(80);
    await page.screenshot({ ...screenshotOptions, fullPage: Boolean(options.fullPage) });
  }
  log(`  screenshot ${path.relative(repoRoot, filePath)}`);
}

function clearCaptures() {
  stepConsoleErrors = [];
  stepRequests = [];
  stepDialogs = [];
}

function attachPageListeners(target) {
  target.on('console', (msg) => {
    if (msg.type() === 'error') {
      const text = msg.text();
      // Embedded third-party iframes (YouTube/Vimeo) can log their own network
      // or CSP errors inside the iframe; ignore cross-origin console noise.
      const location = msg.location();
      const locUrl = location && location.url ? location.url : '';
      if (locUrl) {
        try {
          if (new URL(locUrl).origin !== new URL(baseUrl).origin) return;
        } catch {
          // Keep malformed locations for inspection.
        }
      } else if (/player\.vimeo\.com|youtube\.com|youtube-nocookie\.com/i.test(text)) {
        return;
      }
      stepConsoleErrors.push(text);
      allConsoleErrors.push(text);
    }
  });
  target.on('pageerror', (err) => {
    const text = `pageerror: ${err.message}`;
    stepConsoleErrors.push(text);
    allConsoleErrors.push(text);
  });
  target.on('dialog', async (dialog) => {
    stepDialogs.push({ type: dialog.type(), message: dialog.message() });
    // A listener is installed so Playwright does not auto-dismiss. Individual
    // steps either handle dialogs with answerDialog() or register their own
    // one-shot listener before triggering the dialog.
  });
  target.on('request', (request) => {
    stepRequests.push(request.url());
  });
}

function assertNoConsoleErrors(allowed = []) {
  const unexpected = stepConsoleErrors.filter(
    (text) => !allowed.some((pattern) => (pattern instanceof RegExp ? pattern.test(text) : text.includes(pattern))),
  );
  assert.deepEqual(unexpected, [], `unexpected console/page errors: ${unexpected.join(' | ')}`);
}

async function answerDialog(answer, action) {
  // Handles window.prompt(value) and window.confirm() dialogs triggered by action.
  const handler = async (dialog) => {
    try {
      if (dialog.type() === 'prompt') await dialog.accept(String(answer ?? ''));
      else await dialog.accept();
    } catch {
      // Ignore if the dialog was already handled.
    }
  };
  page.on('dialog', handler);
  try {
    await action();
  } finally {
    await page.waitForTimeout(80);
    page.off('dialog', handler);
  }
  await page.waitForTimeout(100);
}

async function clickAndMaybeConfirm(action) {
  const handler = async (dialog) => {
    try {
      await dialog.accept();
    } catch {
      // Ignore.
    }
  };
  page.on('dialog', handler);
  try {
    await action();
  } finally {
    await page.waitForTimeout(80);
    page.off('dialog', handler);
  }
}

async function uploadWithFileChooser(action, filePath) {
  const chooserPromise = page.waitForEvent('filechooser', { timeout: 10000 });
  await action();
  const chooser = await chooserPromise;
  await chooser.setFiles(filePath);
}

async function waitEditorStatusPrefix(prefix, timeout = 15000) {
  await page.waitForFunction(
    (expected) => {
      const el = document.querySelector('#editor-status');
      return Boolean(el && (el.textContent || '').startsWith(expected));
    },
    prefix,
    { timeout },
  );
}

async function waitMermaidRendered(timeout = 25000) {
  await page.waitForFunction(
    () => {
      const output = document.querySelector('.mermaid-output');
      if (!output) return false;
      return Boolean(output.querySelector('svg') || output.classList.contains('mermaid-error'));
    },
    null,
    { timeout },
  );
}

async function mcpRpc(token, method, params, expectedStatus = 200) {
  const response = await fetch(`${baseUrl}/mcp`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${token}`,
      'Content-Type': 'application/json',
      Accept: 'application/json',
    },
    body: JSON.stringify({ jsonrpc: '2.0', id: Math.floor(Math.random() * 1000000) + 1, method, params }),
  });
  assert.equal(response.status, expectedStatus, `MCP ${method} status`);
  const body = await response.json();
  return { response, body };
}

async function mcpTool(token, name, args) {
  const { body } = await mcpRpc(token, 'tools/call', { name, arguments: args });
  assert.ok(body.result, `MCP tools/call ${name} returned no result: ${JSON.stringify(body)}`);
  return body.result;
}

function mcpResultText(result) {
  if (result && Array.isArray(result.content) && result.content[0] && typeof result.content[0].text === 'string') {
    return result.content[0].text;
  }
  return '';
}

async function step(name, fn) {
  clearCaptures();
  const started = Date.now();
  try {
    await fn();
    const durationMs = Date.now() - started;
    results.push({ name, status: 'pass', durationMs });
    log(`PASS ${name} (${durationMs} ms)`);
  } catch (error) {
    const durationMs = Date.now() - started;
    results.push({
      name,
      status: 'fail',
      durationMs,
      error: error && error.message ? error.message : String(error),
      stack: error && error.stack ? error.stack : undefined,
      consoleErrors: stepConsoleErrors.slice(),
    });
    log(`FAIL ${name}: ${error && error.message ? error.message : String(error)}`);
    if (error && error.stack) log(error.stack);
    if (stepConsoleErrors.length) log(`Console errors: ${stepConsoleErrors.join(' | ')}`);
    throw error;
  }
}

async function infraStep(name, fn) {
  const started = Date.now();
  try {
    await fn();
    const durationMs = Date.now() - started;
    results.push({ name, status: 'pass', durationMs });
    log(`PASS ${name} (${durationMs} ms)`);
  } catch (error) {
    const durationMs = Date.now() - started;
    results.push({
      name,
      status: 'fail',
      durationMs,
      error: error && error.message ? error.message : String(error),
    });
    log(`FAIL ${name}: ${error && error.message ? error.message : String(error)}`);
    throw error;
  }
}

function writeLastRun(status) {
  const output = {
    generated_at: new Date().toISOString(),
    status,
    environment: {
      node: process.version,
      platform: process.platform,
      arch: process.arch,
      chrome: findChromeSafe(),
      viewport: { width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true },
      seed_language: 'pl',
      auth: 'CDP virtual WebAuthn authenticator (ctap2, internal, resident key, user verified)',
    },
    results,
  };
  const target = path.join(shotsDir, 'last-run.json');
  fs.writeFileSync(target, `${JSON.stringify(output, null, 2)}\n`);
  return target;
}

function findChromeSafe() {
  try {
    return findChrome();
  } catch {
    return 'not found';
  }
}

async function waitForHealthz(timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  let lastError = '';
  while (Date.now() < deadline) {
    try {
      const response = await fetch(`${baseUrl}/healthz`);
      if (response.ok) return;
      lastError = `status ${response.status}`;
    } catch (error) {
      lastError = error.message;
    }
    await new Promise((resolve) => setTimeout(resolve, 120));
  }
  throw new Error(`server did not become healthy: ${lastError}\n${serverLog}`);
}

async function stopServer() {
  if (!server) return;
  const proc = server;
  server = null;
  if (proc.exitCode !== null) return;
  await new Promise((resolve) => {
    const timer = setTimeout(() => {
      proc.kill('SIGKILL');
      resolve();
    }, 5000);
    proc.once('exit', () => {
      clearTimeout(timer);
      resolve();
    });
    proc.kill('SIGTERM');
  });
}

async function stopProcess(proc) {
  if (!proc || proc.exitCode !== null) return;
  await new Promise((resolve) => {
    const timer = setTimeout(() => {
      proc.kill('SIGKILL');
      resolve();
    }, 5000);
    proc.once('exit', () => {
      clearTimeout(timer);
      resolve();
    });
    proc.kill('SIGTERM');
  });
}

async function withAuxServer({ name, lang, seedLang }, fn) {
  const dir = path.join(tmpDir, `aux-${name}`);
  fs.mkdirSync(dir, { recursive: true });
  const port = await findFreePort();
  const auxBase = `http://localhost:${port}`;
  const auxConfigPath = path.join(dir, 'config.json');
  const auxConfig = {
    site_name: `Mobiki ${name}`,
    favicon: '/static/icons/icon-512.png',
    sections: [],
    base_url: auxBase,
    data_dir: path.join(dir, 'data'),
    listen_addr: `127.0.0.1:${port}`,
  };
  if (lang !== undefined) auxConfig.lang = lang;
  fs.writeFileSync(auxConfigPath, `${JSON.stringify(auxConfig, null, 2)}\n`);
  if (seedLang !== undefined) {
    const seedArgs = ['seed', '-config', auxConfigPath];
    if (seedLang !== 'default') seedArgs.push('-lang', seedLang);
    const seeded = runCommand(binPath, seedArgs);
    assert.equal(seeded.status, 0, `aux seed ${seedLang} failed: ${seeded.stderr}${seeded.stdout}`);
    fn.seedResult = seeded;
  }
  let auxLog = '';
  const proc = spawn(binPath, ['-config', auxConfigPath], { stdio: ['ignore', 'pipe', 'pipe'] });
  proc.stdout.on('data', (chunk) => { auxLog += chunk.toString(); });
  proc.stderr.on('data', (chunk) => { auxLog += chunk.toString(); });
  try {
    const deadline = Date.now() + 15000;
    let lastError = '';
    while (Date.now() < deadline) {
      try {
        const response = await fetch(`${auxBase}/healthz`);
        if (response.ok) break;
        lastError = `status ${response.status}`;
      } catch (error) {
        lastError = error.message;
      }
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    if (Date.now() >= deadline) throw new Error(`aux server ${name} did not become healthy: ${lastError}\n${auxLog}`);
    await fn({ baseUrl: auxBase, configPath: auxConfigPath, log: () => auxLog, seed: fn.seedResult });
  } finally {
    await stopProcess(proc);
  }
}

async function setupEnvironment() {
  tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mobiki-e2e-'));
  dataDir = path.join(tmpDir, 'data');
  configPath = path.join(tmpDir, 'config.json');
  binPath = path.join(tmpDir, 'mobiki');

  // Remove screenshots from an earlier run so renamed/removed shots do not linger.
  for (const entry of fs.readdirSync(shotsDir)) {
    if (/^\d.*\.(png|jpg)$/.test(entry)) fs.rmSync(path.join(shotsDir, entry));
  }

  const build = runCommand('go', ['build', '-o', binPath, './cmd/mobiki'], { timeout: 180000 });
  assert.equal(build.status, 0, `go build failed: ${build.stderr}`);
  assert.ok(fs.existsSync(binPath), 'mobiki binary was not built');

  const port = await findFreePort();
  baseUrl = `http://localhost:${port}`;
  const config = {
    site_name: 'Mobiki E2E',
    lang: 'pl',
    favicon: '/static/icons/icon-512.png',
    og_image: '',
    seo: { mode: 'auto', title: '', description: '', keywords: [] },
    sections: [
      { path: 'wiadomosci', title: 'Wiadomości', description: 'Aktualności i komunikaty' },
      { path: 'lokale', title: 'Lokale', description: 'Miejsca i knajpy w mieście' },
      { path: 'spotted', title: 'Spotted', description: 'Ciekawostki z miasta' },
    ],
    base_url: baseUrl,
    data_dir: dataDir,
    listen_addr: `127.0.0.1:${port}`,
    session_ttl: '168h',
    page_lock_ttl: '15m',
    max_asset_bytes: 1048576,
    max_video_bytes: 20000,
    // Exercise the real detached upload worker for the WebM fixture (~8.5 KB):
    // the PNG/PDF fixtures stay below the threshold and use the sync path.
    upload_async_threshold_bytes: 1024,
    asset_storage: {
      backend: 'filesystem',
      s3: { endpoint: '', bucket: '', region: '', prefix: 'assets/', path_style: true },
    },
  };
  fs.writeFileSync(configPath, `${JSON.stringify(config, null, 2)}\n`);

  // Dry-run first: nothing must be written.
  const dryRun = runCommand(binPath, ['seed', '-config', configPath, '-lang', 'pl', '-dry-run']);
  assert.equal(dryRun.status, 0, `seed dry-run failed: ${dryRun.stderr}`);
  assert.match(dryRun.stdout + dryRun.stderr, /would be created|create\?/);
  assert.ok(!fs.existsSync(path.join(dataDir, 'pages', 'warunki')), 'dry-run created page data');

  // Real seed before server start.
  const seed = runCommand(binPath, ['seed', '-config', configPath, '-lang', 'pl']);
  assert.equal(seed.status, 0, `seed failed: ${seed.stderr}`);
  assert.match(seed.stdout, /created\s+warunki/);
  assert.match(seed.stdout, /created\s+jak-korzystac/);
  assert.ok(fs.existsSync(path.join(dataDir, 'pages', 'warunki', 'revisions', '000001', 'page.md')));
  assert.ok(fs.existsSync(path.join(dataDir, 'pages', 'jak-korzystac', 'revisions', '000001', 'page.md')));
  assert.ok(fs.existsSync(path.join(dataDir, 'authors', 'author-mobiki.json')));

  server = spawn(binPath, ['-config', configPath], { stdio: ['ignore', 'pipe', 'pipe'] });
  server.stdout.on('data', (chunk) => { serverLog += chunk.toString(); });
  server.stderr.on('data', (chunk) => { serverLog += chunk.toString(); });
  await waitForHealthz();
}

async function setupBrowser() {
  const chromePath = findChrome();
  browser = await chromium.launch({
    executablePath: chromePath,
    headless: true,
    args: ['--no-sandbox', '--disable-dev-shm-usage'],
  });
  context = await browser.newContext({
    viewport: { width: 390, height: 844 },
    screen: { width: 390, height: 844 },
    deviceScaleFactor: 2,
    isMobile: true,
    hasTouch: true,
    locale: 'pl-PL',
  });
  page = await context.newPage();
  attachPageListeners(page);
  cdp = await context.newCDPSession(page);
  await cdp.send('WebAuthn.enable');
  const added = await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });
  authenticatorId = added.authenticatorId;
}

async function createVirtualPage(browserContext) {
  const contextPage = await browserContext.newPage();
  const session = await browserContext.newCDPSession(contextPage);
  await session.send('WebAuthn.enable');
  const { authenticatorId: id } = await session.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });
  return { contextPage, session, id };
}

async function main() {
  await setupEnvironment();
  await setupBrowser();

  // -------------------------------------------------------------------------
  // 1. Authentication: login/register screen, validation, registration
  // -------------------------------------------------------------------------
  await step('auth-register-and-validation', async () => {
    let response = await goto('/login');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('h1').textContent(), 'Zaloguj się');
    assert.equal(await page.locator('label[for="register-display-name"]').textContent(), 'Imię i nazwisko');
    assert.equal(await page.locator('#passkey-login-button').getAttribute('data-auth-action'), 'login');
    assert.equal(await page.locator('#passkey-register-button').getAttribute('data-auth-action'), 'register');
    assert.equal(await page.locator('meta[name="robots"]').getAttribute('content'), 'noindex');
    await assertNoOverflow('/login');
    await shot('01-login');

    response = await goto('/register');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('h1').textContent(), 'Utwórz autora');
    assert.match(await page.locator('.auth-panel').getAttribute('data-auth-page'), /register/);
    await assertNoOverflow('/register');
    await shot('02-register');

    // Client-side validation of the full name.
    await page.fill('#register-display-name', 'Jan');
    await page.click('#passkey-register-button');
    await page.waitForFunction(() => {
      const el = document.querySelector('#auth-status');
      return Boolean(el && (el.textContent || '').includes('co najmniej dwa wyrazy'));
    });
    assert.equal(new URL(page.url()).pathname, '/register');
    await shot('03-register-validation');

    // Real passkey registration with virtual authenticator.
    await page.fill('#register-display-name', 'Jan Kowalski');
    await page.click('#passkey-register-button');
    await page.waitForURL(`${baseUrl}/`, { timeout: 20000 });
    await page.waitForSelector('.avatar');
    assert.equal((await page.locator('.avatar').textContent()).trim(), 'JK');
    assert.equal(await page.locator('.avatar').getAttribute('href').then((h) => h.startsWith('/author/author-')), true);
    mainAuthorId = (await page.locator('.avatar').getAttribute('href')).split('/').pop();

    // Old display name doesn't leak into header links.
    const headerText = await page.locator('.site-header').innerText();
    assert.ok(!headerText.includes('Jan Kowalski'), 'header must not show the author name');
    assertNoConsoleErrors();
  });

  await step('auth-csrf-and-session-protection', async () => {
    // Signed in: API POST without CSRF is rejected.
    const csrfResult = await page.evaluate(async () => {
      const meta = document.querySelector('meta[name="csrf-token"]');
      const csrf = meta ? meta.content : '';
      const noToken = await fetch('/api/draft', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: '{}',
      });
      const wrongToken = await fetch('/api/draft', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': 'zly-token' },
        body: '{}',
      });
      const goodToken = await fetch('/api/reindex', {
        method: 'POST',
        headers: { 'X-CSRF-Token': csrf, Accept: 'application/json' },
      });
      return {
        csrfLength: csrf.length,
        noTokenStatus: noToken.status,
        noTokenBody: await noToken.json(),
        wrongTokenStatus: wrongToken.status,
        wrongTokenBody: await wrongToken.json(),
        goodTokenStatus: goodToken.status,
        goodTokenBody: await goodToken.json(),
      };
    });
    assert.ok(csrfResult.csrfLength > 0, 'missing CSRF meta token');
    assert.equal(csrfResult.noTokenStatus, 403);
    assert.equal(csrfResult.noTokenBody.code, 'invalid_csrf');
    assert.equal(csrfResult.wrongTokenStatus, 403);
    assert.equal(csrfResult.wrongTokenBody.code, 'invalid_csrf');
    assert.equal(csrfResult.goodTokenStatus, 200);
    assert.equal(csrfResult.goodTokenBody.ok, true);

    // Profile is reachable from the avatar; Sign out lives only in the profile.
    await goto(`/author/${mainAuthorId}`);
    assert.equal(await page.locator('h1').textContent(), 'Jan Kowalski');
    assert.ok(await page.locator('.site-header a[href="/logout"]').count() === 0, 'no sign out link in header');
    assert.ok(await page.locator('.site-footer a[href="/logout"]').count() === 0, 'no sign out link in footer');
    assert.ok(await page.locator('.site-header').innerText().then((t) => !t.includes('Wyloguj się')));

    // Logout screen and logout.
    await goto('/logout');
    assert.equal(await page.locator('h1').textContent(), 'Wyloguj się');
    await Promise.all([
      page.waitForURL(`${baseUrl}/`),
      page.click('form[action="/logout"] button[type="submit"]'),
    ]);
    assert.ok(await page.locator('.avatar-signin').count() === 1);
    assert.equal(await page.locator('.avatar-signin').getAttribute('href'), '/login');

    // Protected pages redirect to /login?next=...
    let response = await goto('/create');
    assert.equal(new URL(page.url()).pathname, '/login');
    assert.equal(new URL(page.url()).searchParams.get('next'), '/create');
    response = await goto('/wiadomosci/nowa/edit');
    assert.equal(new URL(page.url()).pathname, '/login');
    assert.equal(new URL(page.url()).searchParams.get('next'), '/wiadomosci/nowa/edit');
    response = await goto('/new');
    assert.equal(new URL(page.url()).pathname, '/login');
    assert.equal(new URL(page.url()).searchParams.get('next'), '/create');

    // Anonymous API is protected: CSRF first, then authentication.
    const anonResult = await page.evaluate(async () => {
      const csrf = document.querySelector('meta[name="csrf-token"]').content;
      const noCsrf = await fetch('/api/reindex', { method: 'POST' });
      const withCsrf = await fetch('/api/reindex', {
        method: 'POST',
        headers: { 'X-CSRF-Token': csrf, Accept: 'application/json' },
      });
      const badName = await fetch('/api/auth/register/begin', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
        body: JSON.stringify({ display_name: 'Jan' }),
      });
      return {
        noCsrfStatus: noCsrf.status,
        noCsrfBody: await noCsrf.json(),
        withCsrfStatus: withCsrf.status,
        withCsrfBody: await withCsrf.json(),
        badNameStatus: badName.status,
        badNameBody: await badName.json(),
      };
    });
    assert.equal(anonResult.noCsrfStatus, 403);
    assert.equal(anonResult.noCsrfBody.code, 'invalid_csrf');
    assert.equal(anonResult.withCsrfStatus, 401);
    assert.equal(anonResult.withCsrfBody.code, 'unauthorized');
    assert.equal(anonResult.badNameStatus, 400);
    assert.equal(anonResult.badNameBody.code, 'invalid_display_name');
    // Intentional rejected fetch() calls are logged by Chrome as failed resources.
    assertNoConsoleErrors([/status of (403|401|400)/]);
  });

  await step('auth-discoverable-login-add-passkey-and-duplicate-suffix', async () => {
    // Discoverable login with the virtual authenticator, preserving ?next.
    await goto('/login?next=/create');
    await page.click('#passkey-login-button');
    await page.waitForURL(`${baseUrl}/create`, { timeout: 20000 });
    assert.equal(await page.locator('h1').textContent(), 'Utwórz stronę');
    await goto('/');
    assert.equal((await page.locator('.avatar').textContent()).trim(), 'JK');

    // Add another passkey on the profile. Clear only the virtual authenticator
    // credentials (server keeps the old credential) so a second credential is
    // created, then verify login with the new credential works.
    await goto(`/author/${mainAuthorId}`);
    await cdp.send('WebAuthn.clearCredentials', { authenticatorId });
    await page.click('#passkey-add-button');
    await page.waitForFunction(() => {
      const el = document.querySelector('#passkey-add-status');
      return Boolean(el && (el.textContent || '').includes('Klucz dostępu dodany.'));
    }, null, { timeout: 15000 });
    assert.equal(await page.locator('#passkey-add-status').getAttribute('data-state'), null);

    await goto('/logout');
    await Promise.all([
      page.waitForURL(`${baseUrl}/`),
      page.click('form[action="/logout"] button[type="submit"]'),
    ]);
    await goto('/login');
    await page.click('#passkey-login-button');
    await page.waitForURL(`${baseUrl}/`, { timeout: 20000 });
    assert.equal((await page.locator('.avatar').textContent()).trim(), 'JK');

    // Duplicate display name in a separate browser context gets a #2 suffix.
    const dupContext = await browser.newContext({
      viewport: { width: 390, height: 844 },
      deviceScaleFactor: 2,
      isMobile: true,
      hasTouch: true,
      locale: 'pl-PL',
    });
    try {
      const { contextPage, session } = await createVirtualPage(dupContext);
      const dupConsoleErrors = [];
      contextPage.on('console', (m) => { if (m.type() === 'error') dupConsoleErrors.push(m.text()); });
      contextPage.on('pageerror', (e) => dupConsoleErrors.push(`pageerror: ${e.message}`));
      await contextPage.goto(`${baseUrl}/register`, { waitUntil: 'load' });
      await contextPage.fill('#register-display-name', 'Jan Kowalski');
      await contextPage.click('#passkey-register-button');
      await contextPage.waitForURL(`${baseUrl}/`, { timeout: 20000 });
      const dupAuthorUrl = await contextPage.locator('.avatar').getAttribute('href');
      assert.notEqual(dupAuthorUrl, `/author/${mainAuthorId}`);
      await contextPage.goto(`${baseUrl}${dupAuthorUrl}`, { waitUntil: 'load' });
      assert.equal(await contextPage.locator('h1').textContent(), 'Jan Kowalski #2');
      await contextPage.screenshot({ path: path.join(shotsDir, '04-author-duplicate-suffix.png'), animations: 'disabled' });
      assert.deepEqual(dupConsoleErrors, []);
    } finally {
      await dupContext.close();
    }
    assertNoConsoleErrors();
  });

  // -------------------------------------------------------------------------
  // 2. Editor: create page, toolbar, all blocks/assets, autosave, publish
  // -------------------------------------------------------------------------
  const richPath = 'wiadomosci/e2e-editor';
  const richTitle = 'Strona testowa E2E';

  await step('editor-create-rich-page', async () => {
    // With a session /new redirects to /create.
    await goto('/new');
    assert.equal(new URL(page.url()).pathname, '/create');
    assert.equal(await page.locator('h1').textContent(), 'Utwórz stronę');
    await assertNoOverflow('/create');
    await shot('05-create-form');

    await page.fill('#new-path', richPath);
    await page.fill('#new-title', richTitle);
    await page.click('.card button[type="submit"]');
    await page.waitForURL(`${baseUrl}/${richPath}/edit`, { timeout: 15000 });
    await page.waitForSelector('.ProseMirror');
    await page.waitForFunction(() => document.querySelectorAll('.mobiki-toolbar-button').length > 0);
    const pm = page.locator('.ProseMirror');

    // Toolbar: 27 buttons, each with an SVG icon and aria-label, plus groups.
    const buttonCount = await page.locator('.mobiki-toolbar-button').count();
    assert.equal(buttonCount, 27);
    const toolbarInfo = await page.locator('.mobiki-toolbar-button').evaluateAll((buttons) =>
      buttons.map((button) => ({
        command: button.getAttribute('data-command'),
        aria: button.getAttribute('aria-label'),
        hasSvg: Boolean(button.querySelector('svg')),
      })),
    );
    const expectedCommands = [
      'undo', 'redo', 'h1', 'h2', 'h3', 'bold', 'italic', 'bullet-list', 'ordered-list',
      'blockquote', 'code-block', 'mermaid', 'divider', 'link', 'wiki-link', 'image', 'video', 'attachment',
      'table', 'table-add-row', 'table-del-row', 'table-add-col', 'table-del-col', 'table-del',
      'table-align-left', 'table-align-center', 'table-align-right',
    ];
    assert.deepEqual(toolbarInfo.map((b) => b.command), expectedCommands);
    for (const item of toolbarInfo) {
      assert.ok(item.aria && item.aria.length > 0, `toolbar ${item.command} lacks aria-label`);
      assert.equal(item.hasSvg, true, `toolbar ${item.command} lacks SVG icon`);
    }
    assert.equal(await page.locator('.mobiki-toolbar[role="toolbar"]').count(), 1);
    assert.equal(await page.locator('.mobiki-toolbar-group[role="group"]').count(), 7);

    // Single-row toolbar with horizontal scrolling and visible arrow controls.
    const toolbarMetrics = await page.evaluate(() => {
      const el = document.getElementById('editor-toolbar');
      const buttons = [...el.querySelectorAll('.mobiki-toolbar-button')];
      const rows = new Set(buttons.map((button) => Math.round(button.getBoundingClientRect().top)));
      return {
        flexWrap: getComputedStyle(el).flexWrap,
        overflowX: getComputedStyle(el).overflowX,
        rows: rows.size,
        scrollWidth: el.scrollWidth,
        clientWidth: el.clientWidth,
        scrollLeft: el.scrollLeft,
      };
    });
    assert.equal(toolbarMetrics.flexWrap, 'nowrap');
    assert.equal(toolbarMetrics.overflowX, 'auto');
    assert.equal(toolbarMetrics.rows, 1);
    assert.ok(toolbarMetrics.scrollWidth > toolbarMetrics.clientWidth, 'toolbar should overflow on mobile');
    assert.equal(await page.locator('#editor-toolbar-prev').isVisible(), false);
    assert.equal(await page.locator('#editor-toolbar-next').isVisible(), true);
    await page.click('#editor-toolbar-next');
    await page.waitForTimeout(450);
    const scrolledToolbar = await page.evaluate(() => {
      const el = document.getElementById('editor-toolbar');
      return { scrollLeft: el.scrollLeft, prevHidden: document.getElementById('editor-toolbar-prev').hidden };
    });
    assert.ok(scrolledToolbar.scrollLeft > toolbarMetrics.scrollLeft, 'next arrow should scroll toolbar');
    assert.equal(scrolledToolbar.prevHidden, false);
    await page.click('#editor-toolbar-prev');
    await page.waitForTimeout(450);
    await assertNoOverflow('/edit');
    await shot('06-editor-toolbar');

    const command = async (name) => page.click(`[data-command="${name}"]`);
    const type = async (text) => page.keyboard.insertText(text);

    await pm.click();
    // Heading H1.
    await command('h1');
    await type('Nagłówek E2E');
    await page.keyboard.press('Enter');
    // Bold/italic paragraph.
    await type('Pierwszy akapit ');
    await command('bold');
    await type('pogrubiony');
    await command('bold');
    await type(' i ');
    await command('italic');
    await type('kursywa');
    await command('italic');
    await page.keyboard.press('Enter');
    // Bullet list.
    await command('bullet-list');
    await type('punkt jeden');
    await page.keyboard.press('Enter');
    await type('punkt dwa');
    await page.keyboard.press('Enter');
    await page.keyboard.press('Enter');
    // Ordered list.
    await command('ordered-list');
    await type('krok pierwszy');
    await page.keyboard.press('Enter');
    await type('krok drugi');
    await page.keyboard.press('Enter');
    await page.keyboard.press('Enter');
    // H2/H3.
    await command('h2');
    await type('Sekcja H2');
    await page.keyboard.press('Enter');
    await command('h3');
    await type('Podsekcja H3');
    await page.keyboard.press('Enter');
    // Blockquote: Enter at the end exits to a paragraph after the quote.
    await command('blockquote');
    await type('Cytat E2E');
    await page.keyboard.press('Enter');
    await type('Akaput po cytacie');
    await page.keyboard.press('Enter');
    const quoteCheck = await pm.evaluate((root) => {
      const quote = root.querySelector('blockquote');
      if (!quote) return null;
      const next = quote.nextElementSibling;
      return {
        quoteText: quote.textContent.trim(),
        nextTag: next ? next.tagName.toLowerCase() : '',
        nextText: next ? next.textContent.trim() : '',
        insideP: Boolean(root.querySelector('blockquote p:nth-of-type(2)')),
      };
    });
    assert.deepEqual(quoteCheck, {
      quoteText: 'Cytat E2E',
      nextTag: 'p',
      nextText: 'Akaput po cytacie',
      insideP: false,
    });

    // Code block with language selector, then Mod/Ctrl+Enter exits it.
    await command('code-block');
    await type('fmt.Println("hej")');
    await page.waitForFunction(() => !document.querySelector('#editor-code-language').disabled);
    await page.selectOption('#editor-code-language', 'go');
    await page.keyboard.press(`${MOD}+Enter`);
    await page.waitForFunction(() => !document.querySelector('.ProseMirror pre code[class*="language-go"]') === false);
    assert.equal(await pm.locator('pre code.language-go').count(), 1);
    assert.equal(await pm.locator('pre code.language-go').textContent(), 'fmt.Println("hej")');

    // Divider.
    await command('divider');
    assert.equal(await pm.locator('hr').count(), 1);
    await type('Po linii');
    await page.keyboard.press('Enter');

    // External link with external-link icon styling.
    await answerDialog('https://example.com', () => command('link'));
    assert.equal(await pm.locator('a.external-link[href="https://example.com"]').count(), 1);
    await page.keyboard.press('Enter');

    // Wiki link.
    await answerDialog('warunki', () => command('wiki-link'));
    assert.equal(await pm.locator('a[data-wiki-link][href="/warunki"]').count(), 1);
    await page.keyboard.press('Enter');

    // Image upload.
    await uploadWithFileChooser(() => command('image'), path.join(fixturesDir, 'test.png'));
    await waitEditorStatusPrefix('Przesłano test.png');
    await page.waitForFunction(() => document.querySelectorAll('.ProseMirror img').length === 1);
    assert.match(await pm.locator('img').getAttribute('src'), /^\/assets\/asset-[a-z0-9]+$/);
    await page.keyboard.press('Enter');

    // Video dialog: screenshot, then YouTube and Vimeo embed URLs.
    await command('video');
    await page.waitForSelector('.mobiki-video-dialog');
    assert.equal(await page.locator('.mobiki-video-dialog').getAttribute('role'), 'dialog');
    assert.equal(await page.locator('#mobiki-video-dialog-title').textContent(), 'Wstaw wideo');
    assert.equal(await page.locator('[data-video-action="embed"]').count(), 1);
    assert.equal(await page.locator('[data-video-action="upload"]').count(), 1);
    assert.equal(await page.locator('[data-video-action="cancel"]').count(), 1);
    await shot('07-editor-video-dialog');
    await answerDialog('https://www.youtube.com/watch?v=dQw4w9WgXcQ', () => page.click('[data-video-action="embed"]'));
    await page.waitForFunction(() => document.querySelectorAll('.ProseMirror iframe').length === 1);
    assert.match(await pm.locator('iframe').first().getAttribute('src'), /^https:\/\/www\.youtube-nocookie\.com\/embed\/dQw4w9WgXcQ$/);
    await page.keyboard.press('Enter');
    await answerDialog('https://vimeo.com/123456789', async () => {
      await command('video');
      await page.waitForSelector('.mobiki-video-dialog');
      await page.click('[data-video-action="embed"]');
    });
    await page.waitForFunction(() => document.querySelectorAll('.ProseMirror iframe').length === 2);
    assert.match(await pm.locator('iframe[data-provider="vimeo"]').getAttribute('src'), /^https:\/\/player\.vimeo\.com\/video\/123456789$/);
    await page.keyboard.press('Enter');

    // Local video upload.
    await command('video');
    await page.waitForSelector('.mobiki-video-dialog');
    await uploadWithFileChooser(() => page.click('[data-video-action="upload"]'), path.join(fixturesDir, 'video.webm'));
    await waitEditorStatusPrefix('Przesłano video.webm');
    await page.waitForFunction(() => document.querySelectorAll('.ProseMirror video').length === 1);
    assert.match(await pm.locator('video').getAttribute('src'), /^\/assets\/asset-[a-z0-9]+$/);
    // The WebM fixture is above upload_async_threshold_bytes: the detached
    // `mobiki worker assets --once` subprocess must have processed the job.
    assert.match(serverLog, /upload worker finished[\s\S]*processed=1|processed=1[\s\S]*upload worker finished/);
    await page.keyboard.press('Enter');

    // Attachment upload (PDF).
    await uploadWithFileChooser(() => command('attachment'), path.join(fixturesDir, 'attachment.pdf'));
    await waitEditorStatusPrefix('Przesłano attachment.pdf');
    assert.equal(await pm.locator('a').filter({ hasText: 'attachment.pdf' }).count(), 1);
    await page.keyboard.press('Enter');

    // Mermaid block.
    await command('mermaid');
    await page.waitForFunction(() => {
      const sel = document.querySelector('#editor-code-language');
      return sel && sel.value === 'mermaid' && !sel.disabled;
    });
    await type('graph TD\n  A[Start] --> B[Koniec]');
    await page.keyboard.press(`${MOD}+Enter`);
    assert.equal(await pm.locator('pre code.language-mermaid').count(), 1);
    assert.match(await pm.locator('pre code.language-mermaid').textContent(), /graph TD/);

    // Undo/redo basic behavior.
    await type('Do cofniecia');
    await page.waitForTimeout(700);
    assert.ok((await pm.textContent()).includes('Do cofniecia'));
    await command('undo');
    await page.waitForTimeout(150);
    assert.ok(!(await pm.textContent()).includes('Do cofniecia'), 'undo did not remove typed text');
    await command('redo');
    await page.waitForTimeout(150);
    assert.ok((await pm.textContent()).includes('Do cofniecia'), 'redo did not restore typed text');
    await command('undo');
    await page.waitForTimeout(150);
    assert.ok(!(await pm.textContent()).includes('Do cofniecia'));

    // Table: insert 3x3, fill cells, add/delete row and column, align column.
    await command('table');
    await page.waitForSelector('.ProseMirror table');
    const editorTable = pm.locator('table');
    assert.equal(await editorTable.locator('tr').count(), 3);
    assert.equal(await editorTable.locator('th').count(), 3);
    const headerCells = editorTable.locator('th');
    await headerCells.nth(0).click();
    await type('Kolumna A');
    await headerCells.nth(1).click();
    await type('Kolumna B');
    await headerCells.nth(2).click();
    await type('Kolumna C');
    const firstBodyRow = editorTable.locator('tr').nth(1);
    await firstBodyRow.locator('td').nth(0).click();
    await type('Wartość 1');
    await firstBodyRow.locator('td').nth(1).click();
    await type('2');
    await firstBodyRow.locator('td').nth(2).click();
    await type('3');
    // Add/delete row.
    await firstBodyRow.locator('td').nth(0).click();
    await command('table-add-row');
    assert.equal(await editorTable.locator('tr').count(), 4);
    await editorTable.locator('tr').nth(2).locator('td').nth(0).click();
    await command('table-del-row');
    assert.equal(await editorTable.locator('tr').count(), 3);
    // Add/delete column.
    await editorTable.locator('th').nth(0).click();
    await command('table-add-col');
    assert.equal(await editorTable.locator('th').count(), 4);
    await editorTable.locator('th').nth(1).click();
    await command('table-del-col');
    assert.equal(await editorTable.locator('th').count(), 3);
    // Align second column right.
    await editorTable.locator('th').nth(1).click();
    await command('table-align-right');
    const alignedColumn = await page.evaluate(() =>
      [...document.querySelectorAll('.ProseMirror table tr')].map((row) => {
        const cell = row.children[1];
        return cell ? getComputedStyle(cell).textAlign : '';
      }),
    );
    assert.ok(alignedColumn.length >= 2 && alignedColumn.every((align) => align === 'right'), `table column alignment: ${alignedColumn}`);
    assert.equal(await page.locator('.ProseMirror .tableWrapper').count(), 1);

    // Tags + autosave status, then reload restores the draft.
    await page.fill('#page-tags', 'e2e, test');
    await waitEditorStatusPrefix('Zapisano', 12000);
    const savedStatus = (await page.locator('#editor-status').textContent()).trim();
    assert.match(savedStatus, /^Zapisano/);
    await page.evaluate(() => window.scrollTo(0, 0));
    await shot('08-editor-saved');

    await page.reload({ waitUntil: 'load' });
    await page.waitForSelector('.ProseMirror');
    await page.waitForFunction(() => document.querySelectorAll('.mobiki-toolbar-button').length === 27);
    await page.waitForTimeout(300);
    assert.equal(await page.inputValue('#page-title'), richTitle);
    assert.equal(await page.inputValue('#page-tags'), 'e2e, test');
    const restoredText = await page.locator('.ProseMirror').textContent();
    for (const snippet of ['Nagłówek E2E', 'Akaput po cytacie', 'Cytat E2E', 'attachment.pdf', 'graph TD', 'Kolumna A', 'Wartość 1']) {
      assert.ok(restoredText.includes(snippet), `draft reload lost: ${snippet}`);
    }
    assert.equal(await page.locator('.ProseMirror img').count(), 1);
    assert.equal(await page.locator('.ProseMirror video').count(), 1);
    assert.equal(await page.locator('.ProseMirror iframe').count(), 2);
    assert.equal(await page.locator('.ProseMirror table').count(), 1);
    await page.evaluate(() => window.scrollTo(0, 0));
    await shot('09-editor-draft-restored');

    // Another author gets the 423 "Page is being edited" screen while this
    // editor session holds the lock.
    const lockContext = await browser.newContext({
      viewport: { width: 390, height: 844 },
      deviceScaleFactor: 2,
      isMobile: true,
      hasTouch: true,
      locale: 'pl-PL',
    });
    try {
      const { contextPage } = await createVirtualPage(lockContext);
      const lockErrors = [];
      contextPage.on('console', (m) => {
        if (m.type() !== 'error') return;
        const location = m.location();
        const locUrl = location && location.url ? location.url : '';
        if (locUrl) {
          try {
            if (new URL(locUrl).origin !== new URL(baseUrl).origin) return;
          } catch {
            // Keep malformed locations.
          }
        }
        lockErrors.push(m.text());
      });
      contextPage.on('pageerror', (e) => lockErrors.push(`pageerror: ${e.message}`));
      await contextPage.goto(`${baseUrl}/register`, { waitUntil: 'load' });
      await contextPage.fill('#register-display-name', 'Lock Tester');
      await contextPage.click('#passkey-register-button');
      await contextPage.waitForURL(`${baseUrl}/`, { timeout: 20000 });
      const lockedResponse = await contextPage.goto(`${baseUrl}/${richPath}/edit`, { waitUntil: 'load' });
      assert.equal(lockedResponse.status(), 423);
      assert.equal(await contextPage.locator('h1').textContent(), 'Strona jest w trakcie edycji');
      const lockedText = await contextPage.locator('main').innerText();
      assert.ok(lockedText.includes('Jan Kowalski'));
      assert.ok(lockedText.includes('Spróbuj ponownie po wygaśnięciu blokady edycji.'));
      await contextPage.screenshot({ path: path.join(shotsDir, '09b-edit-locked.png'), animations: 'disabled' });
      assert.deepEqual(lockErrors.filter((text) => !/status of 423/.test(text)), []);
    } finally {
      await lockContext.close();
    }

    // Publish and verify the rendered page.
    await Promise.all([
      page.waitForURL(`${baseUrl}/${richPath}`, { timeout: 20000 }),
      page.click('#publish-button'),
    ]);
    await page.waitForSelector('.prose');
    assert.equal(await page.locator('.page-header h1').textContent(), richTitle);
    const prose = page.locator('.prose');
    assert.equal(await prose.locator('h1').textContent(), 'Nagłówek E2E');
    assert.equal(await prose.locator('h2').textContent(), 'Sekcja H2');
    assert.equal(await prose.locator('h3').textContent(), 'Podsekcja H3');
    assert.match(await prose.locator('p').filter({ hasText: 'Pierwszy akapit' }).innerHTML(), /<strong[^>]*>.*pogrubiony<\/strong>/);
    assert.match(await prose.locator('p').filter({ hasText: 'Pierwszy akapit' }).innerHTML(), /<em[^>]*>.*kursywa<\/em>/);
    assert.deepEqual(await prose.locator('ul li').allTextContents(), ['punkt jeden', 'punkt dwa']);
    assert.deepEqual(await prose.locator('ol li').allTextContents(), ['krok pierwszy', 'krok drugi']);
    assert.equal(await prose.locator('blockquote').textContent(), 'Cytat E2E');
    assert.equal(await prose.locator('blockquote + p').textContent(), 'Akaput po cytacie');
    assert.equal(await prose.locator('pre code.language-go').textContent(), 'fmt.Println("hej")');
    assert.equal(await prose.locator('hr').count(), 1);
    const externalLink = prose.locator('a.external-link[href="https://example.com"]');
    assert.equal(await externalLink.count(), 1);
    assert.equal(await externalLink.getAttribute('rel'), 'noopener noreferrer');
    const externalIcon = await externalLink.evaluate((el) => {
      const style = getComputedStyle(el, '::after');
      return {
        content: style.content,
        mask: style.maskImage || style.webkitMaskImage || '',
      };
    });
    assert.notEqual(externalIcon.content, 'none');
    assert.match(externalIcon.mask, /external-link\.svg/);
    assert.equal(await prose.locator('a[data-wiki-link][href="/warunki"]').count(), 1);
    assert.equal(await prose.locator('.wiki-image img').count(), 1);
    assert.match(await prose.locator('.wiki-image img').getAttribute('src'), /^\/assets\/asset-[a-z0-9]+$/);
    assert.equal(await prose.locator('.wiki-video-embed[data-provider="youtube"] iframe').count(), 1);
    assert.equal(await prose.locator('.wiki-video-embed[data-provider="vimeo"] iframe').count(), 1);
    assert.equal(await prose.locator('.wiki-video video').count(), 1);
    assert.equal(await prose.locator('a').filter({ hasText: 'attachment.pdf' }).count(), 1);
    assert.equal(await prose.locator('.mermaid-block').count(), 1);
    await waitMermaidRendered();
    assert.ok(await prose.locator('.mermaid-output svg').count() === 1, 'Mermaid SVG was not rendered');
    assert.equal(await prose.locator('.mermaid-output script, .mermaid-output iframe, .mermaid-output img').count(), 0);
    assert.equal(await prose.locator('.mermaid-output foreignObject').count(), 0, 'Mermaid labels must use SVG text, not foreignObject');
    const diagramText = await prose.locator('.mermaid-output svg').textContent();
    assert.ok(diagramText.includes('Start') && diagramText.includes('Koniec'), `Mermaid diagram labels missing: ${diagramText}`);
    assert.ok(stepRequests.some((url) => url.includes('/static/js/mermaid.bundle.js')), 'Mermaid bundle was not lazy-loaded');
    assert.match(await page.locator('.page-meta').innerText(), /Jan Kowalski/);

    // Rendered table: wrapper, header/body cells, alignment class and escaped content.
    const renderedTable = prose.locator('.table-wrap table');
    assert.equal(await renderedTable.count(), 1);
    assert.deepEqual(await renderedTable.locator('thead th').allTextContents(), ['Kolumna A', 'Kolumna B', 'Kolumna C']);
    assert.deepEqual(await renderedTable.locator('tbody tr').nth(0).locator('td').allTextContents(), ['Wartość 1', '2', '3']);
    assert.equal(await renderedTable.locator('thead th').nth(1).getAttribute('class'), 'align-right');
    assert.equal(await renderedTable.locator('tbody tr').nth(0).locator('td').nth(1).getAttribute('class'), 'align-right');
    const tableBlock = page.locator('.table-wrap');
    await tableBlock.scrollIntoViewIfNeeded();
    await shot('11b-table-rendered', { locator: '.table-wrap' });

    // Asset headers.
    const assetChecks = await page.evaluate(async () => {
      const imgSrc = document.querySelector('.wiki-image img').getAttribute('src');
      const videoSrc = document.querySelector('.wiki-video video').getAttribute('src');
      const att = [...document.querySelectorAll('.prose a')].find((a) => a.textContent.trim() === 'attachment.pdf');
      const results = {};
      for (const [key, url] of [['image', imgSrc], ['video', videoSrc], ['attachment', att.getAttribute('href')]]) {
        const response = await fetch(url);
        results[key] = {
          status: response.status,
          contentType: response.headers.get('content-type'),
          cacheControl: response.headers.get('cache-control'),
          nosniff: response.headers.get('x-content-type-options'),
          disposition: response.headers.get('content-disposition'),
        };
      }
      return results;
    });
    assert.equal(assetChecks.image.status, 200);
    assert.equal(assetChecks.image.contentType, 'image/png');
    assert.match(assetChecks.image.cacheControl, /immutable/);
    assert.equal(assetChecks.image.nosniff, 'nosniff');
    assert.match(assetChecks.image.disposition, /^inline;/);
    assert.equal(assetChecks.video.status, 200);
    assert.equal(assetChecks.video.contentType, 'video/webm');
    assert.match(assetChecks.video.disposition, /^inline;/);
    assert.equal(assetChecks.attachment.status, 200);
    assert.equal(assetChecks.attachment.contentType, 'application/pdf');
    assert.match(assetChecks.attachment.disposition, /^attachment;.*attachment\.pdf/);

    await assertNoOverflow(`/${richPath}`);
    await shot('10-page-published', { fullPage: true, jpeg: true });
    const mermaidBlock = page.locator('.mermaid-block');
    await mermaidBlock.scrollIntoViewIfNeeded();
    await shot('11-mermaid-rendered', { locator: '.mermaid-block' });

    // File-level checks in the temporary data dir.
    const pageDir = path.join(dataDir, 'pages', richPath);
    const current = JSON.parse(fs.readFileSync(path.join(pageDir, 'current.json'), 'utf8'));
    assert.equal(current.current_revision, 1);
    const md = fs.readFileSync(path.join(pageDir, 'revisions', '000001', 'page.md'), 'utf8');
    assert.ok(!md.includes('<!-- block:'), 'page.md must not contain block markers');
    assert.match(md, /^# Nagłówek E2E$/m);
    assert.match(md, /^> Cytat E2E$/m);
    assert.match(md, /^:::video$/m);
    assert.match(md, /```mermaid/);
    assert.match(md, /!\[test\.png\]\(\/assets\/asset-[a-z0-9]+\)/);
    assert.match(md, /^\| Kolumna A \| Kolumna B \| Kolumna C \|$/m);
    assert.match(md, /^\| --- \| ---: \| --- \|$/m);
    assert.match(md, /^\| Wartość 1 \| 2 \| 3 \|$/m);
    const meta = JSON.parse(fs.readFileSync(path.join(pageDir, 'revisions', '000001', 'page.json'), 'utf8'));
    assert.equal(meta.page_id, current.page_id);
    assert.equal(meta.path, richPath);
    assert.equal(meta.updated_by, mainAuthorId);
    assert.ok(Array.isArray(meta.blocks) && meta.blocks.length > 8);
    assert.ok(meta.blocks.some((block) => block.type === 'table'), 'page.json must record the table block');
    const blockIds = meta.blocks.map((block) => block.id);
    assert.equal(new Set(blockIds).size, blockIds.length, 'block IDs must be unique');
    for (const block of meta.blocks) {
      assert.match(block.id, /^block-[A-Za-z0-9_-]+$/);
      assert.equal(block.created_by, mainAuthorId);
      assert.equal(block.updated_by, mainAuthorId);
    }
    assertNoConsoleErrors();
  });

  // -------------------------------------------------------------------------
  // 3. History, revision, diff, restore
  // -------------------------------------------------------------------------
  await step('history-diff-restore', async () => {
    // Edit and publish revision 2 with different content (added + removed lines).
    await goto(`/${richPath}/edit`);
    await page.waitForSelector('.ProseMirror');
    await page.waitForFunction(() => document.querySelectorAll('.mobiki-toolbar-button').length === 27);
    const pm = page.locator('.ProseMirror');
    await pm.click();
    await page.keyboard.press(`${MOD}+A`);
    await page.keyboard.insertText('Wersja druga E2E');
    await page.keyboard.press('Enter');
    await page.keyboard.insertText('Nowy akapit w drugiej wersji.');
    await page.waitForFunction(() => !document.querySelector('.ProseMirror').textContent.includes('Nagłówek E2E'));
    assert.ok((await pm.textContent()).includes('Wersja druga E2E'));
    await waitEditorStatusPrefix('Zapisano', 12000);
    await Promise.all([
      page.waitForURL(`${baseUrl}/${richPath}`, { timeout: 20000 }),
      page.click('#publish-button'),
    ]);
    const proseV2 = await page.locator('.prose').innerText();
    assert.ok(proseV2.includes('Wersja druga E2E'));
    assert.ok(!proseV2.includes('Nagłówek E2E'));
    assert.equal(await page.locator('.page-meta').innerText().then((t) => t.includes('Wersja 2')), true);

    const pageDir = path.join(dataDir, 'pages', richPath);
    assert.equal(JSON.parse(fs.readFileSync(path.join(pageDir, 'current.json'), 'utf8')).current_revision, 2);
    assert.ok(!fs.readFileSync(path.join(pageDir, 'revisions', '000002', 'page.md'), 'utf8').includes('<!-- block:'));

    // History page.
    let response = await goto(`/${richPath}/history`);
    assert.equal(response.status(), 200);
    const rows = page.locator('table.data-table tbody tr');
    assert.equal(await rows.count(), 2);
    const rowsText = await rows.allInnerTexts();
    assert.ok(rowsText.some((text) => text.includes('#1')));
    assert.ok(rowsText.some((text) => text.includes('#2') && text.includes('bieżąca')));
    assert.equal(await page.locator(`a[href="/${richPath}/revisions/1"]`).count(), 1);
    assert.ok(await page.locator(`a[href="/${richPath}/diff/1/2"]`).count() >= 1);
    assert.equal(await page.locator(`form[action="/${richPath}/restore/1"]`).count(), 1);
    await assertNoOverflow(`/${richPath}/history`);
    await shot('12-history');

    // Revision view.
    response = await goto(`/${richPath}/revisions/1`);
    assert.equal(response.status(), 200);
    assert.match(await page.locator('.banner-info').innerText(), /Wersja 1 z 2/);
    assert.ok((await page.locator('.prose').innerText()).includes('Nagłówek E2E'));
    await assertNoOverflow(`/${richPath}/revisions/1`);
    await shot('13-revision');

    // Diff view with added and removed lines.
    response = await goto(`/${richPath}/diff/1/2`);
    assert.equal(response.status(), 200);
    assert.ok(await page.locator('.diff-line.diff-add').count() > 0, 'diff should contain added lines');
    assert.ok(await page.locator('.diff-line.diff-del').count() > 0, 'diff should contain removed lines');
    assert.ok((await page.locator('.diff-line.diff-add .diff-code').allInnerTexts()).some((t) => t.includes('Wersja druga E2E')));
    assert.ok((await page.locator('.diff-line.diff-del .diff-code').allInnerTexts()).some((t) => t.includes('Nagłówek E2E')));
    await assertNoOverflow(`/${richPath}/diff/1/2`);
    await shot('14-diff');

    // Restore revision 1 from the history page -> creates revision 3.
    await goto(`/${richPath}/history`);
    await clickAndMaybeConfirm(() => page.click(`form[action="/${richPath}/restore/1"] button[type="submit"]`));
    await page.waitForURL(`${baseUrl}/${richPath}`, { timeout: 20000 });
    await page.waitForSelector('.prose');
    assert.equal(await page.locator('.prose h1').textContent(), 'Nagłówek E2E');
    assert.ok((await page.locator('.prose').innerText()).includes('Akaput po cytacie'));
    assert.equal(await page.locator('.prose .wiki-image img').count(), 1);
    await waitMermaidRendered();
    assert.equal(await page.locator('.prose .mermaid-output svg').count(), 1);
    assert.equal(await page.locator('.page-meta').innerText().then((t) => t.includes('Wersja 3')), true);

    await goto(`/${richPath}/history`);
    assert.equal(await page.locator('table.data-table tbody tr').count(), 3);
    const historyText = await page.locator('table.data-table tbody').innerText();
    assert.ok(historyText.includes('#1'));
    assert.ok(historyText.includes('#2'));
    assert.ok(historyText.includes('#3') && historyText.includes('bieżąca'));
    assert.equal(JSON.parse(fs.readFileSync(path.join(pageDir, 'current.json'), 'utf8')).current_revision, 3);
    const rev3md = fs.readFileSync(path.join(pageDir, 'revisions', '000003', 'page.md'), 'utf8');
    assert.ok(!rev3md.includes('<!-- block:'));
    assert.match(rev3md, /^# Nagłówek E2E$/m);
    const rev3meta = JSON.parse(fs.readFileSync(path.join(pageDir, 'revisions', '000003', 'page.json'), 'utf8'));
    assert.ok(Array.isArray(rev3meta.blocks) && rev3meta.blocks.length > 8);
    const ids = rev3meta.blocks.map((block) => block.id);
    assert.equal(new Set(ids).size, ids.length);
    assertNoConsoleErrors();
  });

  await step('create-section-page', async () => {
    await goto('/create');
    await page.fill('#new-path', 'lokale/knajpy/browar');
    await page.fill('#new-title', 'Browar E2E');
    await page.click('.card button[type="submit"]');
    await page.waitForURL(`${baseUrl}/lokale/knajpy/browar/edit`, { timeout: 15000 });
    await page.waitForSelector('.ProseMirror');
    await page.locator('.ProseMirror').click();
    await page.keyboard.insertText('Knajpa testowa w E2E.');
    await waitEditorStatusPrefix('Zapisano', 12000);
    await Promise.all([
      page.waitForURL(`${baseUrl}/lokale/knajpy/browar`, { timeout: 20000 }),
      page.click('#publish-button'),
    ]);
    assert.ok((await page.locator('.prose').innerText()).includes('Knajpa testowa w E2E.'));
    assertNoConsoleErrors();
  });

  // -------------------------------------------------------------------------
  // 4. Display name change and profile
  // -------------------------------------------------------------------------
  await step('display-name-change-and-profile', async () => {
    await goto(`/author/${mainAuthorId}`);
    assert.equal(await page.locator('h1').textContent(), 'Jan Kowalski');
    assert.ok(await page.locator('#account-heading').count() === 1);
    assert.equal(await page.locator('#passkey-add-button').count(), 1);
    assert.equal(await page.locator('a[href="/logout"]').filter({ hasText: 'Wyloguj się' }).count(), 1);
    assert.equal(await page.locator('#display-name-heading').count(), 1);
    assert.equal(await page.locator('label[for="display-name-new"]').textContent(), 'Imię i nazwisko');
    assert.equal(await page.locator('#mcp-heading').count(), 1);
    assert.equal(await page.locator('#stats-heading').count(), 1);

    // Invalid single-word display name rejected.
    await page.fill('#display-name-new', 'Kowal');
    await page.click('form[action$="/display-name"] button[type="submit"]');
    await page.waitForFunction(() => document.querySelector('.form-error') !== null);
    assert.equal(await page.locator('h1').textContent(), 'Jan Kowalski');

    // Valid change.
    await page.fill('#display-name-new', 'Kowal Testowy');
    await Promise.all([
      page.waitForURL(`**/author/${mainAuthorId}?name_changed=1`, { timeout: 15000 }),
      page.click('form[action$="/display-name"] button[type="submit"]'),
    ]);
    const visibleName = 'Kowal Testowy (Jan Kowalski)';
    assert.equal(await page.locator('h1').textContent(), visibleName);
    assert.equal((await page.locator('.banner-success').innerText()).includes('Zmieniono imię i nazwisko'), true);
    assert.equal((await page.locator('.avatar').textContent()).trim(), 'KT');

    // New name + previous name visible on page/revision/history author links.
    await goto(`/${richPath}`);
    assert.match(await page.locator('.page-meta').innerText(), /Kowal Testowy \(Jan Kowalski\)/);
    await goto(`/${richPath}/history`);
    assert.match(await page.locator('table.data-table tbody').innerText(), /Kowal Testowy \(Jan Kowalski\)/);

    // Stats are non-zero for the author after publishing.
    await goto(`/author/${mainAuthorId}`);
    const stats = await page.locator('.stat-value').allTextContents();
    assert.ok(stats.some((value) => Number(value) > 0), `expected non-zero stats, got ${stats}`);
    await assertNoOverflow(`/author/${mainAuthorId}`);
    await shot('15-profile', { fullPage: true, jpeg: true });
    assertNoConsoleErrors([/status of 400/]);
  });

  // -------------------------------------------------------------------------
  // 5. MCP tokens, UI, tools, scopes, revoke
  // -------------------------------------------------------------------------
  await step('mcp-tokens-tools-scope-revoke', async () => {
    await goto(`/author/${mainAuthorId}`);
    // Existing self profile.
    assert.equal(await page.locator('#mcp-token-result').isHidden(), true);
    assert.ok(await page.locator('[data-mcp-empty]').count() === 1);

    // Scope checkboxes use normal control sizing (not the full-width text input size).
    const checkboxSizes = await page.locator('input[name="scopes"][type="checkbox"]').evaluateAll((boxes) =>
      boxes.map((box) => {
        const rect = box.getBoundingClientRect();
        return { width: rect.width, height: rect.height };
      }),
    );
    assert.ok(checkboxSizes.length >= 2);
    for (const size of checkboxSizes) {
      assert.ok(size.width >= 14 && size.width <= 24, `checkbox width out of range: ${size.width}`);
      assert.ok(size.height >= 14 && size.height <= 24, `checkbox height out of range: ${size.height}`);
    }

    // Generate full access token (Search + Edit) through the profile UI.
    await page.fill('#mcp-token-name', 'E2E Agent');
    const editCheckbox = page.locator('input[name="scopes"][value="edit"]');
    if (!(await editCheckbox.isChecked())) await editCheckbox.check();
    const searchCheckbox = page.locator('input[name="scopes"][value="search"]');
    if (!(await searchCheckbox.isChecked())) await searchCheckbox.check();
    await page.click('[data-mcp-token-form] button[type="submit"]');
    await page.waitForSelector('#mcp-token-result:not([hidden])', { timeout: 10000 });
    await page.waitForFunction(() => {
      const el = document.querySelector('#mcp-token-value');
      return Boolean(el && (el.textContent || '').startsWith('mobiki_mcp_'));
    });
    token1 = (await page.locator('#mcp-token-value').textContent()).trim();
    assert.match(token1, /^mobiki_mcp_[A-Za-z0-9_-]+_[A-Za-z0-9_-]+$/);
    const configSnippet = await page.locator('#mcp-config-value').textContent();
    const parsedConfig = JSON.parse(configSnippet);
    assert.equal(parsedConfig.mcpServers.mobiki.type, 'http');
    assert.equal(parsedConfig.mcpServers.mobiki.url, `${baseUrl}/mcp`);
    assert.equal(parsedConfig.mcpServers.mobiki.headers.Authorization, `Bearer ${token1}`);
    assert.equal((await page.locator('#mcp-result-scopes').textContent()).trim(), 'Zakresy: search, edit');
    assert.match(await page.locator('[data-mcp-token-list]').innerText(), /E2E Agent/);
    assert.match(await page.locator('[data-mcp-token-list]').innerText(), /search/);
    assert.match(await page.locator('[data-mcp-token-list]').innerText(), /edit/);

    // Public-safe screenshot: mask the one-time token and config snippet.
    await page.evaluate(() => {
      const tokenEl = document.getElementById('mcp-token-value');
      if (tokenEl) tokenEl.textContent = 'mobiki_mcp_***MASKED***';
      const configEl = document.getElementById('mcp-config-value');
      if (configEl) {
        try {
          const cfg = JSON.parse(configEl.textContent);
          cfg.mcpServers.mobiki.headers.Authorization = 'Bearer mobiki_mcp_***MASKED***';
          configEl.textContent = JSON.stringify(cfg, null, 2);
        } catch {
          configEl.textContent = 'mobiki_mcp_***MASKED***';
        }
      }
      document.querySelectorAll('.token-prefix').forEach((el) => { el.textContent = 'mobiki_mcp_***MASKED***'; });
    });
    await shot('16-mcp-token-generated-masked', { locator: '#mcp', jpeg: true });

    // Reload: plaintext token is gone; metadata row remains.
    await page.reload({ waitUntil: 'load' });
    assert.equal(await page.locator('#mcp-token-result').isHidden(), true);
    assert.equal((await page.locator('#mcp-token-value').textContent()).trim(), '');
    const reloadedHtml = await page.content();
    assert.ok(!reloadedHtml.includes(token1), 'plaintext token must not be rendered after reload');
    assert.match(await page.locator('[data-mcp-token-list]').innerText(), /E2E Agent/);
    await page.evaluate(() => {
      document.querySelectorAll('.token-prefix').forEach((el) => { el.textContent = 'mobiki_mcp_***MASKED***'; });
    });
    await shot('17-profile-mcp-active', { locator: '#mcp', jpeg: true });

    // MCP unauthenticated / method checks.
    let response = await fetch(`${baseUrl}/mcp`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'initialize', params: {} }),
    });
    assert.equal(response.status, 401);
    assert.equal(response.headers.get('www-authenticate'), 'Bearer');
    response = await fetch(`${baseUrl}/mcp`, {
      headers: { Authorization: `Bearer ${token1}` },
    });
    assert.equal(response.status, 405);
    response = await fetch(`${baseUrl}/mcp`, {
      method: 'POST',
      headers: { Authorization: 'Bearer mobiki_mcp_invalid_token', 'Content-Type': 'application/json' },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'initialize', params: {} }),
    });
    assert.equal(response.status, 401);

    // initialize: instructions carry writing guidance and no token.
    const init = await mcpRpc(token1, 'initialize', { protocolVersion: '2025-03-26' });
    assert.equal(init.response.headers.get('cache-control'), 'no-store');
    assert.equal(init.body.result.protocolVersion, '2025-03-26');
    assert.equal(init.body.result.serverInfo.name, 'mobiki');
    const instructions = init.body.result.instructions;
    for (const phrase of ['Value over volume', 'concise', 'high-signal', 'voice', 'style', 'language', 'expected_revision', 'padding']) {
      assert.ok(instructions.toLowerCase().includes(phrase.toLowerCase()), `instructions missing: ${phrase}`);
    }
    assert.ok(!instructions.includes(token1), 'instructions must not contain a token');

    // tools/list: 5 tools with guidance descriptions.
    const list = await mcpRpc(token1, 'tools/list');
    const tools = list.body.result.tools;
    assert.deepEqual(tools.map((t) => t.name).sort(), ['create_page', 'edit_page', 'get_page', 'index', 'search_page']);
    for (const tool of tools) {
      assert.ok(tool.description && tool.description.length > 40, `${tool.name} description too short`);
      assert.equal(typeof tool.inputSchema, 'object');
    }
    const byName = Object.fromEntries(tools.map((t) => [t.name, t]));
    assert.match(byName.create_page.description.toLowerCase(), /value over volume/);
    assert.match(byName.create_page.description.toLowerCase(), /concise/);
    assert.match(byName.create_page.description.toLowerCase(), /high-signal/);
    assert.match(byName.create_page.description.toLowerCase(), /padding/);
    assert.match(byName.edit_page.description.toLowerCase(), /voice|style/);
    assert.match(byName.edit_page.description.toLowerCase(), /expected_revision/);
    assert.match(byName.get_page.description.toLowerCase(), /voice|style/);
    assert.match(byName.search_page.description.toLowerCase(), /style|conventions/);
    assert.match(byName.index.description.toLowerCase(), /duplicat|structure|conventions/);

    // create_page: main MCP page and spotted section page.
    let result = await mcpTool(token1, 'create_page', {
      path: 'wiadomosci/e2e',
      title: 'Strona MCP E2E',
      content: '## Utworzone przez MCP\n\nTreść utworzona przez **agenta** MCP.\n\nLink do [[warunki]].',
      tags: ['mcp', 'e2e'],
    });
    assert.equal(result.isError, undefined);
    assert.equal(result.structuredContent.path, 'wiadomosci/e2e');
    assert.equal(result.structuredContent.revision, 1);
    assert.ok(result.structuredContent.block_ids.length >= 3);
    assert.equal(result.structuredContent.author, 'Kowal Testowy (Jan Kowalski)');

    result = await mcpTool(token1, 'create_page', {
      path: 'spotted/port',
      title: 'Port w E2E',
      content: 'Krótka notatka ze **spotted**.',
      tags: ['spotted'],
    });
    assert.equal(result.isError, undefined);
    assert.equal(result.structuredContent.path, 'spotted/port');

    // Duplicate create and invalid path are errors.
    result = await mcpTool(token1, 'create_page', { path: 'wiadomosci/e2e', title: 'Duplikat', content: 'x' });
    assert.equal(result.isError, true);
    assert.match(mcpResultText(result), /already exists/i);
    result = await mcpTool(token1, 'create_page', { path: '../zle', title: 'Zła ścieżka', content: 'x' });
    assert.equal(result.isError, true);

    // XSS content page and unsafe link rejection.
    result = await mcpTool(token1, 'create_page', {
      path: 'testy/xss',
      title: '<script>window.__xss=1</script> XSS',
      content: '<script>window.__xss=1</script>\n\n<img src=x onerror="window.__xss=2">\n\nBezpieczny tekst **E2E**.',
      tags: ['security'],
    });
    assert.equal(result.isError, undefined);
    assert.equal(result.structuredContent.path, 'testy/xss');

    result = await mcpTool(token1, 'create_page', {
      path: 'testy/xss-link',
      title: 'Zły link',
      content: '[zly](javascript:window.__xss=3)',
    });
    assert.equal(result.isError, true);

    // Malicious Mermaid definitions page.
    result = await mcpTool(token1, 'create_page', {
      path: 'testy/mermaid',
      title: 'Mermaid security E2E',
      content: [
        '```mermaid',
        'graph TD',
        '  A["<img src=x onerror=window.__mermaidXss=1>"] --> B["<script>window.__mermaidXss=2</script>"]',
        '```',
        '',
        '```mermaid',
        'graph TD',
        '  K[Start] --> L[Klik]',
        '  click L "javascript:window.__mermaidXss=3"',
        '```',
      ].join('\n'),
      tags: ['security', 'mermaid'],
    });
    assert.equal(result.isError, undefined);

    // get_page, search_page, index.
    result = await mcpTool(token1, 'get_page', { path: 'wiadomosci/e2e' });
    assert.equal(result.isError, undefined);
    assert.equal(result.structuredContent.revision, 1);
    assert.match(result.structuredContent.content, /Utworzone przez MCP/);
    assert.equal(result.structuredContent.author, 'Kowal Testowy (Jan Kowalski)');
    assert.equal(result.structuredContent.url, `${baseUrl}/wiadomosci/e2e`);

    result = await mcpTool(token1, 'search_page', { query: 'Utworzone przez MCP', limit: 5 });
    assert.equal(result.isError, undefined);
    assert.ok(result.structuredContent.results.some((hit) => hit.path === 'wiadomosci/e2e'));

    result = await mcpTool(token1, 'index', { prefix: 'wiadomosci' });
    assert.equal(result.isError, undefined);
    assert.equal(result.structuredContent.prefix, 'wiadomosci');
    const indexedPaths = result.structuredContent.pages.map((entry) => entry.path);
    assert.ok(indexedPaths.includes('wiadomosci/e2e'));
    assert.ok(indexedPaths.includes('wiadomosci/e2e-editor'));

    // edit_page with expected_revision, then conflict on stale revision.
    result = await mcpTool(token1, 'edit_page', {
      path: 'wiadomosci/e2e',
      content: '## Utworzone przez MCP\n\nZaktualizowana treść **agenta** MCP.\n\nLink do [[warunki]].',
      expected_revision: 1,
    });
    assert.equal(result.isError, undefined);
    assert.equal(result.structuredContent.revision, 2);
    result = await mcpTool(token1, 'edit_page', {
      path: 'wiadomosci/e2e',
      content: 'Nie powinno się zapisać.',
      expected_revision: 1,
    });
    assert.equal(result.isError, true);
    assert.match(mcpResultText(result), /Revision conflict/i);
    result = await mcpTool(token1, 'edit_page', { path: 'nie/ma', content: 'x' });
    assert.equal(result.isError, true);
    assert.match(mcpResultText(result), /not found/i);

    // Search-only token via profile UI.
    await page.reload({ waitUntil: 'load' });
    await page.fill('#mcp-token-name', 'Tylko search');
    if (!(await page.locator('input[name="scopes"][value="search"]').isChecked())) {
      await page.locator('input[name="scopes"][value="search"]').check();
    }
    const editBox2 = page.locator('input[name="scopes"][value="edit"]');
    if (await editBox2.isChecked()) await editBox2.uncheck();
    await page.click('[data-mcp-token-form] button[type="submit"]');
    await page.waitForFunction((previous) => {
      const el = document.querySelector('#mcp-token-value');
      return Boolean(el && el.textContent.startsWith('mobiki_mcp_') && el.textContent.trim() !== previous);
    }, token1, { timeout: 10000 });
    token2 = (await page.locator('#mcp-token-value').textContent()).trim();
    assert.notEqual(token2, token1);
    assert.equal((await page.locator('#mcp-result-scopes').textContent()).trim(), 'Zakresy: search');

    const list2 = await mcpRpc(token2, 'tools/list');
    assert.deepEqual(list2.body.result.tools.map((t) => t.name).sort(), ['get_page', 'index', 'search_page']);
    result = await mcpTool(token2, 'get_page', { path: 'wiadomosci/e2e' });
    assert.equal(result.isError, undefined);
    result = await mcpTool(token2, 'create_page', { path: 'testy/niedozwolone', title: 'Nie', content: 'x' });
    assert.equal(result.isError, true);
    assert.match(mcpResultText(result), /Permission denied/i);
    result = await mcpTool(token2, 'edit_page', { path: 'wiadomosci/e2e', content: 'Nie' });
    assert.equal(result.isError, true);
    assert.match(mcpResultText(result), /Permission denied/i);

    // Reload hides token2; both tokens listed; revoke via UI + 401 checks.
    await page.reload({ waitUntil: 'load' });
    assert.ok(!(await page.content()).includes(token2));
    const tokenRows = page.locator('[data-mcp-token-id]');
    assert.equal(await tokenRows.count(), 2);
    const row2 = tokenRows.filter({ hasText: 'Tylko search' });
    await clickAndMaybeConfirm(() => row2.locator('[data-mcp-revoke-button]').click());
    await page.waitForFunction(() => document.querySelectorAll('[data-mcp-token-id]').length === 1);
    assert.equal(await page.locator('[data-mcp-status]').textContent(), 'Token MCP został odwołany.');
    const revoked2 = await fetch(`${baseUrl}/mcp`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${token2}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'initialize', params: {} }),
    });
    assert.equal(revoked2.status, 401);
    assert.equal(revoked2.headers.get('www-authenticate'), 'Bearer');
    // token1 still works.
    const still1 = await mcpRpc(token1, 'ping', {});
    assert.equal(still1.body.result !== undefined, true);

    const row1 = page.locator('[data-mcp-token-id]').filter({ hasText: 'E2E Agent' });
    await clickAndMaybeConfirm(() => row1.locator('[data-mcp-revoke-button]').click());
    await page.waitForSelector('[data-mcp-empty]', { timeout: 10000 });
    assert.equal(await page.locator('[data-mcp-token-id]').count(), 0);
    const revoked1 = await fetch(`${baseUrl}/mcp`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${token1}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'initialize', params: {} }),
    });
    assert.equal(revoked1.status, 401);
    await page.reload({ waitUntil: 'load' });
    assert.equal(await page.locator('[data-mcp-empty]').count(), 1);
    await shot('18-profile-mcp-revoked', { locator: '#mcp', jpeg: true });
    assertNoConsoleErrors();
  });

  // -------------------------------------------------------------------------
  // 6. Public pages, navigation, footer, discovery, sections, 404/400
  // -------------------------------------------------------------------------
  await step('public-home-navigation-footer', async () => {
    const health = await fetch(`${baseUrl}/healthz`);
    assert.equal(health.status, 200);
    assert.match(health.headers.get('content-type'), /text\/plain/);
    assert.equal(health.headers.get('cache-control'), 'no-store');
    assert.equal(await health.text(), 'ok');

    let response = await goto('/');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('.brand').getAttribute('href'), '/');
    assert.ok((await page.locator('.brand').innerText()).includes('Mobiki E2E'));
    assert.equal(await page.locator('.site-header #header-search').count(), 1);
    assert.equal(await page.locator('.site-header form.search-form-header').getAttribute('action'), '/search');
    const assetLinks = await page.evaluate(() => ({
      css: document.querySelector('link[rel="stylesheet"]')?.getAttribute('href') || '',
      app: document.querySelector('script[src*="/static/js/app.js"]')?.getAttribute('src') || '',
    }));
    assert.match(assetLinks.css, /^\/static\/css\/app\.css\?v=[0-9a-f]{12}$/);
    assert.match(assetLinks.app, /^\/static\/js\/app\.js\?v=[0-9a-f]{12}$/);
    assert.equal((await page.locator('.avatar').textContent()).trim(), 'KT');
    assert.equal(await page.locator('.avatar').getAttribute('href'), `/author/${mainAuthorId}`);
    const headerText = await page.locator('.site-header').innerText();
    assert.ok(!headerText.includes('Kowal Testowy'), 'header must not show display name');
    assert.ok(!headerText.includes('Wyloguj się'), 'header must not show sign out');
    assert.equal(await page.locator('.site-header a[href="/logout"]').count(), 0);
    assert.equal(await page.locator('.site-footer a[href="/logout"]').count(), 0);

    // Home main has sections + recent, no search/create forms.
    assert.equal(await page.locator('main form').count(), 0, 'home main must not contain forms');
    assert.equal(await page.locator('main input').count(), 0, 'home main must not contain inputs');
    assert.equal(await page.locator('.home-shell .page-header').count(), 0, 'home should not repeat site name/tagline header');
    assert.equal(await page.locator('#sections-heading').textContent(), 'Sekcje');
    const cardTitles = await page.locator('.home-sections .section-card-title').allInnerTexts();
    assert.deepEqual(cardTitles.slice(0, 3), ['Wiadomości', 'Lokale', 'Spotted']);
    assert.match(await page.locator('.home-sections').innerText(), /Aktualności i komunikaty/);
    assert.ok((await page.locator('.home-recent').innerText()).includes('Strona testowa E2E'));
    assert.ok((await page.locator('.home-recent').innerText()).includes('Kowal Testowy (Jan Kowalski)'));

    // Footer links and attribution.
    const footerText = await page.locator('.site-footer').innerText();
    for (const label of ['Indeks', 'Ostatnie zmiany', 'Losowa strona', 'Utwórz stronę', 'Tego dnia', 'Wkład', 'Na górę']) {
      assert.ok(footerText.includes(label), `footer missing ${label}`);
    }
    for (const href of ['/index', '/recent', '/random', '/create', '/on-this-day', '#top']) {
      assert.ok(await page.locator(`.site-footer a[href="${href}"]`).count() === 1, `footer link ${href}`);
    }
    const contributionsLink = page.locator('.site-footer a.external-link[href="https://github.com/worotyns/mobiki/blob/main/CONTRIBUTIONS.md"]');
    assert.equal(await contributionsLink.count(), 1);
    assert.equal((await contributionsLink.innerText()).trim(), 'Wkład');
    assert.match(footerText, /Obsługiwane przez\s+Mobiki/);
    assert.equal(footerText.includes('©'), false, 'footer should not contain copyright text');
    const attribution = page.locator('.site-footer .footer-powered a.external-link');
    assert.equal(await attribution.getAttribute('href'), 'https://github.com/worotyns/mobiki');
    assert.equal((await attribution.innerText()).trim(), 'Mobiki');
    assert.equal(await page.locator('#top').count(), 1);
    await assertNoOverflow('/');
    await shot('19-home', { fullPage: true, jpeg: true });

    // Header search: compact icon-only button inside the input border, same row.
    const headerSearch = await page.evaluate(() => {
      const form = document.querySelector('.search-form-header');
      const group = form.querySelector('.search-input-group');
      const input = form.querySelector('input[type="search"]');
      const button = form.querySelector('button[type="submit"]');
      const ir = input.getBoundingClientRect();
      const br = button.getBoundingClientRect();
      const gr = group.getBoundingClientRect();
      return {
        inputInGroup: group.contains(input),
        buttonInGroup: group.contains(button),
        buttonText: (button.textContent || '').trim(),
        buttonAria: button.getAttribute('aria-label'),
        buttonTitle: button.getAttribute('title'),
        hasSvg: Boolean(button.querySelector('svg')),
        sameRow: Math.abs((ir.top + ir.bottom) / 2 - (br.top + br.bottom) / 2) < 4,
        buttonWidth: Math.round(br.width),
        buttonRight: Math.round(br.right),
        groupRight: Math.round(gr.right),
      };
    });
    assert.equal(headerSearch.inputInGroup, true);
    assert.equal(headerSearch.buttonInGroup, true);
    assert.equal(headerSearch.buttonText, '');
    assert.equal(headerSearch.buttonAria, 'Szukaj');
    assert.equal(headerSearch.buttonTitle, 'Szukaj');
    assert.equal(headerSearch.hasSvg, true);
    assert.equal(headerSearch.sameRow, true);
    assert.ok(headerSearch.buttonWidth >= 44, `header search button width ${headerSearch.buttonWidth}`);
    assert.ok(headerSearch.buttonRight <= headerSearch.groupRight + 1);

    // Header search submits to /search.
    await page.fill('#header-search', 'warunki');
    await Promise.all([
      page.waitForURL('**/search?q=warunki', { timeout: 10000 }),
      page.locator('.search-form-header button[type="submit"]').click(),
    ]);
    assert.match(await page.locator('#search-results-heading').innerText(), /warunki/i);
    assert.ok((await page.locator('main').innerText()).includes('Warunki i zasady'));
    assertNoConsoleErrors();
  });

  await step('public-seed-pages', async () => {
    let response = await goto('/warunki');
    assert.equal(response.status(), 200);
    assert.equal(await page.title(), 'Warunki i zasady · Mobiki E2E');
    assert.equal(await page.locator('.page-header h1').textContent(), 'Warunki i zasady');
    assert.equal(await page.locator('.tags .tag').first().textContent(), 'meta');
    assert.ok((await page.locator('.prose h2').first().textContent()).includes('Jak działa wiki'));
    assert.equal(await page.locator('.prose a[data-wiki-link][href="/jak-korzystac"]').count(), 1);
    assert.equal(await page.locator('.prose a.external-link[href^="https://github.com/worotyns/mobiki"]').count(), 1);
    assert.ok((await page.locator('section[aria-labelledby="backlinks-heading"]').innerText()).includes('Jak korzystać z wiki'));
    assert.equal(await page.locator('.mermaid-block').count(), 0);
    assert.equal(stepRequests.some((url) => url.includes('/static/js/mermaid.bundle.js')), false);
    await assertNoOverflow('/warunki');
    await shot('20-warunki', { fullPage: true, jpeg: true });

    const richResponse = await goto('/jak-korzystac');
    assert.equal(richResponse.status(), 200);
    assert.equal(await page.title(), 'Jak korzystać z wiki · Mobiki E2E');
    assert.ok((await page.locator('.prose h2').allInnerTexts()).some((t) => t.includes('Poruszanie się po wiki')));
    assert.equal(await page.locator('.prose a[data-wiki-link][href="/warunki"]').count() >= 1, true);
    assert.ok(await page.locator('.prose pre code.language-go').count() >= 1 || await page.locator('.prose pre code').count() >= 1);
    assert.ok(await page.locator('.prose ul li').count() >= 4);
    assert.ok((await page.locator('section[aria-labelledby="backlinks-heading"]').count()) >= 1);
    assert.equal(await page.locator('.mermaid-block').count(), 0);
    assert.equal(stepRequests.some((url) => url.includes('/static/js/mermaid.bundle.js')), false);
    await assertNoOverflow('/jak-korzystac');
    await shot('21-jak-korzystac', { fullPage: true, jpeg: true });
    assertNoConsoleErrors();
  });

  await step('public-discovery-pages', async () => {
    // /index
    let response = await goto('/index');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('.page-header h1').textContent(), 'Indeks');
    const indexTitles = await page.locator('.index-section-title').allInnerTexts();
    assert.deepEqual(indexTitles.slice(0, 3).map((t) => t.replace(/\s+\d+.*$/, '')), ['Wiadomości', 'Lokale', 'Spotted']);
    const indexText = await page.locator('main').innerText();
    for (const path of ['warunki', 'jak-korzystac', 'wiadomosci/e2e-editor', 'wiadomosci/e2e', 'lokale/knajpy/browar', 'spotted/port']) {
      assert.ok(indexText.includes(path), `/index missing ${path}`);
    }
    assert.equal(await page.locator('.breadcrumbs').count(), 1);
    await assertNoOverflow('/index');
    await shot('22-index', { fullPage: true, jpeg: true });

    // /recent
    response = await goto('/recent');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('.page-header h1').textContent(), 'Ostatnie zmiany');
    const recentText = await page.locator('main').innerText();
    assert.ok(recentText.includes('Strona MCP E2E') || recentText.includes('Port w E2E'));
    assert.ok(recentText.includes('Kowal Testowy (Jan Kowalski)'));
    await assertNoOverflow('/recent');
    await shot('23-recent');

    // /random redirects to a valid page.
    const randomResponse = await fetch(`${baseUrl}/random`, { redirect: 'manual' });
    assert.equal(randomResponse.status, 302);
    const randomLocation = randomResponse.headers.get('location');
    assert.ok(randomLocation && randomLocation !== '/random' && randomLocation !== '/');
    const randomTarget = await fetch(`${baseUrl}${randomLocation}`);
    assert.equal(randomTarget.status, 200);

    // /search?q=
    response = await goto('/search?q=MCP');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('.page-header h1').textContent(), 'Szukaj');
    assert.match(await page.locator('#search-results-heading').innerText(), /MCP/i);
    const searchText = await page.locator('main').innerText();
    assert.ok(searchText.includes('Strona MCP E2E'));
    const searchPageForm = await page.evaluate(() => {
      const form = document.querySelector('.search-page-form');
      const group = form.querySelector('.search-input-group');
      const input = form.querySelector('input[type="search"]');
      const button = form.querySelector('button[type="submit"]');
      const ir = input.getBoundingClientRect();
      const br = button.getBoundingClientRect();
      return {
        buttonText: (button.textContent || '').trim(),
        buttonAria: button.getAttribute('aria-label'),
        hasSvg: Boolean(button.querySelector('svg')),
        sameRow: Math.abs((ir.top + ir.bottom) / 2 - (br.top + br.bottom) / 2) < 4,
        buttonToRight: br.left >= ir.right - 1,
        buttonWidth: Math.round(br.width),
        groupContainsBoth: group.contains(input) && group.contains(button),
      };
    });
    assert.equal(searchPageForm.buttonText, '');
    assert.equal(searchPageForm.buttonAria, 'Szukaj');
    assert.equal(searchPageForm.hasSvg, true);
    assert.equal(searchPageForm.sameRow, true);
    assert.equal(searchPageForm.buttonToRight, true);
    assert.equal(searchPageForm.groupContainsBoth, true);
    assert.ok(searchPageForm.buttonWidth >= 44);
    await assertNoOverflow('/search?q=MCP');
    await shot('24-search');

    response = await goto('/search?q=nieistniejacexyz');
    assert.equal(response.status(), 200);
    assert.ok((await page.locator('main').innerText()).includes('Żadna strona nie pasuje do wyszukiwania.'));

    // /on-this-day empty state.
    response = await goto('/on-this-day');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('.page-header h1').textContent(), 'Tego dnia');
    assert.ok((await page.locator('.empty-state').innerText()).includes('Tego dnia w poprzednich latach nie edytowano żadnych stron.'));
    await assertNoOverflow('/on-this-day');
    await shot('25-on-this-day-empty');

    // Create a historical revision fixture in the temporary data directory
    // (previous year, same month/day) and verify the populated state.
    const now = new Date();
    const past = new Date(now.getTime());
    past.setFullYear(now.getFullYear() - 1);
    past.setHours(12, 0, 0, 0);
    const pastIso = past.toISOString();
    const sourceDir = path.join(dataDir, 'pages', 'warunki');
    const fixtureDir = path.join(dataDir, 'pages', 'rocznica');
    fs.cpSync(sourceDir, fixtureDir, { recursive: true });
    const fixtureMetaPath = path.join(fixtureDir, 'revisions', '000001', 'page.json');
    const fixtureMeta = JSON.parse(fs.readFileSync(fixtureMetaPath, 'utf8'));
    const fixturePageId = 'page-e2e000000000001';
    fixtureMeta.page_id = fixturePageId;
    fixtureMeta.path = 'rocznica';
    fixtureMeta.title = 'Rocznica testowa';
    fixtureMeta.created_at = pastIso;
    fixtureMeta.updated_at = pastIso;
    fixtureMeta.created_by = 'author-mobiki';
    fixtureMeta.updated_by = 'author-mobiki';
    fixtureMeta.tags = ['rocznica'];
    fixtureMeta.published_revision = 1;
    for (const block of fixtureMeta.blocks) {
      block.created_at = pastIso;
      block.updated_at = pastIso;
      block.created_by = 'author-mobiki';
      block.updated_by = 'author-mobiki';
    }
    fs.writeFileSync(fixtureMetaPath, `${JSON.stringify(fixtureMeta, null, 2)}\n`);
    fs.writeFileSync(path.join(fixtureDir, 'current.json'), `${JSON.stringify({ schema_version: 1, page_id: fixturePageId, current_revision: 1 }, null, 2)}\n`);
    fs.writeFileSync(path.join(fixtureDir, 'revisions', '000001', 'page.md'), '# Rocznica testowa\n\nStrona z zeszłego roku.\n');

    await goto('/on-this-day');
    const pastYear = String(past.getFullYear());
    const historyText = await page.locator('main').innerText();
    assert.ok(historyText.includes(pastYear), 'on-this-day missing past year group');
    assert.ok(historyText.includes('Rocznica testowa'));
    assert.ok(historyText.includes('rocznica'));
    assert.equal(await page.locator('a[href="/rocznica"]').count(), 1);
    assert.equal(await page.locator('a[href="/rocznica/revisions/1"]').count(), 1);
    assert.ok(historyText.includes('Mobiki Team'));
    await assertNoOverflow('/on-this-day');
    await shot('26-on-this-day-history');

    // Contributions live in the repository (CONTRIBUTIONS.md), not as a wiki page/route.
    response = await goto('/contributions');
    assert.equal(response.status(), 404);
    assert.equal(await page.locator('h1').textContent(), 'Nie znaleziono strony');
    await assertNoOverflow('/contributions');

    // 404 for a missing page with "Create this page".
    response = await goto('/nie-ma-takiej-strony-e2e');
    assert.equal(response.status(), 404);
    assert.equal(await page.locator('h1').textContent(), 'Nie znaleziono strony');
    const createLink = page.locator('a').filter({ hasText: 'Utwórz tę stronę' });
    assert.equal(await createLink.getAttribute('href'), '/nie-ma-takiej-strony-e2e/edit');
    assert.ok((await page.locator('main').innerText()).includes('nie-ma-takiej-strony-e2e'));
    await assertNoOverflow('/nie-ma-takiej-strony-e2e');
    await shot('28-not-found');

    // 400 for an invalid path; traversal attempt is rejected too.
    response = await goto('/Zly_Path');
    assert.equal(response.status(), 400);
    assert.equal(await page.locator('h1').textContent(), 'Nieprawidłowa ścieżka strony');
    assert.ok((await page.locator('main').innerText()).includes('nie jest prawidłową ścieżką strony'));
    const traversal = await fetch(`${baseUrl}/..%2f..%2fetc%2fpasswd`);
    assert.equal(traversal.status, 400);
    const reserved = await fetch(`${baseUrl}/author/%2e%2e/displays-name`, { redirect: 'manual' });
    assert.ok([400, 403, 404].includes(reserved.status));

    // 500 for a corrupt page in the temporary data dir (safe fixture).
    const corruptDir = path.join(dataDir, 'pages', 'zepsuta');
    fs.mkdirSync(path.join(corruptDir, 'revisions', '000001'), { recursive: true });
    fs.writeFileSync(path.join(corruptDir, 'current.json'), '{ invalid json');
    response = await goto('/zepsuta');
    assert.equal(response.status(), 500);
    assert.equal(await page.locator('h1').textContent(), 'Błąd danych strony');
    assert.ok((await page.locator('main').innerText()).includes('Nie udało się wczytać danych tej strony.'));
    await assertNoOverflow('/zepsuta');
    await shot('28b-corrupt-page-500');
    assertNoConsoleErrors([/status of (404|400|500)/]);
  });

  await step('public-sections-breadcrumbs', async () => {
    // Auto-index for configured top-level section with children.
    let response = await goto('/wiadomosci');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('.page-header h1').textContent(), 'Wiadomości');
    assert.ok((await page.locator('.page-header').innerText()).includes('Aktualności i komunikaty'));
    const crumbs = await page.locator('.breadcrumbs li').allInnerTexts();
    assert.deepEqual(crumbs.map((t) => t.trim()), ['Strona główna', 'Wiadomości']);
    assert.equal(await page.locator('.breadcrumbs a[href="/"]').count(), 1);
    assert.equal(await page.locator('.breadcrumbs [aria-current="page"]').count(), 1);
    const pagesText = await page.locator('#section-pages-heading + ul').innerText();
    assert.ok(pagesText.includes('Strona testowa E2E'));
    assert.ok(pagesText.includes('Strona MCP E2E'));
    assert.equal(await page.locator('a').filter({ hasText: 'Utwórz tę stronę' }).getAttribute('href'), '/wiadomosci/edit');
    await assertNoOverflow('/wiadomosci');
    await shot('29-section-wiadomosci');

    // /lokale has a subsection /lokale/knajpy.
    response = await goto('/lokale');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('.page-header h1').textContent(), 'Lokale');
    assert.ok((await page.locator('.page-header').innerText()).includes('Miejsca i knajpy w mieście'));
    assert.equal(await page.locator('#section-subsections-heading').count(), 1);
    const subCard = page.locator('.section-block .section-card');
    assert.equal(await subCard.count(), 1);
    assert.match(await subCard.innerText(), /Knajpy/);
    assert.equal(await subCard.locator('a').first().getAttribute('href'), '/lokale/knajpy');
    await assertNoOverflow('/lokale');
    await shot('30-section-lokale');

    // Nested auto-index /lokale/knajpy with breadcrumbs.
    response = await goto('/lokale/knajpy');
    assert.equal(response.status(), 200);
    assert.equal(await page.locator('.page-header h1').textContent(), 'Knajpy');
    const nestedCrumbs = (await page.locator('.breadcrumbs li').allInnerTexts()).map((t) => t.trim());
    assert.deepEqual(nestedCrumbs, ['Strona główna', 'Lokale', 'Knajpy']);
    assert.equal(await page.locator('.breadcrumbs a[href="/"]').count(), 1);
    assert.equal(await page.locator('.breadcrumbs a[href="/lokale"]').count(), 1);
    const nestedText = await page.locator('#section-pages-heading + ul').innerText();
    assert.ok(nestedText.includes('Browar E2E'));
    assert.ok(nestedText.includes('lokale/knajpy/browar'));
    await assertNoOverflow('/lokale/knajpy');
    await shot('31-section-lokale-knajpy');

    // Page with breadcrumbs (configured section label + current page title).
    response = await goto('/lokale/knajpy/browar');
    assert.equal(response.status(), 200);
    const pageCrumbs = (await page.locator('.breadcrumbs li').allInnerTexts()).map((t) => t.trim());
    assert.deepEqual(pageCrumbs, ['Strona główna', 'Lokale', 'Knajpy', 'Browar E2E']);
    assert.equal(await page.locator('.breadcrumbs a[href="/lokale"]').count(), 1);
    assert.equal(await page.locator('.breadcrumbs a[href="/lokale/knajpy"]').count(), 1);
    await assertNoOverflow('/lokale/knajpy/browar');
    await shot('32-page-breadcrumbs');
    assertNoConsoleErrors();
  });

  await step('public-author-profiles', async () => {
    // Another author's public profile has no self-only controls.
    const otherContext = await browser.newContext({
      viewport: { width: 390, height: 844 },
      deviceScaleFactor: 2,
      isMobile: true,
      hasTouch: true,
      locale: 'pl-PL',
    });
    try {
      const { contextPage, session } = await createVirtualPage(otherContext);
      const errors = [];
      contextPage.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()); });
      await contextPage.goto(`${baseUrl}/register`, { waitUntil: 'load' });
      await contextPage.fill('#register-display-name', 'Anna Testowa');
      await contextPage.click('#passkey-register-button');
      await contextPage.waitForURL(`${baseUrl}/`, { timeout: 20000 });
      await contextPage.goto(`${baseUrl}/author/${mainAuthorId}`, { waitUntil: 'load' });
      assert.equal(await contextPage.locator('h1').textContent(), 'Kowal Testowy (Jan Kowalski)');
      assert.equal(await contextPage.locator('#account-heading').count(), 0);
      assert.equal(await contextPage.locator('#mcp-heading').count(), 0);
      assert.equal(await contextPage.locator('#display-name-heading').count(), 0);
      assert.equal(await contextPage.locator('a[href="/logout"]').count(), 0);
      assert.equal(await contextPage.locator('#passkey-add-button').count(), 0);
      assert.equal(await contextPage.locator('#maintenance-heading').count(), 0);
      assert.equal(await contextPage.locator('#stats-heading').count(), 1);
      const stats = await contextPage.locator('.stat-value').allTextContents();
      assert.ok(stats.some((value) => Number(value) > 0));
      const dims = await contextPage.evaluate(() => ({ sw: document.documentElement.scrollWidth, iw: window.innerWidth }));
      assert.ok(dims.sw <= dims.iw + 1, 'public author profile overflows horizontally');
      await contextPage.screenshot({ path: path.join(shotsDir, '33-author-public.jpg'), type: 'jpeg', quality: 80, fullPage: true, animations: 'disabled' });
      assert.deepEqual(errors, []);
    } finally {
      await otherContext.close();
    }

    // Invalid and unknown author IDs.
    await goto('/author/not-an-author-id');
    assert.equal(await page.locator('h1').count(), 1);
    const respBad = await fetch(`${baseUrl}/author/not-an-author-id`);
    assert.equal(respBad.status, 400);
    const respMissing = await fetch(`${baseUrl}/author/author-00000000`);
    assert.equal(respMissing.status, 404);
    assertNoConsoleErrors([/status of 400/]);
  });

  // -------------------------------------------------------------------------
  // 7. SEO / OG / favicon / PWA / Mermaid / security
  // -------------------------------------------------------------------------
  await step('seo-og-favicon', async () => {
    let response = await goto(`/${richPath}`);
    assert.equal(response.status(), 200);
    const head = await page.evaluate(() => {
      const meta = (selector) => {
        const el = document.querySelector(selector);
        return el ? el.getAttribute('content') : null;
      };
      return {
        title: document.title,
        description: meta('meta[name="description"]'),
        keywords: meta('meta[name="keywords"]'),
        canonical: document.querySelector('link[rel="canonical"]')?.getAttribute('href') || null,
        robots: meta('meta[name="robots"]'),
        ogTitle: meta('meta[property="og:title"]'),
        ogDescription: meta('meta[property="og:description"]'),
        ogType: meta('meta[property="og:type"]'),
        ogUrl: meta('meta[property="og:url"]'),
        ogImage: meta('meta[property="og:image"]'),
        ogSiteName: meta('meta[property="og:site_name"]'),
        twitterCard: meta('meta[name="twitter:card"]'),
        twitterTitle: meta('meta[name="twitter:title"]'),
        twitterDescription: meta('meta[name="twitter:description"]'),
        twitterImage: meta('meta[name="twitter:image"]'),
        favicon: document.querySelector('link[rel="icon"]')?.getAttribute('href') || null,
        faviconType: document.querySelector('link[rel="icon"]')?.getAttribute('type') || null,
        appleTouch: document.querySelector('link[rel="apple-touch-icon"]')?.getAttribute('href') || null,
      };
    });
    assert.equal(head.title, `${richTitle} · Mobiki E2E`);
    assert.ok(head.description && head.description.length > 10);
    assert.ok(head.description.length <= 200);
    assert.match(head.keywords, /e2e/);
    assert.match(head.keywords, /test/);
    assert.equal(head.canonical, `${baseUrl}/${richPath}`);
    assert.equal(head.robots, null);
    assert.equal(head.ogTitle, `${richTitle} · Mobiki E2E`);
    assert.equal(head.ogDescription, head.description);
    assert.equal(head.ogType, 'article');
    assert.equal(head.ogUrl, `${baseUrl}/${richPath}`);
    assert.equal(head.ogImage, `${baseUrl}/og/${richPath}.svg`);
    assert.equal(head.ogSiteName, 'Mobiki E2E');
    assert.equal(head.twitterCard, 'summary_large_image');
    assert.equal(head.twitterTitle, head.ogTitle);
    assert.equal(head.twitterDescription, head.description);
    assert.equal(head.twitterImage, head.ogImage);
    assert.equal(head.favicon, '/static/icons/icon-512.png');
    assert.equal(head.faviconType, 'image/png');
    assert.equal(head.appleTouch, '/static/icons/icon-512.png');

    // Home metadata.
    await goto('/');
    const homeHead = await page.evaluate(() => {
      const meta = (selector) => {
        const el = document.querySelector(selector);
        return el ? el.getAttribute('content') : null;
      };
      return {
        title: document.title,
        description: meta('meta[name="description"]'),
        canonical: document.querySelector('link[rel="canonical"]')?.getAttribute('href') || null,
        ogType: meta('meta[property="og:type"]'),
        ogImage: meta('meta[property="og:image"]'),
        ogUrl: meta('meta[property="og:url"]'),
        twitterCard: meta('meta[name="twitter:card"]'),
      };
    });
    assert.equal(homeHead.title, 'Mobiki E2E');
    assert.ok(homeHead.description && homeHead.description.length > 10);
    assert.equal(homeHead.canonical, `${baseUrl}/`);
    assert.equal(homeHead.ogType, 'website');
    assert.equal(homeHead.ogImage, `${baseUrl}/og/home.svg`);
    assert.equal(homeHead.ogUrl, `${baseUrl}/`);
    assert.equal(homeHead.twitterCard, 'summary_large_image');

    // System screens omit OG/Twitter and are noindex.
    const loginHtml = await (await fetch(`${baseUrl}/login`)).text();
    assert.ok(loginHtml.includes('name="robots" content="noindex"'));
    assert.ok(!loginHtml.includes('property="og:title"'));
    assert.ok(!loginHtml.includes('name="twitter:card"'));

    // OG SVG endpoint.
    response = await fetch(`${baseUrl}/og/${richPath}.svg`);
    assert.equal(response.status, 200);
    assert.equal(response.headers.get('content-type'), 'image/svg+xml; charset=utf-8');
    assert.equal(response.headers.get('cache-control'), 'public, max-age=300');
    assert.equal(response.headers.get('x-content-type-options'), 'nosniff');
    const ogSvg = await response.text();
    assert.match(ogSvg, /^<svg\b/);
    assert.match(ogSvg, /viewBox="0 0 1200 630"/);
    assert.ok(ogSvg.includes('Mobiki E2E'));
    assert.ok(ogSvg.includes(richTitle));
    assert.ok(!/<script\b/i.test(ogSvg));
    assert.ok(!/javascript:/i.test(ogSvg));
    const homeOg = await fetch(`${baseUrl}/og/home.svg`);
    assert.equal(homeOg.status, 200);
    const homeOgSvg = await homeOg.text();
    assert.ok(homeOgSvg.includes('Mobiki E2E'));
    assert.equal((await fetch(`${baseUrl}/og/nie-ma-takiej.svg`)).status, 404);
    assert.equal((await fetch(`${baseUrl}/og/${richPath}`)).status, 404);
    assert.equal((await fetch(`${baseUrl}/og/${richPath}.svg`, { method: 'HEAD' })).status, 200);
    // POST without CSRF is stopped by CSRF middleware; with a valid CSRF token
    // the OG route itself returns 405 Method Not Allowed.
    const ogPostStatus = await page.evaluate(async (path) => {
      const csrf = document.querySelector('meta[name="csrf-token"]').content;
      const response = await fetch(`/og/${path}.svg`, { method: 'POST', headers: { 'X-CSRF-Token': csrf } });
      return response.status;
    }, richPath);
    assert.equal(ogPostStatus, 405);

    // Render the OG SVG card to a PNG for visual verification.
    const ogContext = await browser.newContext({ viewport: { width: 1200, height: 630 }, deviceScaleFactor: 1 });
    const ogPage = await ogContext.newPage();
    try {
      const ogResponse = await ogPage.goto(`${baseUrl}/og/${richPath}.svg`, { waitUntil: 'load' });
      assert.equal(ogResponse.status(), 200);
      await ogPage.waitForTimeout(150);
      await ogPage.screenshot({ path: path.join(shotsDir, '34-og-image.png'), animations: 'disabled' });
    } finally {
      await ogContext.close();
    }

    // Favicon: configured favicon and /favicon.ico redirect.
    const ico = await fetch(`${baseUrl}/favicon.ico`, { redirect: 'manual' });
    assert.equal(ico.status, 302);
    assert.equal(ico.headers.get('location'), '/static/icons/icon-512.png');
    const icon = await fetch(`${baseUrl}/static/icons/icon-512.png`);
    assert.equal(icon.status, 200);
    assert.equal(icon.headers.get('content-type'), 'image/png');
    assertNoConsoleErrors([/status of 405/]);
  });

  await step('pwa-manifest-service-worker', async () => {
    const manifestResponse = await fetch(`${baseUrl}/manifest.webmanifest`);
    assert.equal(manifestResponse.status, 200);
    assert.match(manifestResponse.headers.get('content-type'), /application\/manifest\+json/);
    const manifest = await manifestResponse.json();
    assert.equal(manifest.start_url, '/');
    assert.equal(manifest.scope, '/');
    assert.equal(manifest.display, 'standalone');
    assert.ok(manifest.icons.some((icon) => icon.sizes === '192x192'));
    assert.ok(manifest.icons.some((icon) => icon.sizes === '512x512'));

    const swResponse = await fetch(`${baseUrl}/sw.js`);
    assert.equal(swResponse.status, 200);
    assert.match(swResponse.headers.get('content-type'), /javascript/);
    const swText = await swResponse.text();
    assert.ok(swText.includes('mobiki-static-v3'));
    assert.ok(swText.includes("pathname.startsWith('/static/')"));
    assert.ok(swText.includes("cache: 'no-cache'"), 'service worker should revalidate static assets (network-first)');

    // Clean context: register SW on a page without Mermaid, inspect cache.
    const pwaContext = await browser.newContext({
      viewport: { width: 390, height: 844 },
      deviceScaleFactor: 2,
      isMobile: true,
      hasTouch: true,
    });
    const pwaPage = await pwaContext.newPage();
    const pwaErrors = [];
    pwaPage.on('console', (m) => { if (m.type() === 'error') pwaErrors.push(m.text()); });
    pwaPage.on('pageerror', (e) => pwaErrors.push(`pageerror: ${e.message}`));
    try {
      await pwaPage.goto(`${baseUrl}/`, { waitUntil: 'load' });
      await pwaPage.evaluate(async () => {
        const registration = await navigator.serviceWorker.ready;
        if (!registration.active) throw new Error('service worker not active');
      });
      // Reload so the active worker controls the page, then wait for precache.
      await pwaPage.reload({ waitUntil: 'load' });
      const cacheInfo = await pwaPage.evaluate(async () => {
        await navigator.serviceWorker.ready;
        const keys = await caches.keys();
        const entries = {};
        for (const key of keys) {
          const cache = await caches.open(key);
          entries[key] = (await cache.keys()).map((request) => new URL(request.url).pathname);
        }
        return { keys, entries, controller: Boolean(navigator.serviceWorker.controller) };
      });
      assert.ok(cacheInfo.keys.includes('mobiki-static-v3'));
      assert.equal(cacheInfo.controller, true);
      const cached = cacheInfo.entries['mobiki-static-v3'];
      assert.ok(cached.includes('/static/css/app.css'));
      assert.ok(cached.includes('/static/js/app.js'));
      assert.ok(cached.includes('/static/js/editor.bundle.js'));
      assert.ok(cached.includes('/manifest.webmanifest'));
      assert.ok(cached.includes('/static/icons/icon-192.png'));
      assert.ok(cached.includes('/static/icons/icon-512.png'));
      assert.ok(!cached.some((p) => p.includes('mermaid.bundle.js')), 'Mermaid must not be precached');
      for (const pathname of cached) {
        const allowed = pathname.startsWith('/static/') || pathname === '/manifest.webmanifest' || pathname === '/favicon.ico';
        assert.ok(allowed, `service worker cached non-static path: ${pathname}`);
        assert.ok(!pathname.startsWith('/api/'));
        assert.ok(!pathname.startsWith('/assets/'));
        assert.ok(!pathname.startsWith('/author/'));
        assert.ok(pathname !== '/' && !pathname.endsWith('/edit') && !pathname.endsWith('/drafts'));
      }
      // Fetching HTML/API does not add them to the cache.
      await pwaPage.goto(`${baseUrl}/warunki`, { waitUntil: 'load' });
      await pwaPage.evaluate(async () => {
        try { await fetch('/api/mcp/tokens'); } catch { /* expected 401 */ }
      });
      const cachedAfter = await pwaPage.evaluate(async () => {
        const cache = await caches.open('mobiki-static-v3');
        return (await cache.keys()).map((request) => new URL(request.url).pathname);
      });
      assert.ok(!cachedAfter.includes('/warunki'));
      assert.ok(!cachedAfter.some((p) => p.startsWith('/api/')));
      assert.deepEqual(pwaErrors.filter((text) => !/status of 401/.test(text)), []);
    } finally {
      await pwaContext.close();
    }
    assertNoConsoleErrors();
  });

  await step('mermaid-lazy-load-and-csp', async () => {
    const mermaidContext = await browser.newContext({
      viewport: { width: 390, height: 844 },
      deviceScaleFactor: 2,
      isMobile: true,
      hasTouch: true,
    });
    const mermaidPage = await mermaidContext.newPage();
    const requests = [];
    const errors = [];
    mermaidPage.on('request', (request) => requests.push(request.url()));
    mermaidPage.on('console', (m) => {
      if (m.type() !== 'error') return;
      const text = m.text();
      const location = m.location();
      const locUrl = location && location.url ? location.url : '';
      if (locUrl) {
        try {
          if (new URL(locUrl).origin !== new URL(baseUrl).origin) return;
        } catch {
          // Keep malformed locations for inspection.
        }
      } else if (/player\.vimeo\.com|youtube\.com|youtube-nocookie\.com/i.test(text)) {
        return;
      }
      errors.push(text);
    });
    mermaidPage.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`));
    try {
      // Page without Mermaid must not request the Mermaid bundle.
      await mermaidPage.goto(`${baseUrl}/`, { waitUntil: 'load' });
      await mermaidPage.waitForTimeout(400);
      assert.ok(!requests.some((url) => url.includes('mermaid.bundle.js')));
      assert.equal(await mermaidPage.locator('script[src*="mermaid"]').count(), 0);
      requests.length = 0;
      await mermaidPage.goto(`${baseUrl}/warunki`, { waitUntil: 'load' });
      await mermaidPage.waitForTimeout(300);
      assert.ok(!requests.some((url) => url.includes('mermaid.bundle.js')));
      assert.equal(await mermaidPage.locator('.mermaid-block').count(), 0);

      // Page with Mermaid lazy-loads and renders SVG without CSP errors.
      requests.length = 0;
      await mermaidPage.goto(`${baseUrl}/${richPath}`, { waitUntil: 'load' });
      await mermaidPage.waitForFunction(() => {
        const out = document.querySelector('.mermaid-output');
        return Boolean(out && out.querySelector('svg'));
      }, null, { timeout: 25000 });
      assert.ok(requests.some((url) => url.includes('/static/js/mermaid.bundle.js')));
      assert.equal(await mermaidPage.locator('.mermaid-output svg').count(), 1);
      // style-src 'unsafe-inline' is intentional for Mermaid; no CSP errors.
      assert.ok(!errors.some((text) => /Content Security Policy|Refused to/i.test(text)), `CSP errors: ${errors.join(' | ')}`);
      assert.deepEqual(errors, []);

      // Malicious Mermaid definitions must not execute JS or inject elements.
      await mermaidPage.goto(`${baseUrl}/testy/mermaid`, { waitUntil: 'load' });
      await mermaidPage.waitForFunction(() => {
        const blocks = [...document.querySelectorAll('.mermaid-block')];
        if (blocks.length < 2) return false;
        return blocks.every((block) => {
          const out = block.querySelector('.mermaid-output');
          return out && (out.querySelector('svg') || out.classList.contains('mermaid-error'));
        });
      }, null, { timeout: 25000 });
      const xssState = await mermaidPage.evaluate(() => ({
        mermaidXss: window.__mermaidXss === undefined ? null : window.__mermaidXss,
        scripts: document.querySelectorAll('.mermaid-output script').length,
        imgs: document.querySelectorAll('.mermaid-output img').length,
        iframes: document.querySelectorAll('.mermaid-output iframe').length,
        onerror: document.querySelectorAll('.mermaid-output [onerror]').length,
        jsLinks: [...document.querySelectorAll('.mermaid-output a')].filter((a) => (a.getAttribute('href') || '').toLowerCase().startsWith('javascript:')).length,
        errors: document.querySelectorAll('.mermaid-output.mermaid-error').length,
      }));
      assert.equal(xssState.mermaidXss, null);
      assert.equal(xssState.scripts, 0);
      assert.equal(xssState.imgs, 0);
      assert.equal(xssState.iframes, 0);
      assert.equal(xssState.onerror, 0);
      assert.equal(xssState.jsLinks, 0);
      await mermaidPage.screenshot({ path: path.join(shotsDir, '35-mermaid-malicious-safe.png'), fullPage: false, animations: 'disabled' });
    } finally {
      await mermaidContext.close();
    }
    assertNoConsoleErrors();
  });

  await step('security-xss-upload-path', async () => {
    // Stored XSS in title/content is escaped and never executed.
    const response = await goto('/testy/xss');
    assert.equal(response.status(), 200);
    const xssState = await page.evaluate(() => ({
      xss: window.__xss === undefined ? null : window.__xss,
      title: document.title,
      h1: document.querySelector('.page-header h1')?.textContent || '',
      proseScripts: document.querySelectorAll('.prose script').length,
      proseImgs: document.querySelectorAll('.prose img').length,
      proseOnerror: document.querySelectorAll('.prose [onerror]').length,
      proseText: document.querySelector('.prose')?.innerText || '',
    }));
    assert.equal(xssState.xss, null);
    // SEO metadata sanitizes the title to plain text (no script markup), while
    // the visible page heading renders the title escaped as literal text.
    assert.ok(!xssState.title.includes('<script>'), 'document.title must not contain script markup');
    assert.ok(xssState.title.includes('XSS'));
    assert.ok(xssState.h1.includes('<script>window.__xss=1</script>'));
    assert.equal(xssState.proseScripts, 0);
    assert.equal(xssState.proseImgs, 0);
    assert.equal(xssState.proseOnerror, 0);
    assert.ok(xssState.proseText.includes('<script>window.__xss=1</script>'));
    assert.ok(xssState.proseText.includes('<img src=x onerror="window.__xss=2">'));
    assert.ok(xssState.proseText.includes('Bezpieczny tekst'));
    await assertNoOverflow('/testy/xss');
    await shot('36-xss-safe');

    // Upload rejections via the real authenticated API.
    const uploads = await page.evaluate(async () => {
      const csrf = document.querySelector('meta[name="csrf-token"]').content;
      async function upload(name, type, bytes) {
        const form = new FormData();
        form.append('file', new File([bytes], name, { type }));
        const response = await fetch('/api/assets', {
          method: 'POST',
          headers: { Accept: 'application/json', 'X-CSRF-Token': csrf },
          body: form,
        });
        let body = null;
        try { body = await response.json(); } catch { body = null; }
        return { status: response.status, body };
      }
      const htmlBytes = new TextEncoder().encode('<script>alert(1)</script>');
      const svgBytes = new TextEncoder().encode('<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>');
      const pngDisguised = new TextEncoder().encode('<script>alert(2)</script>');
      const big = new Uint8Array(1100000);
      big.set([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
      return {
        html: await upload('evil.html', 'text/html', htmlBytes),
        svg: await upload('evil.svg', 'image/svg+xml', svgBytes),
        disguised: await upload('evil.png', 'image/png', pngDisguised),
        js: await upload('evil.js', 'application/javascript', htmlBytes),
        big: await upload('big.png', 'image/png', big),
      };
    });
    assert.equal(uploads.html.status, 415);
    assert.equal(uploads.svg.status, 415);
    assert.equal(uploads.disguised.status, 415);
    assert.equal(uploads.js.status, 415);
    assert.equal(uploads.big.status, 413);
    assert.equal(uploads.big.body.code, 'too_large');
    for (const key of ['html', 'svg', 'disguised', 'js', 'big']) {
      assert.equal(uploads[key].body.url, undefined, `${key} upload must not return an asset URL`);
    }
    assertNoConsoleErrors([/status of (413|415)/]);
  });

  await step('rate-limit-auth-api', async () => {
    await goto('/');
    const rate = await page.evaluate(async () => {
      const csrf = document.querySelector('meta[name="csrf-token"]').content;
      for (let i = 0; i < 80; i += 1) {
        const response = await fetch('/api/auth/login/begin', {
          method: 'POST',
          credentials: 'same-origin',
          headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-Token': csrf },
          body: '{}',
        });
        if (response.status === 429) {
          let body = null;
          try { body = await response.json(); } catch { body = null; }
          return { attempts: i + 1, status: response.status, retryAfter: response.headers.get('retry-after'), body };
        }
      }
      return { attempts: 80, status: 200 };
    });
    assert.equal(rate.status, 429, `rate limit not triggered after ${rate.attempts} requests`);
    assert.ok(Number(rate.retryAfter) >= 1, 'missing Retry-After header');
    assert.equal(rate.body.code, 'rate_limited');
    assertNoConsoleErrors([/status of 429/]);
  });

  // Verify the server log never contains one-time MCP tokens.
  await step('secrets-not-in-server-log', async () => {
    assert.ok(token1.length > 10 && token2.length > 10);
    assert.ok(!serverLog.includes(token1), 'MCP token1 leaked in server log');
    assert.ok(!serverLog.includes(token2), 'MCP token2 leaked in server log');
    assert.ok(!serverLog.includes('mobiki_mcp_'), 'MCP token prefix leaked in server log');
  });

  await step('i18n-languages-seeds-and-fallback', async () => {
    // Default config without `lang` uses English UI and default seed (EN).
    await withAuxServer({ name: 'default', seedLang: 'default' }, async (aux) => {
      assert.match(aux.seed.stdout, /created\s+terms/);
      assert.match(aux.seed.stdout, /created\s+how-to-use/);
      const home = await fetch(`${aux.baseUrl}/`);
      assert.equal(home.status, 200);
      const html = await home.text();
      assert.ok(html.includes('<html lang="en">'), 'default lang must render html lang=en');
      assert.ok(html.includes('Recently changed'), 'default lang must use English UI');
      assert.ok(!html.includes('Ostatnio zmienione') && !html.includes('Cambios recientes'));
      const terms = await fetch(`${aux.baseUrl}/terms`);
      assert.equal(terms.status, 200);
      const termsHtml = await terms.text();
      assert.ok(termsHtml.includes('Terms and rules'), 'default seed must create English terms page');
      const howto = await fetch(`${aux.baseUrl}/how-to-use`);
      assert.equal(howto.status, 200);
      const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, locale: 'en-US' });
      try {
        const p = await ctx.newPage();
        await p.goto(`${aux.baseUrl}/`, { waitUntil: 'load' });
        await p.waitForTimeout(100);
        await p.screenshot({ path: path.join(shotsDir, '37-i18n-en-home.png'), animations: 'disabled' });
      } finally {
        await ctx.close();
      }
    });

    // Explicit Spanish UI + seed:es pages.
    await withAuxServer({ name: 'es', lang: 'es', seedLang: 'es' }, async (aux) => {
      assert.match(aux.seed.stdout, /created\s+terminos/);
      assert.match(aux.seed.stdout, /created\s+como-usar/);
      const home = await fetch(`${aux.baseUrl}/`);
      assert.equal(home.status, 200);
      const html = await home.text();
      assert.ok(html.includes('<html lang="es">'), 'es lang must render html lang=es');
      assert.ok(html.includes('Cambios recientes'), 'es UI must be Spanish');
      assert.ok(!html.includes('Recently changed') && !html.includes('Ostatnio zmienione'));
      const login = await fetch(`${aux.baseUrl}/login`);
      assert.equal(login.status, 200);
      assert.ok((await login.text()).includes('Iniciar sesión'), 'es login label');
      const terminos = await fetch(`${aux.baseUrl}/terminos`);
      assert.equal(terminos.status, 200);
      const terminosHtml = await terminos.text();
      assert.ok(terminosHtml.includes('Términos y normas'), 'es seed terms title');
      assert.ok(terminosHtml.includes('Cómo funciona esta wiki'), 'es seed content');
      const comoUsar = await fetch(`${aux.baseUrl}/como-usar`);
      assert.equal(comoUsar.status, 200);
      assert.ok((await comoUsar.text()).includes('Cómo usar la wiki'), 'es seed how-to title');
      const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, locale: 'es-ES' });
      try {
        const p = await ctx.newPage();
        await p.goto(`${aux.baseUrl}/`, { waitUntil: 'load' });
        await p.waitForTimeout(100);
        assert.equal(await p.locator('html').getAttribute('lang'), 'es');
        await p.screenshot({ path: path.join(shotsDir, '38-i18n-es-home.png'), animations: 'disabled' });
        await p.goto(`${aux.baseUrl}/terminos`, { waitUntil: 'load' });
        await p.waitForTimeout(100);
        await p.screenshot({ path: path.join(shotsDir, '39-i18n-es-terminos.png'), animations: 'disabled' });
      } finally {
        await ctx.close();
      }
    });

    // Unknown lang is rejected by config validation, not silently ignored.
    const badDir = path.join(tmpDir, 'aux-bad-lang');
    fs.mkdirSync(badDir, { recursive: true });
    const badConfigPath = path.join(badDir, 'config.json');
    fs.writeFileSync(badConfigPath, JSON.stringify({
      site_name: 'Bad lang',
      lang: 'xx',
      data_dir: path.join(badDir, 'data'),
      listen_addr: '127.0.0.1:0',
      base_url: 'http://localhost:8080',
    }));
    const bad = runCommand(binPath, ['seed', '-config', badConfigPath, '-dry-run']);
    assert.notEqual(bad.status, 0, 'unknown lang must fail validation');
    assert.match(bad.stderr + bad.stdout, /invalid lang|unsupported/i);
  });

  await browser.close();
  browser = null;
  await stopServer();

  // -------------------------------------------------------------------------
  // 8. Infrastructure smoke checks (no external accounts)
  // -------------------------------------------------------------------------
  await infraStep('infra-seed-idempotent-worker-and-scripts', async () => {
    const seedAgain = runCommand(binPath, ['seed', '-config', configPath, '-lang', 'pl']);
    assert.equal(seedAgain.status, 0, `seed rerun failed: ${seedAgain.stderr}`);
    assert.match(seedAgain.stdout, /0 created, 2 skipped/);

    const dryRunAgain = runCommand(binPath, ['seed', '-config', configPath, '-lang', 'pl', '-dry-run']);
    assert.equal(dryRunAgain.status, 0, `seed dry-run failed: ${dryRunAgain.stderr}`);
    assert.match(dryRunAgain.stdout + dryRunAgain.stderr, /0 would be created, 2 skipped/);

    const worker = runCommand(binPath, ['worker', 'assets', '--once', '-config', configPath]);
    assert.equal(worker.status, 0, `worker failed: ${worker.stderr}`);
    assert.match(worker.stdout + worker.stderr, /processed=0/);

    const bashCheck = runCommand('bash', [
      '-n',
      'scripts/backup-restic.sh',
      'scripts/git-backup.sh',
      'examples/fly.io/backup-cron.sh',
      'examples/fly.io/entrypoint.sh',
      'examples/fly.io/git-ctl.sh',
      'examples/fly.io/restic-ctl.sh',
      'examples/fly.io/restic-raw.sh',
      'examples/fly.io/run-scheduler.sh',
    ]);
    assert.equal(bashCheck.status, 0, `bash -n failed: ${bashCheck.stderr}`);
    assert.equal(runCommand('bash', ['scripts/backup-restic.sh', 'help']).status, 0);
    assert.equal(runCommand('bash', ['scripts/git-backup.sh', '--help']).status, 0);

    // Static presence checks for docs, backup, Fly and release workflow files.
    for (const required of [
      'docs/en/BACKUP.md',
      'docs/en/GIT_BACKUP.md',
      'docs/en/OBJECT_STORAGE.md',
      'examples/fly.io/README.md',
      'examples/fly.io/fly.toml',
      '.github/workflows/release.yml',
      'Dockerfile',
      'LICENSE',
    ]) {
      assert.ok(fs.existsSync(path.join(repoRoot, required)), `missing ${required}`);
    }
    const releaseWorkflow = fs.readFileSync(path.join(repoRoot, '.github/workflows/release.yml'), 'utf8');
    assert.match(releaseWorkflow, /ghcr\.io/);
    assert.match(releaseWorkflow, /linux\/amd64/);
    assert.match(releaseWorkflow, /linux\/arm64/);
    const flyToml = fs.readFileSync(path.join(repoRoot, 'examples/fly.io/fly.toml'), 'utf8');
    assert.match(flyToml, /destination = "\/data"/);
    assert.match(flyToml, /path = "\/healthz"/);

    const podman = runCommand('podman', ['--version']);
    if (podman.status === 0) {
      const compose = runCommand('podman', ['compose', '-f', 'docker-compose.yml', 'config'], { timeout: 60000 });
      assert.equal(compose.status, 0, `podman compose config failed: ${compose.stderr}`);
      assert.match(compose.stdout, /services:/);
      assert.match(compose.stdout, /healthz/);
      const backupCompose = runCommand('podman', ['compose', '-f', 'docker-compose.backup.yml', 'config'], { timeout: 60000 });
      assert.equal(backupCompose.status, 0, `backup compose config failed: ${backupCompose.stderr}`);
      assert.match(backupCompose.stdout, /restic/);
      const gitCompose = runCommand('podman', ['compose', '-f', 'docker-compose.yml', '-f', 'docker-compose.git-backup.yml', '--profile', 'git-backup', 'config'], { timeout: 60000 });
      assert.equal(gitCompose.status, 0, `git backup compose config failed: ${gitCompose.stderr}`);
      assert.match(gitCompose.stdout, /git-backup/);
    }

    if (process.env.MOBIKI_E2E_PODMAN_BUILD === '1') {
      const build = runCommand('podman', ['build', '-t', 'mobiki:e2e-smoke', '.'], { timeout: 600000 });
      assert.equal(build.status, 0, `podman build failed: ${build.stderr}\n${build.stdout}`);
    }
  });
}

let exitCode = 0;
try {
  await main();
  writeLastRun('pass');
  log(`\nAll ${results.length} E2E steps passed.`);
} catch (error) {
  exitCode = 1;
  try {
    writeLastRun('fail');
  } catch {
    // Ignore report write failures during cleanup.
  }
  log(`\nE2E failed: ${error && error.message ? error.message : String(error)}`);
} finally {
  if (browser) {
    await browser.close().catch(() => {});
  }
  await stopServer().catch(() => {});
  if (tmpDir) {
    if (process.env.MOBIKI_E2E_KEEP === '1') {
      log(`Kept temporary directory: ${tmpDir}`);
    } else {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }
  }
}
process.exit(exitCode);
