'use strict';

const assert = require('node:assert/strict');
const { once } = require('node:events');
const fs = require('node:fs/promises');
const http = require('node:http');
const path = require('node:path');
const { before, after, test } = require('node:test');
const { chromium } = require('playwright');
const { createInstrumenter } = require('istanbul-lib-instrument');
const { createCoverageMap } = require('istanbul-lib-coverage');

const uiRoot = path.join(__dirname, '..', 'static');
const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACklEQVR4nGNgAAIAAAUAAen63NgAAAAASUVORK5CYII=', 'base64');
const tracks = [
  { file: 'Bài A.mp3', title: 'Bài A', format: 'mp3', addedAt: '2026-12-29T10:00:00Z' },
  { file: 'No cover.mp3', title: 'No cover', format: 'mp3', addedAt: '2026-12-28T10:00:00Z' },
];
const defaults = {
  outputDir: '/downloads', outputDisplayPath: '/Volumes/Locals', logDir: '/data/logs',
  language: 'en', maxConcurrent: 3, defaultFormat: 'mp3', defaultQuality: '128k',
  hasFFmpeg: true, hasYtdlp: true, embedThumbnail: true, logRetentionDays: 15,
};
const wav = Buffer.alloc(44 + 8_000);
wav.write('RIFF'); wav.writeUInt32LE(wav.length - 8, 4); wav.write('WAVEfmt ', 8);
wav.writeUInt32LE(16, 16); wav.writeUInt16LE(1, 20); wav.writeUInt16LE(1, 22);
wav.writeUInt32LE(8000, 24); wav.writeUInt32LE(8000, 28);
wav.writeUInt16LE(1, 32); wav.writeUInt16LE(8, 34); wav.write('data', 36);
wav.writeUInt32LE(8000, 40); wav.fill(128, 44);
const types = { '.css': 'text/css', '.js': 'text/javascript', '.json': 'application/json', '.svg': 'image/svg+xml', '.html': 'text/html' };
let server;
let browser;
let base;
let settings;
const outcomes = [];
const group = process.env.YTU_UI_GROUP;
const fullRun = !group;
const coveragePath = process.env.YTU_UI_COVERAGE;
const measurement = createCoverageMap({});
const scripts = new Map();

before(async () => {
  if (coveragePath) {
    for (const entry of await fs.readdir(uiRoot)) {
      if (!entry.endsWith('.js')) continue;
      const instrumenter = createInstrumenter({ esModules: false, compact: true });
      const key = 'static/' + entry;
      scripts.set(path.join(uiRoot, entry), instrumenter.instrumentSync(await fs.readFile(path.join(uiRoot, entry), 'utf8'), key));
      measurement.addFileCoverage(instrumenter.lastFileCoverage());
    }
  }
  server = http.createServer(async (req, res) => {
    const url = new URL(req.url, 'http://localhost');
    const respond = (status, data) => {
      res.writeHead(status, { 'content-type': 'application/json' });
      res.end(JSON.stringify(data));
    };
    if (url.pathname === '/api/settings') {
      if (req.method === 'POST') {
        let body = '';
        for await (const chunk of req) body += chunk;
        Object.assign(settings, JSON.parse(body));
        settings.outputDisplayPath = settings.outputDir.replace('/downloads', '/Volumes/Locals');
      }
      return respond(200, settings);
    }
    if (url.pathname === '/api/library') return respond(200, tracks);
    if (url.pathname === '/api/sync/sizes') return respond(200, [3, 9]);
    if (url.pathname === '/api/sync/targets') return respond(200, {localPath: '/downloads', driveConfigured: false});
    if (url.pathname === '/api/sync/status') return respond(200, {state: 'idle'});
    if (url.pathname === '/api/jobs' || url.pathname === '/api/history') return respond(200, []);
    if (url.pathname === '/api/info') {
      let body = '';
      for await (const chunk of req) body += chunk;
      if (JSON.parse(body).url.endsWith('/unavailable')) return respond(400, { error: 'Video unavailable' });
      return respond(200, { title: 'Link preview' });
    }
    if (url.pathname === '/api/playlist') return respond(200, [{ title: 'Playlist track' }]);
    if (url.pathname === '/api/artwork') {
      if (url.searchParams.get('file') !== tracks[0].file) return respond(404, {});
      res.writeHead(200, { 'content-type': 'image/png' });
      return res.end(png);
    }
    if (url.pathname === '/api/audio') {
      res.writeHead(200, { 'content-type': 'audio/wav', 'content-length': wav.length });
      return res.end(wav);
    }
    if (url.pathname === '/api/folders/check') return respond(200, { writable: true });
    if (url.pathname === '/api/folders') {
      const logs = url.searchParams.get('kind') === 'logs';
      const relative = url.searchParams.get('path') || '.';
      const root = logs ? '/data/logs' : '/downloads';
      const label = logs ? root : '/Volumes/Locals';
      const suffix = relative === '.' ? '' : '/' + relative;
      return respond(200, {
        path: root + suffix, displayPath: label + suffix, relative,
        directories: relative === '.' && !logs ? ['Albums'] : [],
      });
    }
    const file = path.join(uiRoot, url.pathname === '/' ? 'index.html' : url.pathname);
    try {
      const data = scripts.get(file) || await fs.readFile(file);
      res.writeHead(200, { 'content-type': types[path.extname(file)] || 'application/octet-stream' });
      res.end(data);
    } catch { respond(404, {}); }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  base = 'http://127.0.0.1:' + server.address().port;
  browser = await chromium.launch({ headless: true });
});

after(async () => {
  try {
    if (fullRun) {
      // Case coverage is the fraction of the scenarios declared below actually exercised.
      const executed = outcomes.filter(outcome => outcome.executed).length;
      const coverage = executed / outcomes.length;
      console.log('UI case coverage: ' + executed + '/' + outcomes.length + ' (' + Math.round(coverage * 100) + '%)');
      assert.ok(coverage >= 0.90, 'UI case coverage must be at least 90%');
    }
  } finally {
    if (coveragePath) {
      await fs.mkdir(path.dirname(coveragePath), { recursive: true });
      await fs.writeFile(coveragePath, JSON.stringify(measurement));
      const summary = measurement.getCoverageSummary();
      console.log('Frontend coverage: ' + summary.statements.pct + '% statements, ' + summary.lines.pct + '% lines, ' + summary.branches.pct + '% branches.');
    }
    await browser?.close();
    server?.closeAllConnections();
    server?.close();
  }
});

function scenario(name, options, check) {
  if (group && !name.startsWith(group + ' ')) return;
  const outcome = { executed: false };
  outcomes.push(outcome);
  test(name, { timeout: 15000 }, async () => {
    settings = { ...defaults };
    const { init, prepare, ...browserOptions } = options;
    const context = await browser.newContext(browserOptions);
    let page;
    try {
      if (init) await context.addInitScript(init);
      page = await context.newPage();
      if (prepare) await prepare(page);
      await page.goto(base);
      page.setDefaultTimeout(4000);
      await page.locator('.track-row').first().waitFor();
      await check(page);
      outcome.executed = true;
    } finally {
      if (coveragePath && page) {
        const observed = await page.evaluate(() => window.__coverage__ || {});
        measurement.merge(observed);
      }
      await context.close();
    }
  });
}

const tab = (page, name) => page.locator('[data-tab="' + name + '"]').click();
const rows = page => page.locator('.track-row');
const style = (page, selector, property, pseudo) => page.locator(selector).evaluate((element, args) => getComputedStyle(element, args[1])[args[0]], [property, pseudo]);
async function pick(page, name, option) {
  await page.getByRole('combobox', { name, exact: true }).click();
  await page.getByRole('option', { name: option, exact: true }).click();
}
const value = (page, selector) => page.locator(selector).inputValue();

scenario('THEME keyboard toggles and survives reload', { colorScheme: 'light' }, async page => {
  const toggle = page.getByRole('switch');
  assert.equal(await toggle.getAttribute('aria-checked'), 'false');
  await toggle.press('Space');
  await page.waitForFunction(() => document.querySelector('#theme-switch').getAttribute('aria-checked') === 'true');
  await page.reload();
  assert.equal(await page.locator('html').getAttribute('data-theme'), 'dark');
});
scenario('THEME settings restores system and follows OS changes', { colorScheme: 'dark' }, async page => {
  await page.getByRole('switch').click();
  await tab(page, 'settings');
  await page.locator('[data-theme-option=system]').click();
  assert.equal(await page.getByRole('switch').getAttribute('aria-checked'), 'true');
  await page.emulateMedia({ colorScheme: 'light' });
  await page.waitForFunction(() => document.querySelector('#theme-switch').getAttribute('aria-checked') === 'false');
});

for (const width of [390, 1440]) {
  scenario('DROPDOWN chevrons are centered and focus draws no ring at ' + width + 'px', { viewport: { width, height: 850 } }, async page => {
    for (const target of ['library', 'settings']) {
      await tab(page, target);
      const control = page.locator('#tab-' + target + ' .selb').filter({ visible: true });
      await control.waitFor();
      const layout = await control.evaluate(button => {
        const box = button.getBoundingClientRect(), arrow = button.lastElementChild.getBoundingClientRect();
        return [box.right - arrow.right, Math.abs(arrow.top + arrow.height / 2 - box.top - box.height / 2)];
      });
      assert.ok(layout[0] >= 8 && layout[0] <= 12 && layout[1] < 1, 'Chevron position: ' + layout);
      const resting = await control.evaluate(button => getComputedStyle(button).boxShadow);
      await control.focus();
      await page.keyboard.press('Shift+Tab');
      await page.keyboard.press('Tab');
      assert.deepEqual(await control.evaluate(button => [button.matches(':focus-visible'), getComputedStyle(button).outlineStyle, getComputedStyle(button).boxShadow]), [true, 'none', resting]);
    }
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
  });
}
scenario('DROPDOWN rule and source ban native selects and browser dialogs', {}, async page => {
  const rule = await fs.readFile(path.join(uiRoot, '..', '.agents', 'rules', '02-coding.md'), 'utf8');
  assert.match(rule, /Never ship a native `<select>`/);
  assert.match(rule, /Never call `alert\(\)`/);
  assert.match(rule, /no border, ring or outline/);
  assert.match(rule, /4\.5:1 contrast/);
  for (const name of await fs.readdir(uiRoot)) {
    if (!/\.(js|html)$/.test(name)) continue;
    const source = (await fs.readFile(path.join(uiRoot, name), 'utf8')).replace(/^\s*\/\/.*$/gm, '');
    assert.doesNotMatch(source, /<select|<option|<datalist|new Option\(|createElement\('select'\)|\b(alert|confirm|prompt|reportValidity)\(/, name);
  }
  assert.equal(await page.locator('select').count(), 0);
});
scenario('DROPDOWN supports the keyboard, type-ahead, Escape and outside clicks', {}, async page => {
  const sort = page.getByRole('combobox', { name: 'Sort tracks' });
  const list = page.getByRole('listbox');
  await sort.press('ArrowDown');
  await list.waitFor();
  assert.equal(await sort.getAttribute('aria-expanded'), 'true');
  await sort.press('End');
  await sort.press('Escape');
  await list.waitFor({ state: 'hidden' });
  assert.equal((await sort.textContent()).trim(), 'Recently added');
  await sort.press('Enter');
  await sort.press('End');
  await sort.press('Home');
  await sort.press('ArrowDown');
  await sort.press('ArrowUp');
  await sort.press('t');
  await sort.press('Enter');
  await list.waitFor({ state: 'hidden' });
  assert.equal((await sort.textContent()).trim(), 'Title A–Z');
  await sort.click();
  await page.locator('#track-heading').click();
  await list.waitFor({ state: 'hidden' });
});
scenario('DROPDOWN language and the header switch change the interface text', {}, async page => {
  const header = page.locator('#language-switch');
  assert.equal((await header.textContent()).trim(), 'VI');
  await tab(page, 'settings');
  await pick(page, 'Language', 'Tiếng Việt');
  await page.waitForFunction(() => document.documentElement.lang === 'vi');
  assert.equal(await page.locator('#tab-library h1').textContent(), 'Thư viện');
  assert.equal((await header.textContent()).trim(), 'EN');
  await page.getByRole('button', { name: 'Switch to English' }).click();
  await page.waitForFunction(() => document.documentElement.lang === 'en');
  assert.equal(settings.language, 'en');
  assert.match(await page.locator('#s-language').textContent(), /English/);
});
scenario('DROPDOWN keeps a visible edge in forced colors', { forcedColors: 'active' }, async page => {
  assert.equal(await style(page, '#track-sort .selb', 'borderTopStyle'), 'solid');
});

scenario('ARTWORK renders real endpoint cover in rows and latest', {}, async page => {
  const listCover = await page.locator('.track-art').first().getAttribute('data-cover');
  const latestCover = await page.locator('#latest-art').getAttribute('data-cover');
  for (const source of [listCover, latestCover]) {
    const url = new URL(source, base);
    assert.equal(url.pathname, '/api/artwork');
    assert.equal(url.searchParams.get('file'), tracks[0].file);
  }
  await page.waitForFunction(() => document.querySelector('.track-art img')?.naturalWidth === 1);
  assert.equal(await page.locator('#latest-art img').evaluate(img => img.decode().then(() => img.naturalWidth)), 1);
  assert.equal(await page.locator('.track-row').nth(1).locator('img').count(), 0);
});
scenario('ARTWORK player follows current track and can fall back', {}, async page => {
  await rows(page).first().locator('.track-main').click();
  const source = new URL(await page.locator('#player-art').getAttribute('data-cover'), base);
  assert.equal(source.pathname, '/api/artwork');
  assert.equal(source.searchParams.get('file'), tracks[0].file);
  await page.waitForFunction(() => document.querySelector('#player-art img')?.naturalWidth === 1);
  await page.locator('#player-next').click();
  await page.waitForFunction(() => document.querySelector('#player-title').textContent === 'No cover' && !document.querySelector('#player-art img'));
});

scenario('EMPTY Favorites suggests library tracks without a separator', {}, async page => {
  await tab(page, 'favorites');
  await page.getByText(/Nothing here yet/).waitFor();
  assert.equal(await rows(page).count(), 2);
  assert.equal(await page.locator('#track-sort').isVisible(), false);
  assert.equal(await style(page, '#track-status', 'borderBottomWidth'), '0px');
});
scenario('EMPTY search has no lower separator and clearing restores rows', {}, async page => {
  await page.locator('#url-input').fill('absent title');
  assert.equal(await rows(page).count(), 0);
  assert.equal(await style(page, '#track-status', 'borderBottomWidth'), '0px');
  await page.getByRole('button', { name: 'Clear search', exact: true }).click();
  assert.equal(await rows(page).count(), 2);
  assert.equal(await rows(page).last().evaluate(el => getComputedStyle(el).borderBottomWidth), '0px');
});

for (const colorScheme of ['light', 'dark']) {
  scenario('QUALITY selected audio and video labels meet AA in ' + colorScheme, { colorScheme, reducedMotion: 'reduce' }, async page => {
    if (colorScheme === 'dark') await page.getByRole('switch').click();
    await page.waitForFunction(theme => document.documentElement.dataset.theme === theme, colorScheme);
    const loaded = page.waitForResponse(response => response.url().endsWith('/api/settings') && response.request().method() === 'GET');
    await tab(page, 'settings');
    await loaded;
    await page.locator('#fq-chips-default .selected').waitFor();
    for (const id of ['mp3-128k', 'mp4-best']) {
      const chip = page.locator('#fq-chips-default [data-fq="' + id + '"]:not([data-format])');
      if (id === 'mp4-best') {
        const saved = page.waitForResponse(response => response.url().endsWith('/api/settings') && response.request().method() === 'POST');
        await page.locator('#fq-chips-default [data-format="mp4"]').click();
        await saved;
      }
      await chip.and(page.locator('.selected')).waitFor();
      assert.ok((await chip.textContent()).trim().length > 0);
      const ratio = await chip.evaluate(el => {
        const context = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
        function brightness(color) {
          for (const layer of [].concat(color)) { context.fillStyle = layer; context.fillRect(0, 0, 1, 1); }
          const rgb = [...context.getImageData(0, 0, 1, 1).data].slice(0, 3);
          return rgb.map(c => c / 255).map(c => c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4)
            .reduce((sum, c, index) => sum + c * [.2126, .7152, .0722][index], 0);
        }
        // The selected background is the moving thumb behind a transparent button.
        const layers = [el.parentElement.querySelector('.thumb')];
        for (let node = el.parentElement; node; node = node.parentElement) layers.unshift(node);
        const a = brightness(getComputedStyle(el).color), b = brightness(layers.map(node => getComputedStyle(node).backgroundColor));
        return (Math.max(a, b) + .05) / (Math.min(a, b) + .05);
      });
      assert.ok(ratio >= 4.5, id + ' contrast was ' + ratio);
    }
  });
}

scenario('FOLDERS browses, goes up, and saves a displayed NAS subfolder', {}, async page => {
  await tab(page, 'settings');
  await page.getByText('/Volumes/Locals', { exact: true }).waitFor();
  await page.locator('#btn-change-dir').click();
  await page.getByRole('dialog').waitFor();
  await page.getByRole('button', { name: 'Albums' }).click();
  await page.getByText('No subfolders here.').waitFor();
  assert.equal(await value(page, '#folder-path'), '/Volumes/Locals/Albums');
  await page.locator('#folder-up').click();
  await page.getByRole('button', { name: 'Albums' }).click();
  await page.getByText('No subfolders here.').waitFor();
  assert.equal(await value(page, '#folder-path'), '/Volumes/Locals/Albums');
  await page.getByText('This folder is writable').waitFor();
  await page.locator('#folder-use').click();
  await page.locator('#dir-path-text').filter({ hasText: '/Volumes/Locals/Albums' }).waitFor();
  assert.equal(settings.outputDir, '/downloads/Albums');
});
scenario('FOLDERS log root, cancel, and a typed path', {}, async page => {
  await tab(page, 'settings');
  await page.locator('#btn-change-logdir').click();
  await page.waitForFunction(() => document.querySelector('#folder-path').value === '/data/logs');
  assert.equal(await page.locator('#folder-move-option').isVisible(), false);
  await page.keyboard.press('Escape');
  assert.equal(await page.getByRole('dialog').count(), 0);
  assert.equal(settings.logDir, '/data/logs');
  await page.locator('#btn-change-dir').click();
  await page.getByRole('button', { name: 'Albums' }).waitFor();
  const probe = page.waitForRequest(request => request.url().endsWith('/api/folders/check') && request.postDataJSON().path === '/downloads/Typed');
  await page.locator('#folder-path').fill('/Volumes/Locals/Typed');
  await probe;
  await page.getByText('This folder is writable').waitFor();
  await page.locator('#folder-use').click();
  await page.locator('#dir-path-text').filter({ hasText: '/Volumes/Locals/Typed' }).waitFor();
  assert.equal(settings.outputDir, '/downloads/Typed');
});

scenario('SEARCH title, sort, and linked preview', {}, async page => {
  await page.locator('#url-input').fill('No cover');
  assert.equal(await rows(page).count(), 1);
  await page.locator('#url-input').fill('https://youtu.be/fixture');
  await page.locator('#url-input').press('Enter');
  await page.locator('#preview-title').filter({ hasText: 'Link preview' }).waitFor();
  await page.locator('#btn-cancel-preview').click();
  await pick(page, 'Sort tracks', 'Title A–Z');
  assert.equal(await rows(page).count(), 2);
});
scenario('SEARCH URL playlist and mixed link go to the intended flow', {}, async page => {
  await page.locator('#url-input').fill('https://www.youtube.com/watch?v=id&list=playlist');
  await page.locator('#url-input').press('Enter');
  await page.locator('#url-choice').waitFor();
  await page.locator('#btn-choice-playlist').click();
  await page.locator('#playlist-modal').getByText('Playlist track').waitFor();
});
scenario('PLAYER favorites, queue panel, and history retain their own views', {}, async page => {
  await rows(page).first().getByRole('button', { name: 'Favorite' }).click();
  await tab(page, 'favorites');
  assert.equal(await rows(page).count(), 1);
  await rows(page).first().getByRole('button', { name: 'Add to queue' }).click();
  await page.locator('#queue-toggle').click();
  await page.locator('#play-queue-list').getByText('Bài A').waitFor();
  await page.keyboard.press('Escape');
  await tab(page, 'history');
  await page.locator('#tab-history').getByText(/no downloads/i).waitFor();
});

scenario('SEARCH metadata failure keeps rows visible and dismisses the error', {}, async page => {
  await page.locator('#url-input').fill('https://youtu.be/unavailable');
  await page.locator('#url-input').press('Enter');
  await page.getByRole('alert').getByText('Video unavailable').waitFor();
  assert.equal(await rows(page).count(), 2);
  await page.locator('#add-error-close').click();
  assert.equal(await page.getByRole('alert').count(), 0);
});
scenario('HEADER the Drive user is shown, opens Drive sync, and asks to sign in again when expired', {
  prepare: page => page.route('**/api/google/account', route => route.fulfill({ json: { connected: true, name: 'an', email: 'an@example.com', photo: 'https://photo.invalid/a.png' } })),
}, async page => {
  await page.route('https://photo.invalid/**', route => route.abort());
  const user = page.locator('#drive-user');
  await user.waitFor();
  assert.equal(await user.getAttribute('aria-label'), 'Google Drive: an@example.com');
  await page.waitForFunction(() => document.querySelector('#drive-user').textContent === 'A');
  await page.route('**/api/google/account', route => route.fulfill({ json: { connected: false, expired: true } }));
  await user.click();
  await page.locator('#tab-sync.active').waitFor();
  assert.equal(await page.locator('.sync-targets [aria-pressed=true]').innerText(), 'Google Drive');
  await page.locator('#drive-user.expired').waitFor();
  assert.match(await user.getAttribute('aria-label'), /Sign in again/);
});
scenario('ERRORS the original downloader message expands in the link panel and in history', {
  prepare: page => page.route('**/api/jobs', route => route.fulfill({ json: [
    { id: 'raw', title: 'Failed', status: 'error', errorCode: 'unknown', errorDetail: '<b>exit 1</b>', format: 'mp3', url: 'u' },
  ] })),
}, async page => {
  await page.route('**/api/info', route => route.fulfill({ status: 400, json: { error: 'x', code: 'members_only', detail: 'Join this channel' } }));
  await page.locator('#url-input').fill('https://youtu.be/abcdefghijk');
  await page.locator('#url-input').press('Enter');
  await page.getByText('This video is for channel members only.').waitFor();
  const raw = page.locator('#add-error-raw');
  assert.equal(await raw.locator('pre').isVisible(), false);
  await raw.locator('summary').click();
  assert.equal(await raw.locator('pre').innerText(), 'Join this channel');
  await tab(page, 'history');
  await page.locator('#card-raw summary').click();
  assert.equal(await page.locator('#card-raw pre').innerText(), '<b>exit 1</b>');
});
scenario('PLAYER playback and seek stay available while navigating', {}, async page => {
  await rows(page).first().locator('.track-main').click();
  await page.waitForFunction(() => !document.querySelector('#library-audio').paused);
  await tab(page, 'settings');
  assert.equal(await page.locator('#player-title').textContent(), 'Bài A');
  await page.locator('#player-play').click();
  assert.equal(await page.locator('audio').evaluate(audio => audio.paused), true);
});
scenario('PLAYER removing last favorite opens the empty state again', {}, async page => {
  await rows(page).first().getByRole('button', { name: 'Favorite' }).click();
  await tab(page, 'favorites');
  await rows(page).first().getByRole('button', { name: 'Favorite' }).click();
  await page.getByText(/Nothing here yet/).waitFor();
  assert.ok(await page.locator('#track-status').isVisible());
});
scenario('HANDOFF five views and persistent audio support browser Back', { viewport: { width: 1440, height: 900 } }, async page => {
  assert.equal(await page.locator('nav .tab').count(), 5);
  assert.equal(await page.locator('body').evaluate(body => getComputedStyle(body).fontFamily.includes('Be Vietnam Pro')), true);
  assert.ok(await page.locator('.stage').isVisible());
  await rows(page).first().locator('.track-main').click();
  const source = await page.locator('audio').getAttribute('src');
  await tab(page, 'sync');
  assert.match(page.url(), /#sync$/);
  await page.goBack();
  await page.locator('#tab-library.active').waitFor();
  assert.equal(await page.locator('audio').getAttribute('src'), source);
});

scenario('ACCENTS plain-text search matches accented song titles', {}, async page => {
  await page.locator('#url-input').fill('bai a');
  assert.equal(await rows(page).count(), 1);
  assert.equal(await rows(page).first().locator('.track-name').textContent(), 'Bài A');
  await page.locator('#url-input').fill('wrong');
  assert.equal(await rows(page).count(), 0);
});

scenario('USB unsupported browsers show a useful message', {
  init: () => { Object.defineProperty(window, 'showDirectoryPicker', { value: undefined }); },
}, async page => {
  await tab(page, 'sync');
  await page.getByText(/chrome or edge/i).first().waitFor();
});

async function mountCatalog(page, overrides = {}) {
  let favorite = false;
  let removed = false;
  const track = { ...tracks[0], id: 'demo', artist: 'Ca sĩ', liked: false,
    sourceUrl: 'https://www.youtube.com/watch?v=ABCDEFGHIJK', seconds: 160,
    current: { type: 'mp3', quality: '192k', kbps: 192 }, ...overrides };
  await page.route('**/api/library', route => route.fulfill({
    json: removed ? [tracks[1]] : [{ ...track, liked: favorite }, tracks[1]],
  }));
  await page.route('**/api/songs/demo', async route => {
    if (route.request().method() === 'DELETE') removed = true;
    else favorite = route.request().postDataJSON().liked;
    await route.fulfill({ json: { ...track, liked: favorite } });
  });
  await page.route('**/api/songs/demo/restore', async route => {
    removed = false;
    await route.fulfill({ json: track });
  });
  await page.locator('#track-refresh').click();
  await rows(page).first().getByRole('button', { name: 'Edit' }).and(page.locator(':enabled')).waitFor();
  return track;
}

scenario('CATALOG favorites save and delete can be undone', {}, async page => {
  await mountCatalog(page);
  await rows(page).first().getByRole('button', { name: 'Favorite' }).click();
  await page.waitForFunction(() => document.querySelector('.track-row [aria-label^=Favorite]').getAttribute('aria-pressed') === 'true');
  await tab(page, 'favorites');
  await rows(page).first().getByRole('button', { name: 'Edit' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Remove track' }).click();
  await page.getByRole('button', { name: 'Undo' }).click();
  await rows(page).first().getByText('Bài A').waitFor();
});

scenario('CATALOG uploads a valid cover and rejects wrong file types before upload', {}, async page => {
  await mountCatalog(page);
  let submitted = 0;
  await page.route('**/api/songs/demo/cover', async route => {
    submitted++;
    assert.equal(route.request().method(), 'PUT');
    assert.match(route.request().postData(), /filename="cover.png"/);
    await route.fulfill({ json: { ok: true } });
  });
  await rows(page).first().getByRole('button', { name: 'Edit' }).click();
  const dialog = page.getByRole('dialog');
  const input = dialog.locator('input[type=file]');
  await input.setInputFiles({ name: 'x.txt', mimeType: 'text/plain', buffer: Buffer.from('text') });
  await dialog.getByRole('alert').getByText(/JPG, PNG or WebP/).waitFor();
  assert.equal(submitted, 0);
  await input.setInputFiles({ name: 'cover.png', mimeType: 'image/png', buffer: png });
  await dialog.getByRole('group', { name: 'Crop ratio' }).getByRole('button', { name: '16:9' }).click();
  await dialog.getByRole('button', { name: 'Apply cover' }).click();
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(submitted, 1);
});

scenario('CATALOG cover search preserves results and supports batch selection', {}, async page => {
  await mountCatalog(page);
  const candidates = [
    { url: '/api/artwork?file=' + encodeURIComponent(tracks[0].file), title: 'File cover', source: 'local' },
    { url: '/api/artwork?file=' + encodeURIComponent(tracks[0].file) + '&v=2', title: 'Second cover', source: 'local' },
  ];
  await page.route('**/api/songs/demo/covers**', route => route.fulfill({ json: { original: true, candidates } }));
  let applied; // The server reads a chosen link only from JSON.
  await page.route('**/api/songs/demo/cover', route => { applied = route.request().postDataJSON(); return route.fulfill({ json: {} }); });
  await page.locator('#bulk-cover').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('checkbox', { name: 'Select all' }).uncheck();
  await dialog.getByText('Select at least one track').waitFor();
  assert.equal(await dialog.getByRole('button', { name: 'Find' }).isVisible(), false);
  await dialog.getByRole('checkbox', { name: 'Select all' }).check();
  await dialog.getByRole('button', { name: 'Find 1 cover' }).click();
  await dialog.locator('.nw img').waitFor();
  await dialog.getByRole('button', { name: 'Next cover' }).click();
  assert.match(await dialog.locator('.nw img').getAttribute('src'), /v=2/);
  await page.keyboard.press('Escape');
  await rows(page).first().getByRole('button', { name: 'Edit' }).click();
  await dialog.getByRole('button', { name: 'Second cover' }).click();
  await dialog.getByRole('button', { name: 'Apply cover' }).click();
  await dialog.waitFor({ state: 'hidden' });
  assert.deepEqual(applied, { url: candidates[1].url, ratio: '1:1' });
});

scenario('VERSION disables an identical version and preserves failed downloads', {}, async page => {
  await mountCatalog(page);
  let delivered;
  await page.route('**/api/songs/demo/redownload', async route => {
    delivered = route.request().postDataJSON();
    await route.fulfill({ status: 409, json: { code: 'unavailable' } });
  });
  await rows(page).first().getByRole('button', { name: 'MP3 192' }).click();
  const dialog = page.getByRole('dialog');
  const execute = dialog.getByRole('button', { name: 'Redownload', exact: true }).last();
  assert.ok(await execute.isDisabled());
  await dialog.getByRole('group', { name: 'Quality' }).getByRole('button', { name: '128 kbps' }).click();
  await dialog.getByText(/Lower quality/).waitFor();
  await dialog.getByRole('checkbox', { name: 'Keep the old version' }).check();
  await execute.click();
  await dialog.getByRole('alert').getByText(/old version is still available/i).waitFor();
  assert.equal(delivered.quality, '128k');
  assert.equal(delivered.keepOld, true);
});

scenario('REDOWNLOAD one click fetches the song again and asks for a link without a sure match', {}, async page => {
  await mountCatalog(page);
  let reply = { status: 201, json: { job: {}, match: 'Bài A (MV)' } };
  const sent = [];
  await page.route('**/api/songs/demo/redownload', async route => { sent.push(route.request().postDataJSON()); await route.fulfill(reply); });
  const again = rows(page).first().getByRole('button', { name: 'from YouTube again' });
  await again.click();
  await page.getByText('Downloading again: Bài A').waitFor();
  await page.getByText('From video: Bài A (MV)').waitFor();
  assert.deepEqual(sent, [{ same: true }]);
  assert.equal(await page.getByRole('dialog').count(), 0);
  reply = { status: 409, json: { code: 'duplicate' } };
  await again.click();
  await page.getByText('This track is already downloading').waitFor();
  reply = { status: 503, json: { code: 'missing_ytdlp' } };
  await again.click();
  await page.getByText('yt-dlp not found').first().waitFor();
  reply = { status: 404, json: { code: 'song_not_found' } };
  await again.click();
  await page.getByRole('dialog').getByRole('alert').getByText(/No video clearly matches/).waitFor();
  await page.getByRole('dialog').getByRole('textbox', { name: 'Source link' }).waitFor();
});

scenario('USB preview copies a real browser file through the sync endpoints', {
  init: () => { window.showDirectoryPicker = async () => {
    const root = await navigator.storage.getDirectory();
    return root.getDirectoryHandle('usb', { create: true });
  }; },
}, async page => {
  let running = false;
  let wroteProgress = false;
  const plan = { id: 'test-plan', target: 'usb', label: 'usb', items: [
    { key: 'first', kind: 'L', action: 'toRight', allowed: ['toRight', 'skip'], rightTo: 'song.mp3',
      left: { file: 'song.mp3', title: 'Local track', type: 'mp3', bytes: wav.length } },
  ], local: { known: true, free: 500, total: 1000 }, remote: { known: false }, deletes: [] };
  await page.route('**/api/sync/plan', route => route.fulfill({ json: plan }));
  await page.route('**/api/sync/run', async route => {
    assert.equal(route.request().postDataJSON().planId, plan.id);
    running = true;
    await route.fulfill({ json: { status: {id: 'test', total: 1, completed: 0}, client: 'fixture' } });
  });
  await page.route('**/api/sync/file?**', route => route.fulfill({ body: wav }));
  await page.route('**/api/sync/progress?**', async route => {
    wroteProgress = true;
    assert.equal(route.request().postDataJSON().completed, 1);
    await route.fulfill({ json: {} });
  });
  await page.route('**/api/sync/finish?**', route => route.fulfill({ json: {} }));
  await tab(page, 'sync');
  await page.getByRole('button', { name: 'Choose USB folder' }).click();
  await page.getByText('Local track', { exact: true }).waitFor();
  await page.getByRole('button', { name: 'Run sync' }).click();
  await page.getByText('Processed 1/1', { exact: true }).waitFor();
  assert.ok(running && wroteProgress);
  const size = await page.evaluate(async () => {
    const root = await navigator.storage.getDirectory();
    const usb = await root.getDirectoryHandle('usb');
    return (await (await usb.getFileHandle('song.mp3')).getFile()).size;
  });
  assert.equal(size, wav.length);
});

scenario('SYNC changing direction and target resets the manual review', {
  init: () => { window.showDirectoryPicker = async () => (await navigator.storage.getDirectory()).getDirectoryHandle('usb', {create: true}); },
}, async page => {
  const requests = [];
  await page.route('**/api/sync/plan', async route => {
    const result = route.request().postDataJSON();
    requests.push(result);
    await route.fulfill({ json: { id: 'test', items: [
      { key: 'a', action: result.options.manual.a || 'toRight', allowed: ['toRight', 'skip'],
        left: { file: 'a.mp3', title: 'Review track', type: 'mp3' } },
    ] } });
  });
  await tab(page, 'sync');
  await page.getByRole('button', { name: 'Choose USB folder' }).click();
  await Promise.all([page.waitForResponse(response => response.url().endsWith('/api/sync/plan')), pick(page, 'Review track', 'Skip')]);
  await page.getByRole('group', { name: 'Direction' }).getByRole('button', { name: 'To library' }).click();
  await page.getByRole('button', { name: 'Run sync' }).waitFor();
  assert.ok(requests.some(item => item.options.manual.a === 'skip'));
  assert.equal(requests.at(-1).options.mode, 'fromTarget');
  assert.deepEqual(requests.at(-1).options.manual, {});
  await page.getByRole('button', { name: 'Google Drive', exact: true }).click();
  await page.getByRole('button', { name: 'Connect Google Drive' }).click();
  const setup = page.getByRole('dialog');
  await setup.getByText(/YTU_DRIVE_CLIENT_ID/).waitFor();
  assert.match(await setup.textContent(), /\/api\/google\/callback/);
  await page.keyboard.press('Escape');
  await setup.waitFor({ state: 'detached' });
});

scenario('SETTINGS rejected changes restore previous values and quality', {}, async page => {
  await page.route('**/api/settings', async route => {
    if (route.request().method() === 'GET') return route.continue();
    return route.fulfill({ status: 400, json: { error: 'Settings write failed' } });
  });
  await tab(page, 'settings');
  await page.locator('#fq-chips-default [data-format="mp4"]').click();
  await page.getByText('Settings write failed').waitFor();
  assert.equal(await page.locator('#fq-chips-default .selected').getAttribute('data-fq'), 'mp3-128k');
  for (const [id, changed, saved] of [['#s-concurrency', '5', '3'], ['#s-log-retention', '28', '15']]) {
    const input = page.locator(id);
    await input.fill(changed);
    const rejected = page.waitForResponse(response => response.url().endsWith('/api/settings') && response.status() === 400);
    await input.press('Tab');
    await rejected;
    await page.waitForFunction(([selector, expected]) => document.querySelector(selector).value === expected, [id, saved]);
  }
  await page.locator('#s-embed-thumbnail').evaluate(input => input.click());
  await page.waitForFunction(() => document.querySelector('#s-embed-thumbnail').checked);
});

scenario('SETTINGS update downloader and report full storage', {
  prepare: async page => {
    await page.route('**/api/download-system', route => route.fulfill({ json: {
      canUpdate: true, storageCode: 'disk_full', update: { phase: 'idle' },
    } }));
  },
}, async page => {
  await page.getByText('The music drive is full.').waitFor();
  let request;
  await page.route('**/api/download-system/update', route => {
    request = route.request().method();
    return route.fulfill({ status: 502, json: { code: 'network' } });
  });
  await tab(page, 'settings');
  await page.getByRole('button', { name: 'Update yt-dlp' }).click();
  await page.locator('#downloader-update-status').getByText('Could not read the link. Try again.').waitFor();
  assert.equal(request, 'POST');
});

scenario('JOBS queue progress, retry, cancel and completion update downloads', {}, async page => {
  const sockets = [];
  const downloaded = { id: 'abc', title: 'Local test audio', status: 'pending', format: 'mp3', quality: '128k', url: 'https://youtu.be/abcdefghijk' };
  await page.routeWebSocket('**/ws/abc', socket => sockets.push(socket));
  await page.route('**/api/download', route => {
    assert.equal(route.request().postDataJSON().url, downloaded.url);
    return route.fulfill({ status: 201, json: downloaded });
  });
  await page.route('**/api/jobs/abc/retry', route => route.fulfill({ json: downloaded }));
  await page.route('**/api/jobs/abc', route => route.fulfill({ status: 204 }));
  await page.route('**/api/jobs/abc', route => route.fulfill({ status: 409, json: { error: 'Cancellation failed' } }), { times: 1 });
  await page.locator('#url-input').fill(downloaded.url);
  await page.locator('#url-input').press('Enter');
  await page.locator('#btn-download').click();
  await tab(page, 'history');
  await page.locator('#card-abc.pending').waitFor();

  const send = async (index, payload) => {
    for (let i = 0; i < 40 && !sockets[index]; i++) await new Promise(resolve => setTimeout(resolve, 25));
    assert.ok(sockets[index], 'Expected a connection to the job WebSocket');
    sockets[index].send(JSON.stringify(payload));
  };
  await send(0, { type: 'state', status: 'running', phase: 'downloading', percent: 19 });
  await page.locator('#card-abc').getByText('19%').waitFor();
  await send(0, { type: 'status', status: 'running', phase: 'downloading' });
  await send(0, { type: 'progress', percent: 37, eta: '00:12', speed: '1 MiB/s' });
  await page.locator('#card-abc').getByText('37%').waitFor();
  await send(0, { type: 'progress', phase: 'converting', percent: 99 });
  await page.locator('#card-abc').getByText(/convert/i).waitFor();
  await send(0, { type: 'error', code: 'network', retryable: true });
  await page.locator('#card-abc').getByText('Could not read the link. Try again.').waitFor();
  await page.locator('#card-abc .btn-retry-job').click();
  await page.locator('#card-abc .btn-cancel-job').click();
  await page.getByText('Couldn’t save the change.').waitFor();
  await page.locator('#card-abc.pending').waitFor();
  await page.locator('#card-abc .btn-cancel-job').click();
  await page.locator('#card-abc.cancelled').waitFor();
  await send(1, { type: 'state', status: 'done', phase: 'done', percent: 100, fileSize: 4321, outputPath: '/downloads/local.mp3' });
  await page.locator('#card-abc').getByText(/^Downloaded/).waitFor();
});

scenario('JOBS remove a permanent failure and confirm history clearing', {
  prepare: async page => {
    await page.route('**/api/jobs', route => route.fulfill({ json: [
      { id: 'gone', title: 'Removed test', status: 'error', errorCode: 'removed', retryable: false, format: 'mp3' },
    ] }));
  },
}, async page => {
  let history = [{ id: 'saved', title: 'An earlier file', format: 'mp3', quality: '128k', outputPath: '/downloads/earlier.mp3', fileSize: 50000, completedAt: '2026-01-15T12:12:00Z' }];
  await page.route('**/api/history', route => {
    if (route.request().method() === 'DELETE') history = [];
    return route.fulfill({ json: history });
  });
  await page.route('**/api/history/gone', async route => {
    await page.unroute('**/api/jobs');
    assert.equal(route.request().method(), 'DELETE');
    await route.fulfill({ status: 204 });
  });
  await tab(page, 'history');
  await page.locator('#card-gone .btn-delete-job').click();
  await page.locator('#card-gone').waitFor({ state: 'detached' });
  await page.getByText('An earlier file').waitFor();
  await page.locator('#btn-clear-history').click();
  assert.equal(history.length, 1);
  await page.locator('#btn-clear-history').click();
  await page.getByText('No downloads yet').waitFor();
  assert.equal(history.length, 0);
});

require('./ui-sync-cases.cjs')({ scenario, tab, value, assert });

scenario('LINKS mixed playlists keep successful jobs and show failed entries', {}, async page => {
  const list = 'https://www.youtube.com/watch?v=abcdefghijk&list=PL123456';
  const entries = Array.from({ length: 51 }, (_, i) => ({
    title: 'Test track ' + i, url: 'https://youtu.be/test-track-' + i,
  }));
  await page.route('**/api/playlist', route => route.fulfill({ json: entries }));
  const posts = [];
  await page.route('**/api/download', route => {
    const body = route.request().postDataJSON();
    posts.push(body);
    if (body.title === entries[1].title) return route.fulfill({ status: 400, json: { error: 'Video unavailable' } });
    return route.fulfill({ status: 201, json: { ...body, id: 'listed', status: 'pending' } });
  });
  await page.routeWebSocket('**/ws/listed', () => {});
  const search = page.locator('#url-input');
  await search.fill(list);
  await search.press('Enter');
  await page.locator('#btn-choice-cancel').click();
  assert.equal(await search.inputValue(), '');
  await search.fill(list);
  await search.press('Enter');
  await page.locator('#btn-choice-playlist').click();
  await page.getByText(/51 videos/).first().waitFor();
  await page.locator('#playlist-modal input[type=checkbox]').first().uncheck();
  assert.ok(await page.locator('#btn-download-playlist').isDisabled());
  await page.locator('.pl-chk').nth(0).check();
  await page.locator('.pl-chk').nth(1).check();
  await page.locator('#btn-download-playlist').click();
  await page.getByText('Test track 1: Video unavailable').waitFor();
  assert.deepEqual(posts.map(post => post.title), entries.slice(0, 2).map(entry => entry.title));
  await tab(page, 'history');
  await page.locator('#card-listed').waitFor();
});

scenario('LINKS paste uses clipboard, restores library and cancels preview', {
  init: () => Object.defineProperty(navigator, 'clipboard', { value: {
    readText: async () => 'youtu.be/abcdefghijk',
  } }),
}, async page => {
  let inspected;
  await page.route('**/api/info', route => {
    inspected = route.request().postDataJSON().url;
    return route.fulfill({ json: { title: 'Local preview', channel: 'Test artist' } });
  });
  await tab(page, 'favorites');
  await page.locator('#paste-link').click();
  await page.getByText('Test artist').waitFor();
  assert.equal(inspected, 'https://youtu.be/abcdefghijk');
  assert.equal(new URL(page.url()).hash, '#library');
  await page.locator('#btn-cancel-preview').click();
  assert.equal(await page.locator('#url-input').inputValue(), '');
  await tab(page, 'settings');
  await page.locator('#logo').click();
  await page.waitForURL('**/#library');
});

scenario('SETTINGS manual paths update both directories and handle a failed listing', {}, async page => {
  await tab(page, 'settings');
  await page.route('**/api/folders?*', route => route.fulfill({ status: 404, json: { error: 'Folder unavailable' } }));
  for (const [change, output, newPath, label] of [
    ['#btn-change-dir', '#dir-path-text', '/downloads/Chosen', '/Volumes/Locals/Chosen'],
    ['#btn-change-logdir', '#logdir-path-text', '/data/logs/Chosen', '/data/logs/Chosen'],
  ]) {
    await page.locator(change).click();
    await page.getByText('Couldn’t open or update this folder.').waitFor();
    assert.equal(await page.locator('#folder-use').isDisabled(), true);
    await page.locator('#folder-path').fill(newPath);
    await page.locator('#folder-use:enabled').click();
    await page.waitForFunction(([selector, expected]) => document.querySelector(selector).textContent === expected, [output, label]);
  }
});

scenario('PLAYER remembers transport controls and supports queue editing', {}, async page => {
  await rows(page).first().locator('.track-main').click();
  await page.locator('#player-repeat').click();
  await page.locator('#player-shuffle').click();
  await page.locator('#player-volume').fill('0.37');
  await rows(page).first().locator('.addq').click();
  await page.locator('#queue-toggle').click();
  const upcoming = page.locator('#play-queue-list li');
  assert.equal(await upcoming.count(), 2);
  await upcoming.last().getByRole('button', { name: 'Remove from queue' }).click();
  assert.equal(await upcoming.count(), 1);
  await upcoming.first().locator('.queue-track').click();
  assert.equal(await upcoming.count(), 0);
  await page.keyboard.press('Escape');
  assert.equal(await page.locator('#play-queue').isVisible(), false);
  await page.reload();
  await page.waitForFunction(() => document.querySelector('#player-title').textContent === 'Bài A');
  for (const id of ['repeat', 'shuffle']) assert.equal(await page.locator('#player-' + id).getAttribute('aria-pressed'), 'true');
  assert.equal(await value(page, '#player-volume'), '0.37');
  const audio = page.locator('audio');
  assert.equal(await audio.evaluate(element => element.paused), true);
  await page.locator('#player-play').click();
  await page.waitForFunction(() => !document.querySelector('audio').paused);
  await page.locator('#player-prev').click();
  await page.locator('#player-play').click();
  assert.equal(await audio.evaluate(element => element.paused), true);
});

scenario('PLAYER skips unavailable files and resumes the next playable track', {}, async page => {
  const missing = { file: 'Missing.mp3', title: 'Missing file', format: 'mp3', fileMissing: true };
  await page.route('**/api/library', route => route.fulfill({ json: [tracks[0], missing, tracks[1]] }));
  await page.locator('#track-refresh').click();
  await page.locator('.row-missing').waitFor();
  await page.locator('.row-missing .track-main').click();
  assert.equal(await page.locator('audio').getAttribute('src'), null);
  await rows(page).first().locator('.track-main').click();
  await page.locator('#player-next').click();
  await page.waitForFunction(() => document.querySelector('#player-title').textContent === 'No cover');
});

scenario('LINKS a song already in the library can be played or fetched again', {}, async page => {
  await mountCatalog(page, { videoId: 'abcdefghijk' });
  await page.route('**/api/info', route => route.fulfill({ json: { id: 'abcdefghijk', title: 'Bài A', alreadyExists: true } }));
  const search = page.locator('#url-input');
  await search.fill('https://youtu.be/abcdefghijk');
  await search.press('Enter');
  await page.getByRole('button', { name: 'Play now' }).click();
  await page.waitForFunction(() => !document.querySelector('audio').paused);
  assert.equal(await page.locator('#player-title').textContent(), 'Bài A');
  await search.fill('https://youtu.be/abcdefghijk');
  await search.press('Enter');
  await page.getByRole('button', { name: 'Get another version' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByText('You already have this version. Choose another one.').waitFor();
  await dialog.getByRole('group', { name: 'Format' }).getByRole('button', { name: 'MP4' }).click();
  await dialog.getByText(/Video files include the picture/).waitFor();
  await dialog.getByRole('button', { name: 'Cover art' }).click();
  await dialog.getByRole('button', { name: 'Add to queue' }).click();
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(await page.locator('#queue-badge').textContent(), '1');
  await page.getByRole('button', { name: 'Close notice' }).click();
  assert.equal(await page.locator('.toast').count(), 0);
});

scenario('PLAYER a missing file offers a new download and clicking outside closes the dialog', {}, async page => {
  await mountCatalog(page, { fileMissing: true });
  await page.locator('.row-missing .addq').click();
  await page.locator('.toast.bad').waitFor();
  await page.locator('.row-missing .track-main').click();
  await page.locator('.toast').getByRole('button', { name: 'Download again' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByText('file missing').waitFor();
  assert.ok(await dialog.getByRole('button', { name: 'Redownload', exact: true }).last().isEnabled());
  await page.mouse.click(8, 400);
  await dialog.waitFor({ state: 'hidden' });
});

scenario('HEALTH bars offer the action that fixes each problem', {
  prepare: page => page.route('**/api/download-system', route => route.fulfill({ json: {
    canUpdate: true, storageCode: 'disk_full', hasFFmpeg: false, hasYtdlp: false, update: { phase: 'idle' },
  } })),
}, async page => {
  const bars = page.locator('.bar');
  await bars.nth(2).waitFor();
  assert.equal(await bars.count(), 3);
  await bars.nth(1).getByRole('button', { name: 'Check again' }).click();
  await bars.nth(0).getByRole('button', { name: 'Change folder' }).click();
  await page.getByRole('dialog', { name: 'Music folder' }).waitFor();
  await page.keyboard.press('Escape');
  const update = page.waitForRequest('**/api/download-system/update');
  await page.route('**/api/download-system/update', route => route.fulfill({ status: 202, json: { phase: 'updating' } }));
  await bars.nth(2).getByRole('button', { name: 'Update yt-dlp' }).click();
  assert.equal((await update).method(), 'POST');
});

require('./ui-song-cases.cjs')({ scenario, assert, tracks });
require('./ui-folder-cases.cjs')({ scenario, tab, pick, assert });

scenario('HEALTH reconnect clears the banner and refreshes saved jobs and songs', {
  prepare: async page => {
    let calls = 0;
    await page.route('**/api/download-system', route => {
      if (++calls === 1) return route.fulfill({ status: 503, json: {} });
      return route.fulfill({ json: { canUpdate: true, update: { phase: 'updating' } } });
    });
  },
}, async page => {
  await page.getByText('Lost the server connection').waitFor();
  const jobs = page.waitForRequest('**/api/jobs');
  const library = page.waitForRequest('**/api/library');
  await jobs;
  await library;
  assert.equal(await page.locator('#global-status').isVisible(), false);
  await tab(page, 'settings');
  await page.locator('#downloader-update-status').getByText('Updating yt-dlp…').waitFor();
  assert.equal(await page.locator('#update-downloader').isDisabled(), true);
});

scenario('SETTINGS missing FFmpeg disables conversion and accepts native video quality', {
  prepare: async page => {
    await page.route('**/api/settings', route => {
      if (route.request().method() === 'POST') return route.continue();
      return route.fulfill({ json: { ...defaults, hasFFmpeg: false } });
    });
  },
}, async page => {
  await tab(page, 'settings');
  await page.locator('#si-ffmpeg').getByText(/not found/i).waitFor();
  assert.equal(await page.locator('#s-embed-thumbnail').isDisabled(), true);
  assert.equal(await page.locator('#fq-chips-default [data-format="mp3"]').isDisabled(), true);
  assert.equal(await page.locator('#fq-chips-default .selected').getAttribute('data-fq'), 'mp4-best');
  const concurrency = page.locator('#s-concurrency');
  await concurrency.fill('9');
  await concurrency.press('Tab');
  await page.getByText('Up to 9 downloads at once').waitFor();
  const retention = page.locator('#s-log-retention');
  await retention.fill('35');
  await retention.press('Tab');
  await page.getByText('Logs kept for 35 days').waitFor();
});

scenario('LINKS loading failures reset the focused input and block duplicate submissions', {}, async page => {
  const search = page.locator('#url-input');
  await page.route('**/api/info', route => route.abort());
  await search.fill('https://youtu.be/abcdefghijk');
  await search.press('Enter');
  await page.locator('#add-error').waitFor();
  assert.equal(await search.evaluate(input => input.readOnly), false);
  await page.unroute('**/api/info');
  await page.route('**/api/info', route => route.fulfill({ json: { alreadyExists: true } }));
  await search.press('Enter');
  await page.getByText('Already in your library').waitFor();
  await search.fill('https://user:password@youtu.be/abcdefghijk');
  assert.equal(await page.locator('#btn-fetch').isVisible(), false);
});

scenario('PLAYER reports library and playback failures and retries the library', {}, async page => {
  await page.route('**/api/library', route => route.fulfill({ json: { error: 'unavailable' } }), { times: 1 });
  await page.locator('#track-refresh').click();
  await page.locator('#track-status').waitFor();
  await page.locator('#track-refresh').click();
  await rows(page).first().waitFor();
  await page.route('**/api/audio?*', route => new URL(route.request().url()).searchParams.get('file') === tracks[0].file
    ? route.fulfill({ status: 404 })
    : route.continue());
  await rows(page).first().locator('.track-main').click();
  await page.waitForFunction(() => document.querySelector('#player-title').textContent === 'No cover');
});

scenario('JOBS copy link reports success and retains the original URL', {
  init: () => Object.defineProperty(navigator, 'clipboard', { value: {
    writeText: async text => { window.copiedDownloadLink = text; },
  } }),
  prepare: async page => {
    await page.route('**/api/jobs', route => route.fulfill({ json: [{
      id: 'saved-link', url: 'https://youtu.be/abcdefghijk', title: 'Saved link', status: 'cancelled',
    }] }));
  },
}, async page => {
  await tab(page, 'history');
  await page.locator('#card-saved-link .btn-copy-job').click();
  await page.getByText('Link copied').waitFor();
  assert.equal(await page.evaluate(() => window.copiedDownloadLink), 'https://youtu.be/abcdefghijk');
});

scenario('PLAYER shuffle starts playback and previous follows the played order', {}, async page => {
  await page.locator('#player-shuffle').click();
  await page.locator('#play-library').click();
  const audio = page.locator('audio');
  await page.waitForFunction(() => !document.querySelector('audio').paused);
  const first = await audio.getAttribute('src');
  await page.locator('#player-next').click();
  assert.notEqual(await audio.getAttribute('src'), first);
  await page.locator('#player-prev').click();
  assert.equal(await audio.getAttribute('src'), first);
});

scenario('FOLDERS rejects a listed music folder when its volume is full', {}, async page => {
  let probe;
  await page.route('**/api/folders/check', route => {
    probe = route.request().postDataJSON();
    return route.fulfill({ status: 507, json: { code: 'disk_full' } });
  });
  await tab(page, 'settings');
  await page.locator('#btn-change-dir').click();
  await page.getByText('The music drive is full.').waitFor();
  assert.deepEqual(probe, { kind: 'downloads', path: '/downloads' });
  assert.equal(await page.locator('#folder-use').isDisabled(), true);
});

scenario('JOBS download request can be retried after a connection failure', {}, async page => {
  const url = 'https://youtu.be/abcdefghijk';
  await page.route('**/api/download', route => route.fulfill({ status: 201, json: {
    id: 'after-network', title: 'Recovered network', url, status: 'pending',
  } }));
  await page.route('**/api/download', route => route.abort(), { times: 1 });
  await page.routeWebSocket('**/ws/after-network', socket => {
    socket.send(JSON.stringify({ type: 'done', outputPath: '/downloads/recovered.mp3', fileSize: 8000 }));
  });
  await page.locator('#url-input').fill(url);
  await page.locator('#url-input').press('Enter');
  const download = page.locator('#btn-download');
  await download.click();
  await page.locator('#add-error').waitFor();
  assert.equal(await download.isEnabled(), true);
  await download.click();
  await tab(page, 'history');
  await page.locator('#card-after-network.done').getByText(/^Downloaded/).waitFor();
});

scenario('FOLDERS move option retains the old library on failure and can retry', {}, async page => {
  await tab(page, 'settings');
  let attempts = 0;
  await page.route('**/api/settings', async route => {
    if (route.request().method() === 'GET') return route.continue();
    assert.deepEqual(route.request().postDataJSON(), { outputDir: '/downloads/Albums', moveMusic: true });
    if (++attempts === 1) {
      return route.fulfill({ status: 500, json: { error: 'A file could not be copied' } });
    }
    return route.fulfill({ json: { ...defaults, outputDir: '/downloads/Albums',
      outputDisplayPath: '/Volumes/Locals/Albums', moveRetained: 1 } });
  });
  await page.locator('#btn-change-dir').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Albums' }).click();
  await dialog.getByRole('checkbox', { name: 'Move existing music' }).check();
  const use = dialog.getByRole('button', { name: 'Use this folder' });
  await use.click();
  await dialog.getByText('A file could not be copied').waitFor();
  assert.equal(await page.locator('#dir-path-text').textContent(), '/Volumes/Locals');
  await use.click();
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(await page.locator('#dir-path-text').textContent(), '/Volumes/Locals/Albums');
  await page.getByText('Moved the library. 1 files remain in the old folder.').waitFor();
});

for (const width of [360, 1133, 1440]) {
  scenario('LAYOUT full search and an unobstructed settings footer at ' + width + 'px', {
    viewport: { width, height: 650 },
    prepare: page => page.route('**/api/settings', route => route.fulfill({ json: { ...defaults, language: 'vi' } })),
  }, async page => {
    await page.waitForFunction(() => document.documentElement.lang === 'vi');
    const source = await page.locator('audio').getAttribute('src');
    const fullHeight = await page.locator('.player.foot').evaluate(el => el.offsetHeight);
    await tab(page, 'settings');
    await page.evaluate(() => document.fonts.ready);
    const layout = await page.evaluate(() => {
      const field = document.querySelector('#url-input');
      const design = getComputedStyle(field);
      const ctx = document.createElement('canvas').getContext('2d');
      ctx.font = [design.fontWeight, design.fontSize, design.fontFamily].join(' ');
      const main = document.querySelector('main');
      const player = document.querySelector('.player.foot');
      const top = document.querySelector('.top');
      const target = [...document.querySelectorAll('#tab-settings .settings-section')].at(-1);
      main.scrollTop = main.scrollHeight;
      return {
        enoughRoom: field.clientWidth - parseFloat(design.paddingInlineStart) - parseFloat(design.paddingInlineEnd) >= ctx.measureText(field.placeholder).width,
        scrolled: main.scrollTop > 0,
        noOverlap: main.getBoundingClientRect().bottom <= player.getBoundingClientRect().top + 1 &&
          target.getBoundingClientRect().bottom <= player.getBoundingClientRect().top + 1,
        footerHeight: player.offsetHeight,
        headerWidth: top.getBoundingClientRect().width,
        bodyWidth: document.documentElement.scrollWidth,
      };
    });
    assert.equal(layout.enoughRoom, true);
    if (width === 360) assert.equal(layout.scrolled, true);
    assert.equal(layout.noOverlap, true);
    assert.equal(layout.footerHeight, fullHeight);
    assert.equal(Math.round(layout.headerWidth), width);
    assert.equal(layout.bodyWidth, width);
    assert.equal(await page.locator('audio').getAttribute('src'), source);
  });
}

scenario('SYNCEMPTY waits inside a stable panel and shows an up-to-date result', {
  init: () => {
    Object.defineProperty(window, 'showDirectoryPicker', { value: () => navigator.storage.getDirectory() });
  },
  viewport: { width: 390, height: 844 },
}, async page => {
  const panel = page.locator('#tab-sync .sync-plan-empty:visible');
  const footer = page.locator('#tab-sync .sum');
  await tab(page, 'sync');
  await panel.getByText('No USB drive selected').waitFor();
  assert.ok((await panel.boundingBox()).height >= 168);
  assert.equal(await footer.isVisible(), false);
  await page.route('**/api/sync/plan', route => route.fulfill({ json: { id: 'up-to-date', items: [], deletes: [] } }));
  await page.getByRole('button', { name: 'Choose USB folder' }).click();
  await panel.getByText('Both sides are up to date.').waitFor();
  assert.ok((await panel.boundingBox()).height >= 168);
  assert.equal(await footer.isVisible(), false);
});

for (const width of [390, 1133]) {
  scenario('LAYOUT settings cards keep a consistent vertical gap at ' + width + 'px', {
    viewport: { width, height: 820 },
    prepare: page => page.route('**/api/settings', route => route.fulfill({ json: { ...defaults, language: 'vi' } })),
  }, async page => {
    await tab(page, 'settings');
    await page.locator('#fq-chips-default .selected').waitFor();
    await page.waitForFunction(() => document.documentElement.lang === 'vi');
    const columns = await page.locator('.settings-column').evaluateAll(nodes => nodes.map(node =>
      [...node.children].map(card => {
        const { top, bottom, left } = card.getBoundingClientRect();
        return { top, bottom, left };
      })));
    assert.deepEqual(columns.map(col => col.length), [2, 3]);
    for (const col of columns) {
      for (let index = 1; index < col.length; index++) {
        assert.ok(Math.abs(col[index].top - col[index - 1].bottom - 16) < 1);
      }
    }
    if (width === 390) {
      assert.equal(columns[0][0].left, columns[1][0].left);
      assert.ok(Math.abs(columns[1][0].top - columns[0].at(-1).bottom - 16) < 1);
    } else {
      assert.equal(columns[0][0].top, columns[1][0].top);
      assert.ok(columns[1][0].left > columns[0][0].left);
    }
  });
}

scenario('PLAYERFOCUS seeking uses a green keyboard indicator without a pointer outline', {}, async page => {
  await rows(page).first().locator('.track-main').click();
  await page.locator('#player-repeat').click();
  const control = page.locator('#player-seek');
  await control.waitFor();
  await page.waitForFunction(() => !document.querySelector('#player-seek').disabled);
  await control.click();
  assert.equal(await style(page, '.wave', 'outlineStyle'), 'none');
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Tab');
  assert.equal(await control.evaluate(input => input === document.activeElement), true);
  assert.equal(await style(page, '.wave', 'outlineColor'), 'rgb(6, 93, 43)');
  assert.equal(await style(page, '.wave', 'outlineWidth'), '2px');
});

scenario('HISTORYEMPTY offers paste and keeps clear history hidden without completed jobs', {
  init: () => Object.defineProperty(navigator, 'clipboard', { value: { readText: async () => 'https://youtu.be/abcdefghijk' } }),
}, async page => {
  await tab(page, 'history');
  assert.equal(await page.locator('#btn-clear-history').isVisible(), false);
  await page.locator('#history-list').getByRole('button', { name: 'Paste link' }).click();
  await page.getByText('Link preview', { exact: true }).waitFor();
  await page.waitForURL('**/#library');
});

scenario('SETTINGS compact stepper and separate qualities apply to the next import', {}, async page => {
  await tab(page, 'settings');
  await page.locator('[data-stepper=s-concurrency][data-step="1"]').click();
  await page.getByText('Up to 4 downloads at once').waitFor();
  await page.locator('[data-stepper=s-concurrency][data-step="-1"]').click();
  await page.getByText('Up to 3 downloads at once').waitFor();
  const formats = page.getByRole('group', { name: 'File type' });
  const quality = page.getByRole('group', { name: 'Quality' });
  await formats.getByRole('button', { name: 'WEBM' }).click();
  await quality.getByRole('button', { name: '1080p' }).click();
  await quality.getByRole('button', { name: '1080p', pressed: true }).waitFor();
  await page.locator('#url-input').fill('https://youtu.be/abcdefghijk');
  await page.locator('#url-input').press('Enter');
  await page.locator('#fq-chips [data-fq=webm-1080p].selected').waitFor();
});

scenario('LAYOUT long Vietnamese track titles and artist stay separate on the library and player', {
  prepare: page => page.route('**/api/library', route => route.fulfill({ json: [
    { ...tracks[0], title: 'Bản ghi tiếng Việt dài để kiểm tra cách hiển thị ｜ Nghệ sĩ' },
  ] })),
  viewport: { width: 390, height: 844 },
}, async page => {
  const row = rows(page).first();
  assert.equal(await row.locator('.track-artist').textContent(), 'Nghệ sĩ');
  assert.doesNotMatch(await row.locator('.track-name').textContent(), /[|｜]/);
  await row.locator('.track-main').click();
  assert.equal(await page.locator('#player-format').textContent(), 'Nghệ sĩ');
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), 390);
});

scenario('DIALOGLAYOUT song dialogs keep the controls inside a narrow screen', {
  viewport: { width: 390, height: 844 },
  prepare: page => page.route('**/api/library', route => route.fulfill({ json: [
    { ...tracks[0], id: 'long-song', title: 'Bản ghi rất dài dùng kiểm tra hộp thoại ảnh bìa và tải lại', artist: 'Nghệ sĩ', coverUrl: '/api/artwork?file=' + encodeURIComponent(tracks[0].file) },
  ] })),
}, async page => {
  const dialog = page.locator('#song-dialog');
  const checkLayout = async () => {
    const gutter = await dialog.locator('.dlg').evaluate(panel => ({
      overflow: panel.scrollWidth - panel.clientWidth,
      topGap: panel.querySelector('.dh').getBoundingClientRect().top - panel.getBoundingClientRect().top,
    }));
    assert.ok(gutter.overflow <= 1, 'Horizontal overflow: ' + gutter.overflow);
    assert.ok(gutter.topGap <= 20, 'Dialog header gap: ' + gutter.topGap);
  };
  await page.locator('#stage-cover').click();
  await checkLayout();
  await dialog.getByRole('button', { name: 'Redownload', exact: true }).click();
  await checkLayout();
  await page.keyboard.press('Escape');
  assert.equal(await dialog.isVisible(), false);
  await page.locator('#bulk-cover').click();
  await checkLayout();
});

scenario('WAVE idle waveform has visible bars with varied height before a track starts', {}, async page => {
  assert.equal(await page.locator('audio').getAttribute('src'), null);
  assert.equal(await page.locator('#player-seek').isDisabled(), true);
  const bars = await page.locator('#waveform').evaluate(canvas => {
    const { width, height } = canvas;
    const pixels = canvas.getContext('2d').getImageData(0, 0, width, height).data;
    return Array.from({ length: width }, (_, x) => {
      let painted = 0;
      for (let y = 0; y < height; y++) {
        if (pixels[(y * width + x) * 4 + 3] > 20) painted++;
      }
      return painted;
    }).filter(count => count > 0);
  });
  assert.ok(bars.length > 20);
  assert.ok(Math.max(...bars) >= 10);
  assert.ok(Math.max(...bars) - Math.min(...bars) >= 4);
});

scenario('PLAYLISTKEYS traps focus and Escape returns to the search input', {
  viewport: { width: 390, height: 844 },
}, async page => {
  const search = page.locator('#url-input');
  await search.fill('https://www.youtube.com/playlist?list=PL1234');
  await search.press('Enter');
  const picker = page.getByRole('dialog', { name: 'Playlist' });
  await picker.waitFor();
  assert.equal(await picker.evaluate(dialog => dialog.matches(':modal')), true);
  const close = picker.getByRole('button', { name: 'Close' });
  assert.equal(await close.evaluate(button => button === document.activeElement), true);
  for (let step = 0; step < 16; step++) {
    await page.keyboard.press('Tab');
    assert.equal(await picker.evaluate(dialog => dialog.contains(document.activeElement) || document.activeElement === document.body), true);
  }
  await page.keyboard.press('Escape');
  assert.equal(await picker.isVisible(), false);
  await page.waitForFunction(() => document.activeElement.id === 'url-input');
});

scenario('LAYOUT only the track list scrolls on a computer', {
  viewport: { width: 1280, height: 760 },
  prepare: page => page.route('**/api/library', route => route.fulfill({ json: Array.from({ length: 80 }, (_, index) => ({
    id: String(index), liked: true, file: 'track-' + index + '.mp3', title: 'Song ' + index, format: 'mp3',
  })) })),
}, async page => {
  const place = () => page.evaluate(() => ['.turntable', '#library-panel .ph'].map(name => document.querySelector(name).getBoundingClientRect().top));
  const before = await place();
  await rows(page).nth(5).hover();
  await page.mouse.wheel(0, 100000);
  await page.waitForFunction(() => document.getElementById('track-list').scrollTop > 1000);
  assert.deepEqual(await place(), before);
  const last = await rows(page).last().boundingBox(), player = await page.locator('.deck').boundingBox();
  assert.ok(last.y > before[1] && last.y + last.height <= player.y);
  assert.equal(await page.locator('main').evaluate(main => main.scrollHeight - main.clientHeight), 0);
  if (process.env.SHOT) await page.screenshot({ path: process.env.SHOT + 'lib.png' });
  await tab(page, 'favorites');
  assert.equal(await page.locator('#track-list').evaluate(list => list.scrollTop), 0);
  // A low window has no room for the player and a list, so the page scrolls.
  await page.setViewportSize({ width: 1280, height: 500 });
  assert.ok(await page.locator('main').evaluate(main => main.scrollHeight > main.clientHeight));
});

scenario('LARGE library keeps 1000 songs searchable and the last row reachable', {
  viewport: { width: 390, height: 844 },
  prepare: page => page.route('**/api/library', route => route.fulfill({ json: Array.from({ length: 1000 }, (_, index) => ({
    file: 'track-' + index + '.mp3', title: 'Bản nhạc ' + String(index + 1).padStart(4, '0'), format: 'mp3',
  })) })),
}, async page => {
  await rows(page).last().waitFor();
  assert.equal(await rows(page).count(), 1000);
  await rows(page).last().scrollIntoViewIfNeeded();
  assert.equal(await rows(page).last().evaluate(el => {
    const row = el.getBoundingClientRect();
    const main = document.querySelector('main').getBoundingClientRect();
    return row.top >= main.top && row.bottom <= main.bottom + 1;
  }), true);
  await page.locator('#url-input').fill('ban nhac 1000');
  assert.equal(await rows(page).count(), 1);
  assert.equal(await rows(page).first().locator('.track-name').textContent(), 'Bản nhạc 1000');
});

for (const width of [390, 1440]) {
  scenario('SYNCTARGETS matches the prototype segmented control at ' + width + 'px', {
    viewport: { width, height: 844 },
    reducedMotion: 'reduce',
  }, async page => {
    await tab(page, 'sync');
    const group = page.getByRole('group', { name: 'Target', exact: true });
    const usb = group.getByRole('button', { name: 'USB', exact: true });
    const drive = group.getByRole('button', { name: 'Google Drive', exact: true });
    assert.equal(await usb.locator('use').getAttribute('href'), '#i-usb');
    assert.equal(await drive.locator('use').getAttribute('href'), '#i-cloud');
    assert.equal(await usb.getAttribute('aria-pressed'), 'true');
    const groupBox = await group.boundingBox();
    const thumb = group.locator('.thumb');
    const initial = await thumb.boundingBox();
    assert.equal(Math.round(initial.width), Math.round(groupBox.width / 2));
    assert.equal(initial.height, width === 390 ? 36 : 32);
    await drive.click();
    await page.getByRole('button', { name: 'Connect Google Drive' }).waitFor();
    assert.equal(await drive.getAttribute('aria-pressed'), 'true');
    assert.equal(await usb.getAttribute('aria-pressed'), 'false');
    assert.ok(Math.abs((await thumb.boundingBox()).x - initial.x - initial.width) <= 1);
  });
}

for (const theme of ['light', 'dark']) {
  scenario('SEARCHFOCUS search field stays borderless on pointer and keyboard focus in ' + theme, {
    reducedMotion: 'reduce',
  }, async page => {
    if (theme === 'dark') await page.getByRole('switch').click();
    const search = page.locator('#url-input');
    await search.click();
    assert.equal(await style(page, '#url-input', 'outlineStyle'), 'none');
    await search.press('Shift+Tab');
    await page.keyboard.press('Tab');
    assert.equal(await search.evaluate(input => input.matches(':focus-visible')), true);
    assert.equal(await style(page, '#url-input', 'outlineStyle'), 'none');
    const icon = page.locator('.track-search > .icon').first();
    const { color, accent } = await icon.evaluate(node => ({
      color: getComputedStyle(node).color,
      accent: getComputedStyle(document.body).getPropertyValue('--hl'),
    }));
    const expected = theme === 'light' ? ['rgb(6, 93, 43)', '#065D2B'] : ['rgb(87, 228, 129)', '#57E481'];
    assert.deepEqual([color, accent.trim()], expected);
  });
}

scenario('BULKDESIGN desktop ratio, selections and track names stay in their rows', {
  viewport: { width: 1440, height: 900 },
  prepare: page => page.route('**/api/library', route => route.fulfill({ json: tracks.map((track, i) => ({
    ...track, id: 'bulk-' + i, title: 'Một bài nhạc tiếng Việt có tên khá dài ' + (i + 1), artist: 'Nghệ sĩ',
  })) })),
}, async page => {
  await page.locator('#bulk-cover').click();
  const dialog = page.getByRole('dialog');
  assert.equal(Math.round((await dialog.locator('.dlg').boundingBox()).width), 840);
  const ratio = dialog.getByRole('group', { name: 'Crop ratio' });
  assert.deepEqual(await ratio.locator('button').allTextContents(), ['1:1', '4:3', '16:9', 'Custom']);
  await ratio.getByRole('button', { name: '4:3' }).click();
  assert.equal(await ratio.getByRole('button', { name: '4:3' }).getAttribute('aria-pressed'), 'true');
  await dialog.getByText('Selected 2 / 2 tracks', { exact: true }).waitFor();
  assert.equal(await dialog.getByRole('button', { name: 'Apply' }).isVisible(), false);
  const row = dialog.locator('.br').first();
  const positions = await row.evaluate(el => {
    const checkbox = el.querySelector('input').getBoundingClientRect();
    const title = el.querySelector('b').getBoundingClientRect();
    const actions = el.querySelector('.nw').getBoundingClientRect();
    return { checkbox: checkbox.right, title: title.left, titleRight: title.right, actions: actions.left };
  });
  assert.ok(positions.checkbox < positions.title && positions.titleRight <= positions.actions);
});

scenario('UPDATEINLINE downloader progress and result stay under the System control', {
  prepare: async page => {
    await page.route('**/api/download-system', route => route.fulfill({ json: { canUpdate: true, update: { phase: 'idle' } } }));
  },
}, async page => {
  const update = page.locator('#update-downloader');
  const server = '**/api/download-system';
  await page.route('**/api/download-system/update', async route => {
    await page.unroute(server);
    await page.route(server, response => response.fulfill({ json: { canUpdate: true, update: { phase: 'done', version: '2026.12.30' } } }));
    return route.fulfill({ status: 202, json: { phase: 'updating' } });
  });
  await tab(page, 'settings');
  await update.click();
  await page.locator('#downloader-update-status').getByText('Updated 2026.12.30').waitFor();
  assert.equal(await page.locator('#global-status').isVisible(), false);
  assert.equal(await update.isEnabled(), true);
});
