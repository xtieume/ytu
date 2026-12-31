'use strict';

// Browser cases for docs/specs/F-0003/spec.md.

const seed = (page, files) => page.evaluate(async entries => {
  const root = await (await navigator.storage.getDirectory()).getDirectoryHandle('test-usb', {create: true});
  for (const [path, contents] of Object.entries(entries)) {
    const names = path.split('/');
    let folder = root;
    for (const name of names.slice(0, -1)) folder = await folder.getDirectoryHandle(name, {create: true});
    const writer = await (await folder.getFileHandle(names.at(-1), {create: true})).createWritable();
    await writer.write(contents);
    await writer.close();
  }
}, files);

// Every file on the fake drive, as {path: contents}.
const drive = page => page.evaluate(async () => {
  const found = {};
  async function read(folder, prefix) {
    for await (const [name, handle] of folder.entries()) {
      if (handle.kind === 'directory') await read(handle, prefix + name + '/');
      else found[prefix + name] = await (await handle.getFile()).text();
    }
  }
  await read(await (await navigator.storage.getDirectory()).getDirectoryHandle('test-usb'), '');
  return found;
});

const picker = () => {
  window.showDirectoryPicker = async () => (await navigator.storage.getDirectory()).getDirectoryHandle('test-usb', {create: true});
};
const song = (id, file, more = {}) => ({id, file, title: file.split('/').pop().replace(/\.mp3$/, ''), format: 'mp3', addedAt: '2026-01-01T00:00:00Z', current: {type: 'mp3', quality: '128k'}, ...more});
const genres = ['Rap', 'Remix', 'Khác'];

// Serves a library, suggestions and moves the way the server does.
async function library(page, songs) {
  const state = {songs, genres: [...genres], posts: [], fail: '', moved: []};
  await page.route('**/api/library', route => route.fulfill({json: state.songs}));
  await page.route('**/api/arrange', async route => {
    if (route.request().method() === 'GET') {
      return route.fulfill({json: {genres: state.genres, items: state.songs.map(item => {
        const folder = item.file.split('/').slice(0, -1).join('/');
        return {id: item.id, title: item.title, artist: item.artist, folder, genre: folder ? (state.genres.includes(folder) ? folder : '') : item.guess || 'Khác', reason: folder ? undefined : item.guess ? 'keyword' : 'unsure'};
      })}});
    }
    const {items} = route.request().postDataJSON();
    state.posts.push(items);
    if (state.fail === 'sync_running') return route.fulfill({status: 409, json: {code: 'sync_running'}});
    const moved = [], failed = [];
    for (const {id, folder, name} of items) {
      if (state.fail === id) { failed.push({id, code: 'move_failed'}); continue; }
      const item = state.songs.find(item => item.id === id);
      const parts = item.file.split('/'), old = parts.pop();
      moved.push({id, folder: parts.join('/'), name: old});
      state.songs = state.songs.map(other => other === item ? {...item, file: (folder ? folder + '/' : '') + (name || old)} : other);
    }
    await route.fulfill({json: {moved, failed}});
  });
  await page.reload();
  await page.locator('.track-row').first().waitFor();
  return state;
}
const files = state => state.songs.map(item => item.file).sort();

module.exports = ({scenario, tab, pick, assert}) => {
  const open = page => page.getByRole('button', {name: 'Organize', exact: true}).click();
  const titles = page => page.locator('.track-name').allTextContents();

  scenario('FOLDER15 the library filters by genre and by not sorted', {}, async page => {
    await library(page, [song('a', 'Rap/a.mp3'), song('b', 'Rap/deep/b.mp3'), song('c', 'c.mp3'), song('d', 'Albums/d.mp3', {liked: true}), song('e', 'Khác/e.mp3')]);
    // TC-62 a genre shows everything below its folder
    await pick(page, 'Genre', 'Rap');
    assert.deepEqual((await titles(page)).sort(), ['a', 'b']);
    // TC-63 not sorted shows only the top level
    await pick(page, 'Genre', 'Not sorted');
    assert.deepEqual(await titles(page), ['c']);
    // TC-64 the filter does not hide favorites and search still applies
    await pick(page, 'Genre', 'All genres');
    assert.equal((await titles(page)).length, 5);
    await pick(page, 'Genre', 'Rap');
    await page.locator('#url-input').fill('zzz');
    assert.equal((await titles(page)).length, 0);
    await page.locator('#url-input').fill('');
    await tab(page, 'favorites');
    assert.equal(await page.getByRole('combobox', {name: 'Genre'}).isVisible(), false);
    assert.deepEqual(await titles(page), ['d']);
  });

  scenario('FOLDER15 a library without folders has no filter', {}, async page => {
    // TC-65
    assert.equal(await page.getByRole('combobox', {name: 'Genre'}).isVisible(), false);
  });

  scenario('FOLDER11 organizing moves only after Apply and reports what failed', {}, async page => {
    const state = await library(page, [song('a', 'Party remix.mp3', {guess: 'Remix'}), song('b', 'Other.mp3'), song('c', 'Bad.mp3'), song('d', 'Rap/d.mp3')]);
    await open(page);
    const dialog = page.getByRole('dialog');
    await dialog.getByText('From the title').waitFor();
    await dialog.getByText('3 not sorted').waitFor();
    // TC-66 choosing and closing changes nothing
    await pick(page, 'Folder for Other', 'Rap');
    await dialog.getByRole('button', {name: 'Close'}).click();
    assert.equal(state.posts.length, 0);
    // TC-67 the chosen folders are sent and a failure is named while the rest move
    await open(page);
    await pick(page, 'Folder for Other', 'Rap');
    state.fail = 'c';
    await dialog.getByRole('button', {name: 'Move 3 tracks'}).click();
    await dialog.getByRole('alert').getByText('Could not move: Bad').waitFor();
    assert.deepEqual(state.posts[0], [{id: 'a', folder: 'Remix'}, {id: 'b', folder: 'Rap'}, {id: 'c', folder: 'Khác'}]);
    assert.deepEqual(files(state), ['Bad.mp3', 'Rap/Other.mp3', 'Rap/d.mp3', 'Remix/Party remix.mp3']);
    // TC-68 leaving a track as is skips it, and a sorted track can be moved
    await pick(page, 'Folder for Bad', 'Leave as is');
    assert.ok(await dialog.getByRole('button', {name: 'Move 0 tracks'}).isDisabled());
    await dialog.getByRole('checkbox', {name: 'Show sorted tracks'}).check();
    await pick(page, 'Folder for d', 'Remix');
    await dialog.getByRole('button', {name: 'Move 1 track'}).click();
    await dialog.waitFor({state: 'hidden'});
    assert.deepEqual(state.posts[1], [{id: 'd', folder: 'Remix'}]);
  });

  scenario('FOLDER12 undo sends back the earlier folder and name', {}, async page => {
    const state = await library(page, [song('a', 'a.mp3'), song('b', 'Albums/2020/b.mp3')]);
    await open(page);
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('checkbox', {name: 'Show sorted tracks'}).check();
    await pick(page, 'Folder for b', 'Rap');
    await dialog.getByRole('button', {name: 'Move 2 tracks'}).click();
    await page.getByText('Moved 2 tracks').waitFor();
    assert.deepEqual(files(state), ['Khác/a.mp3', 'Rap/b.mp3']);
    // TC-69
    await page.getByRole('button', {name: 'Undo'}).click();
    await page.getByText('Moved 2 tracks').waitFor({state: 'detached'});
    assert.deepEqual(state.posts[1], [{id: 'b', folder: 'Albums/2020', name: 'b.mp3'}, {id: 'a', folder: '', name: 'a.mp3'}]);
    assert.deepEqual(files(state), ['Albums/2020/b.mp3', 'a.mp3']);
    // TC-115 only the last Apply is undone
    await open(page);
    await pick(page, 'Folder for a', 'Remix');
    await dialog.getByRole('button', {name: 'Move 1 track'}).click();
    await page.getByText('Moved 1 track').waitFor();
    await open(page);
    await dialog.getByRole('checkbox', {name: 'Show sorted tracks'}).check();
    await pick(page, 'Folder for b', 'Rap');
    await dialog.getByRole('button', {name: 'Move 1 track'}).click();
    await page.getByRole('button', {name: 'Undo'}).last().click();
    await page.waitForFunction(() => [...document.querySelectorAll('.track-row')].some(row => row.dataset.track === 'Albums/2020/b.mp3'));
    assert.deepEqual(files(state), ['Albums/2020/b.mp3', 'Remix/a.mp3']);
  });

  scenario('FOLDER13 genres can be added, renamed and deleted', {}, async page => {
    const state = await library(page, [song('a', 'Rap/a.mp3'), song('b', 'b.mp3')]);
    const sent = [];
    let refuse = 'genre_exists';
    await page.route('**/api/genres', async route => {
      const {from, to} = route.request().postDataJSON();
      sent.push([from, to]);
      if (refuse) return route.fulfill({status: 409, json: {code: refuse}});
      if (!from) state.genres.push(to);
      else state.genres = to ? state.genres.map(name => name === from ? to : name) : state.genres.filter(name => name !== from);
      if (from && to) state.songs = state.songs.map(item => ({...item, file: item.file.replace(from + '/', to + '/')}));
      await route.fulfill({json: {genres: state.genres}});
    });
    await open(page);
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('button', {name: 'Genres'}).click();
    // TC-70 a refusal is explained
    await dialog.getByRole('textbox', {name: 'New genre'}).fill('rap');
    await dialog.getByRole('button', {name: 'Add'}).click();
    await dialog.getByRole('alert').getByText('That folder already exists.').waitFor();
    refuse = '';
    // TC-71 a decomposed name is sent composed
    await dialog.getByRole('textbox', {name: 'New genre'}).fill('Thie\u0302\u0301u nhi');
    await dialog.getByRole('button', {name: 'Add'}).click();
    await dialog.getByText('Thiếu nhi', {exact: true}).waitFor();
    assert.deepEqual(sent[1], ['', 'Thiếu nhi']);
    // TC-72 a genre with tracks and the fallback genre cannot be deleted
    assert.ok(await dialog.getByRole('button', {name: 'Delete Rap'}).isDisabled());
    assert.equal(await dialog.getByRole('button', {name: 'Delete Khác'}).count(), 0);
    assert.equal(await dialog.getByRole('button', {name: 'Rename Khác'}).count(), 0);
    // TC-73 rename follows the songs, delete removes the choice
    await dialog.getByRole('button', {name: 'Rename Rap'}).click();
    await dialog.getByRole('textbox', {name: 'New name for Rap'}).fill('Hip hop');
    await dialog.getByRole('button', {name: 'Save'}).click();
    await dialog.getByText('Hip hop', {exact: true}).waitFor();
    await dialog.getByRole('button', {name: 'Delete Remix'}).click();
    await dialog.getByText('Remix', {exact: true}).waitFor({state: 'detached'});
    await dialog.getByRole('button', {name: 'Close'}).click();
    await page.getByRole('combobox', {name: 'Genre'}).click();
    assert.ok(await page.getByRole('option', {name: 'Hip hop'}).isVisible());
  });

  scenario('FOLDER16 a download asks for a folder and defaults to none', {}, async page => {
    await page.route('**/api/settings', route => route.fulfill({json: {language: 'en', defaultFormat: 'mp3', defaultQuality: '128k', hasFFmpeg: true, hasYtdlp: true, genres}}));
    await page.route('**/api/info', route => route.fulfill({json: {id: 'abcdefghijk', title: 'Link', webpageUrl: 'https://youtu.be/abcdefghijk'}}));
    await page.route('**/api/playlist', route => route.fulfill({json: [{id: 'abcdefghijk', url: 'https://youtu.be/abcdefghijk', title: 'Listed'}]}));
    const sent = [];
    await page.route('**/api/download', route => { sent.push(route.request().postDataJSON().folder); return route.fulfill({status: 201, json: {id: 'job' + sent.length, title: 'Link', status: 'pending', phase: 'queued'}}); });
    await page.reload();
    await page.locator('.track-row').first().waitFor();
    const link = async url => { await page.locator('#url-input').fill(url); await page.getByRole('button', {name: 'Open link'}).click(); };
    // TC-74 the default is the top level
    await link('https://youtu.be/abcdefghijk');
    await page.locator('#btn-download').click();
    await page.waitForFunction(() => document.querySelector('#preview').hidden);
    // TC-75 the chosen genre is sent once and not remembered
    await link('https://youtu.be/abcdefghijk');
    await pick(page, 'Folder', 'Rap');
    await page.locator('#btn-download').click();
    await page.waitForFunction(() => document.querySelector('#preview').hidden);
    await link('https://youtu.be/abcdefghijk');
    await page.locator('#btn-download').click();
    await page.waitForFunction(() => document.querySelector('#preview').hidden);
    // TC-76 playlists have the same choice
    await link('https://www.youtube.com/playlist?list=PL1234567890');
    await page.locator('#playlist-modal').getByRole('combobox', {name: 'Folder'}).click();
    await page.getByRole('option', {name: 'Remix'}).click();
    await page.locator('#btn-download-playlist').click();
    await page.locator('#playlist-modal').waitFor({state: 'hidden'});
    assert.deepEqual(sent, ['', 'Rap', '', 'Remix']);
  });

  scenario('FOLDER18 the playing song and the queue follow a move', {}, async page => {
    const state = await library(page, [song('a', 'a.mp3'), song('b', 'b.mp3', {addedAt: '2025-01-01T00:00:00Z'})]);
    const played = [];
    page.on('request', request => { if (request.url().includes('/api/audio')) played.push(new URL(request.url()).searchParams); });
    await page.locator('.track-main').first().click();
    await page.waitForFunction(() => document.querySelector('#library-audio').duration > 0);
    assert.equal(played[0].get('id'), 'a');
    await open(page);
    await page.getByRole('dialog').getByRole('button', {name: 'Move 2 tracks'}).click();
    await page.waitForFunction(() => document.querySelector('.track-row')?.dataset.track.startsWith('Khác/'));
    // TC-77 the row stays marked as playing and the audio is not restarted
    assert.equal(await page.locator('.track-row[aria-current=true]').getAttribute('data-track'), 'Khác/a.mp3');
    assert.ok(new URL(await page.locator('#library-audio').evaluate(audio => audio.src)).searchParams.get('id') === 'a');
    // TC-78 the queued song plays from its new place
    await page.locator('#player-next').click();
    await page.waitForFunction(() => document.querySelector('#player-title').textContent === 'b');
    await page.waitForFunction(() => document.querySelector('#library-audio').src.includes('b.mp3'));
    assert.equal(new URL(await page.locator('#library-audio').evaluate(audio => audio.src)).searchParams.get('file'), 'Khác/b.mp3');
    assert.equal(state.posts.length, 1);
  });

  scenario('FOLDER20 organizing during a sync says why it waits', {}, async page => {
    const state = await library(page, [song('a', 'a.mp3')]);
    state.fail = 'sync_running';
    await open(page);
    await page.getByRole('dialog').getByRole('button', {name: 'Move 1 track'}).click();
    // TC-79
    await page.getByRole('alert').getByText('A sync is running. Try again when it finishes.').waitFor();
    assert.deepEqual(files(state), ['a.mp3']);
  });

  for (const lang of ['vi', 'en']) {
    scenario('FOLDER22 the dialog fits a phone in ' + lang, {viewport: {width: 390, height: 844}}, async page => {
      await library(page, [song('a', 'Một cái tên bài hát rất dài để thử xem có tràn màn hình hay không.mp3', {artist: 'Ca sĩ cũng có tên rất dài'}), song('b', 'Rap/b.mp3')]);
      if (lang === 'vi') await page.locator('#language-switch').click();
      await page.waitForFunction(lang => document.documentElement.lang === lang, lang);
      const fits = async () => assert.deepEqual(await page.evaluate(() => {
        const edge = innerWidth;
        const wide = [...document.querySelectorAll('#song-dialog[open] *, .ph *')].filter(item => item.checkVisibility() && !item.closest('.selp') && item.getBoundingClientRect().right > edge + 1);
        return [document.documentElement.scrollWidth, wide.map(item => item.className)];
      }), [390, []]);
      await fits();
      // TC-80 both languages are complete and nothing overflows
      const words = {vi: ['Sắp xếp', 'Sắp xếp nhạc', 'Xếp 1 bài', 'Thể loại', 'Thể loại mới'], en: ['Organize', 'Organize music', 'Move 1 track', 'Genres', 'New genre']}[lang];
      await page.getByRole('button', {name: words[0], exact: true}).click();
      const dialog = page.getByRole('dialog', {name: words[1]});
      await dialog.getByRole('button', {name: words[2]}).waitFor();
      await fits();
      if (lang === 'en') assert.doesNotMatch((await dialog.innerText()).replace(/Một cái.*|Ca sĩ.*|Khác/g, ''), /[ăâđêôơưạảấầẩẫậắằẳẵặẹẻẽếềểễệỉịọỏốồổỗộớờởỡợụủứừửữựỳỵỷỹ]/i);
      // TC-81 folders are chosen with ytu's dropdown
      assert.equal(await dialog.locator('select').count(), 0);
      assert.equal(await dialog.getByRole('combobox').count(), 1);
      await dialog.getByRole('button', {name: words[3], exact: true}).click();
      await dialog.getByRole('textbox', {name: words[4]}).waitFor();
      await fits();
    });
  }

  // The plan is written by hand; only the browser side runs.
  async function runPlan(page, items, handle = {}) {
    const requests = [];
    await page.route('**/api/sync/plan', route => {
      const {right} = route.request().postDataJSON();
      page.inventory = right;
      return route.fulfill({json: {id: 'reviewed', deletes: [], items: page.finished ? [] : items(name => right.find(item => item.file === name))}});
    });
    await page.route('**/api/sync/run', route => route.fulfill({json: {status: {id: 'usb'}, client: 'fixture'}}));
    await page.route('**/api/sync/file?**', route => {
      requests.push(route.request().method());
      return handle.file ? handle.file(route) : route.fulfill({json: {ok: true}});
    });
    await page.route('**/api/sync/progress?**', route => route.fulfill({json: {}}));
    await page.route('**/api/sync/finish?**', route => { page.finished = route.request().postDataJSON(); return route.fulfill({json: {}}); });
    await tab(page, 'sync');
    await page.getByRole('button', {name: 'Choose USB folder'}).click();
    const run = page.getByRole('button', {name: 'Run sync'});
    await run.waitFor();
    return {requests, async run() { await run.click(); await page.getByText(/^Processed/).waitFor(); }};
  }
  const track = (file, contents) => ({file, title: file.split('/').pop(), type: 'mp3', bytes: Buffer.byteLength(contents)});

  scenario('FOLDER02 a USB drive is read at every depth without system folders', {init: picker}, async page => {
    await seed(page, {'top.mp3': '1', 'Rap/Old/deep.mp3': '2', 'System Volume Information/a.mp3': 'x', '$RECYCLE.BIN/b.mp3': 'x', 'Rap/@eaDir/c.mp3': 'x', '.hidden/d.mp3': 'x', 'Rap/._e.mp3': 'x', '#recycle/f.mp3': 'x', '#snapshot/g.mp3': 'x', '@Recycle/h.mp3': 'x', 'RECYCLER/i.mp3': 'x', 'lost+found/j.mp3': 'x', 'notes.txt': 'x'});
    await runPlan(page, () => [{key: '1', kind: 'L', action: 'toRight', left: track('n.mp3', 'n'), rightTo: 'n.mp3'}]);
    // TC-82
    assert.deepEqual(page.inventory.map(item => [item.file, item.title]).sort(), [['Rap/Old/deep.mp3', 'deep'], ['top.mp3', 'top']]);
  });

  scenario('FOLDER04 copies land in subfolders on a USB drive', {init: picker}, async page => {
    await seed(page, {'Rap/low.mp3': 'low', 'Rap/video.mp3': 'old type'});
    const sync = await runPlan(page, find => [
      {key: '1', kind: 'L', action: 'toRight', left: track('A/B/new.mp3', 'fresh'), rightTo: 'A/B/new.mp3'},
      {key: '2', kind: 'diff', action: 'toRight', left: track('Remix/low.mp3', 'fresh'), right: find('Rap/low.mp3'), rightTo: 'Remix/low.mp3'},
      {key: '3', kind: 'diff', action: 'toRight', left: {...track('Rap/video.mp4', 'fresh'), type: 'mp4'}, right: find('Rap/video.mp3'), rightTo: 'Rap/video.mp4'},
    ], {file: route => route.fulfill({body: 'fresh'})});
    await sync.run();
    // TC-83 new folders are created, and a replacement in another folder or type leaves no old copy
    assert.deepEqual(await drive(page), {'A/B/new.mp3': 'fresh', 'Remix/low.mp3': 'fresh', 'Rap/video.mp4': 'fresh'});
  });

  scenario('FOLDER09 a USB drive moves tracks and shows both folders', {init: picker}, async page => {
    await seed(page, {'Bolero/a.mp3': 'song', 'b.mp3': 'other'});
    const sync = await runPlan(page, find => [
      {key: '1', kind: 'moved', action: 'moveRight', allowed: ['moveRight', 'moveLeft', 'skip'], left: track('Remix/a.mp3', 'song'), right: find('Bolero/a.mp3'), rightTo: 'Remix/a.mp3'},
      {key: '2', kind: 'moved', action: 'moveLeft', allowed: ['moveRight', 'moveLeft', 'skip'], left: track('Rap/b.mp3', 'other'), right: find('b.mp3'), leftTo: 'Pop/b.mp3'},
    ]);
    // TC-84 the row names the old and the new folder
    await page.getByText('Bolero to Remix', {exact: true}).waitFor();
    await page.getByText('Move 2 to another folder').waitFor();
    assert.ok(await page.getByText('Rap to Pop', {exact: true}).isVisible());
    await sync.run();
    // TC-85 USB moves need no download, server moves are asked for
    assert.deepEqual(await drive(page), {'Remix/a.mp3': 'song', 'b.mp3': 'other'});
    assert.deepEqual(sync.requests, ['PATCH']);
    assert.deepEqual(page.finished, {completed: 2, failed: [], state: 'done'});
  });

  scenario('FOLDER09 a USB move never loses or replaces a track', {init: picker}, async page => {
    await seed(page, {'Bolero/a.mp3': 'original', 'Remix/a.mp3': 'someone else', 'Bolero/b.mp3': 'second'});
    const sync = await runPlan(page, find => [
      {key: 'taken', kind: 'moved', action: 'moveRight', left: track('Remix/a.mp3', 'original'), right: find('Bolero/a.mp3'), rightTo: 'Remix/a.mp3'},
      {key: 'broken', kind: 'moved', action: 'moveRight', left: track('Remix/b.mp3', 'second'), right: find('Bolero/b.mp3'), rightTo: 'Remix/b.mp3'},
    ]);
    // A drive that stores other bytes of the same length.
    await page.evaluate(() => {
      const create = FileSystemFileHandle.prototype.createWritable;
      FileSystemFileHandle.prototype.createWritable = async function (...options) {
        const real = await create.apply(this, options);
        return new WritableStream({write: () => real.write('damage'), close: () => real.close(), abort: () => real.abort()});
      };
    });
    await sync.run();
    // TC-86 a file at the destination stays, and TC-87 a damaged copy is removed while the original stays
    assert.deepEqual(await drive(page), {'Bolero/a.mp3': 'original', 'Remix/a.mp3': 'someone else', 'Bolero/b.mp3': 'second'});
    assert.deepEqual(page.finished.failed, ['taken', 'broken']);
  });

  scenario('FOLDER09 stopping after the copy is checked leaves one track', {init: picker}, async page => {
    await seed(page, {'Bolero/a.mp3': 'song'});
    // TC-111
    await page.evaluate(async () => {
      const directory = await showDirectoryPicker();
      const stop = new AbortController();
      const slice = Blob.prototype.slice;
      Blob.prototype.slice = function (...range) { stop.abort(); return slice.apply(this, range); };
      try { await moveUSBFile(directory, 'Bolero/a.mp3', 'Remix/a.mp3', stop.signal); } finally { Blob.prototype.slice = slice; }
    });
    assert.deepEqual(await drive(page), {'Remix/a.mp3': 'song'});
  });

  scenario('FOLDER07 a USB folder that cannot be read stops the sync', {init: picker}, async page => {
    await seed(page, {'Rap/a.mp3': 'song', 'b.mp3': 'other'});
    await page.evaluate(() => {
      const entries = FileSystemDirectoryHandle.prototype.entries;
      FileSystemDirectoryHandle.prototype.entries = function () {
        if (this.name === 'Rap') throw new DOMException('Unreadable', 'NotReadableError');
        return entries.call(this);
      };
    });
    let planned = 0;
    await page.route('**/api/sync/plan', route => { planned++; return route.fulfill({json: {id: 'x', items: [], deletes: []}}); });
    await tab(page, 'sync');
    await page.getByRole('button', {name: 'Choose USB folder'}).click();
    // TC-112 nothing is compared, so nothing can look deleted
    await page.getByRole('button', {name: 'Check again'}).waitFor();
    await page.getByText('A folder on the USB drive cannot be read, so nothing was compared.').waitFor();
    assert.equal(planned, 0);
    assert.equal(await page.getByRole('button', {name: 'Run sync'}).isVisible(), false);
  });

  scenario('FOLDER20 a long USB move keeps its session', {init: picker}, async page => {
    await seed(page, {'Bolero/a.mp3': 'song'});
    await page.clock.install();
    const sync = await runPlan(page, find => [
      {key: '1', kind: 'moved', action: 'moveRight', left: track('Remix/a.mp3', 'song'), right: find('Bolero/a.mp3'), rightTo: 'Remix/a.mp3'},
    ]);
    const progress = [];
    await page.route('**/api/sync/progress?**', route => { progress.push(route.request().postDataJSON().completed); return route.fulfill({json: {}}); });
    await page.evaluate(() => {
      const create = FileSystemFileHandle.prototype.createWritable;
      FileSystemFileHandle.prototype.createWritable = async function (...options) {
        window.writing = true;
        await new Promise(resolve => { window.release = resolve; });
        return create.apply(this, options);
      };
    });
    const done = sync.run();
    await page.waitForFunction(() => window.writing);
    // TC-110 the server ends a silent run after two minutes
    await page.clock.runFor(100000);
    await page.waitForTimeout(300);
    assert.deepEqual(progress, [0, 0, 0]);
    await page.evaluate(() => window.release());
    await done;
    assert.deepEqual(page.finished, {completed: 1, failed: [], state: 'done'});
  });
};
