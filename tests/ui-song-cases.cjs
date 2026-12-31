'use strict';

module.exports = ({scenario, assert, tracks}) => {
  const sourceUrl = 'https://www.youtube.com/watch?v=ABCDEFGHIJK';
  const tracksWithIDs = tracks.map((track, index) => ({
    ...track, id: 'song-' + index, sourceUrl, seconds: 160,
    current: {type: 'mp3', quality: '192k', kbps: 192},
  }));
  const edit = page => page.getByRole('button', {name: 'Edit cover'}).first().click();
  const makeCatalog = async (page, songs = tracksWithIDs) => {
    await page.route('**/api/library', route => route.fulfill({json: songs}));
    await page.locator('#track-refresh').click();
    await page.getByRole('button', {name: 'Edit cover'}).first().waitFor();
  };

  scenario('SONGS cover search reports outages and empty results, then validates the crop before saving', {}, async page => {
    await makeCatalog(page);
    let searches = 0;
    const uploads = [];
    await page.route('**/api/songs/song-0/covers?**', route => {
      searches++;
      if (searches === 1) return route.fulfill({status: 503, body: 'offline'});
      return route.fulfill({json: {original: searches > 2, candidates: []}});
    });
    await page.route('**/api/songs/song-0/cover', async route => {
      uploads.push(route.request().postData());
      if (uploads.length === 1) return route.fulfill({status: 422, json: {code: 'cover_invalid'}});
      await route.fulfill({status: 204});
    });
    await edit(page);
    const dialog = page.getByRole('dialog');
    const find = dialog.getByRole('button', {name: 'Find cover', exact: true});
    const apply = dialog.getByRole('button', {name: 'Apply cover', exact: true});
    await dialog.getByRole('alert').getByText(/image source did not respond/i).waitFor();
    await find.click();
    await dialog.getByText(/no covers found/i).waitFor();
    assert.ok(await apply.isDisabled());
    const loaded = page.waitForResponse(response => response.url().includes('/covers?'));
    await find.click();
    await loaded;
    await dialog.getByRole('group', {name: 'Crop ratio'}).getByRole('button', {name: 'Custom'}).click();
    await dialog.getByRole('spinbutton', {name: 'Width'}).fill('0');
    await apply.click();
    assert.equal(uploads.length, 0);
    await dialog.getByRole('spinbutton', {name: 'Width'}).fill('3');
    await dialog.getByRole('spinbutton', {name: 'Height'}).fill('2');
    await apply.click();
    await dialog.getByRole('alert').getByText(/cover could not be saved/i).waitFor();
    await apply.click();
    await dialog.waitFor({state: 'hidden'});
    assert.deepEqual(JSON.parse(uploads[1]), {url: '', ratio: '3:2'}); // No new image: the current cover is cropped again.
    assert.equal(await page.evaluate(() => localStorage.getItem('ytu.cover-ratio')), '3:2');
    await edit(page);
    assert.equal(await dialog.getByRole('spinbutton', {name: 'Width'}).inputValue(), '3');
    await page.locator('#song-close').click();
    await dialog.waitFor({state: 'hidden'});
  });

  scenario('SONGS batch cover retries only checked tracks with results and supports stopping a search', {}, async page => {
    await makeCatalog(page);
    let attempts = 0;
    let requestSecond = 0;
    const results = [];
    await page.route('**/api/songs/*/covers', async route => {
      if (route.request().url().includes('song-1')) {
        requestSecond++;
        return route.fulfill({status: 503, json: {}});
      }
      await route.fulfill({json: {candidates: [{url: '/api/artwork?file=' + encodeURIComponent(tracks[0].file)}]}});
    });
    await page.route('**/api/songs/*/cover', async route => {
      attempts++;
      results.push({path: new URL(route.request().url()).pathname, ...route.request().postDataJSON()});
      await route.fulfill({status: attempts === 1 ? 409 : 200, json: {}});
    });
    const dialog = page.getByRole('dialog');
    await page.locator('#bulk-cover').click();
    const find = dialog.getByRole('button', {name: /^Find \d/});
    const stop = dialog.getByRole('button', {name: 'Stop', exact: true});
    assert.equal(await dialog.getByRole('button', {name: /^Next cover/}).first().isDisabled(), true);
    await page.route('**/api/songs/song-0/covers', async route => {
      await stop.click();
      await route.abort();
    }, {times: 1});
    await find.click();
    await stop.waitFor({state:'hidden'});
    assert.equal(requestSecond, 0);
    const failedCover = page.waitForResponse(response => response.url().endsWith('/api/songs/song-1/covers') && response.status() === 503);
    await find.click();
    await failedCover;
    await stop.waitFor({ state: 'hidden' });
    await dialog.locator('.nw').getByText('Not searched', {exact: true}).waitFor();
    assert.equal(requestSecond, 1);
    await dialog.getByText('1 searches failed. The image source did not respond.').waitFor();
    const apply = dialog.getByRole('button', {name: /^Apply 1 cover/});
    await dialog.getByRole('checkbox', {name: tracks[0].title}).uncheck();
    assert.equal(await apply.isVisible(), false);
    assert.equal(await dialog.getByRole('checkbox', {name: 'Select all'}).evaluate(input => input.indeterminate), true);
    await dialog.getByRole('checkbox', {name: tracks[0].title}).check();
    await apply.click();
    await dialog.getByText('1 cover could not be saved.', {exact:true}).waitFor();
    await apply.click();
    await dialog.waitFor({state:'hidden'});
    assert.equal(results.length, 2);
    assert.equal(results[0].path, '/api/songs/song-0/cover');
    assert.equal(results[0].ratio, '1:1');
    assert.deepEqual(results[0], results[1]);
  });

  scenario('SONGS version checks the source and refreshes downloads after queuing video', {}, async page => {
    await makeCatalog(page);
    const requests = [];
    await page.route('**/api/songs/song-0/redownload', route => {
      requests.push(route.request().postDataJSON());
      return route.fulfill({json: {id: 'queued'}});
    });
    await page.getByRole('button', {name: 'now MP3 192'}).first().click();
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('group', {name: 'Format', exact: true}).getByRole('button', {name: 'MP4'}).click();
    await dialog.getByRole('group', {name: 'Quality', exact: true}).getByRole('button', {name: '1080p'}).click();
    await dialog.getByText('about 52 MB').waitFor();
    const source = dialog.getByRole('textbox', {name: 'Source link'});
    await source.fill('not a link');
    const run = dialog.getByRole('button', {name: 'Redownload', exact: true}).last();
    await run.click();
    assert.equal(requests.length, 0);
    await source.fill(sourceUrl);
    await run.click();
    await dialog.waitFor({state: 'hidden'});
    await page.getByText('Added to downloads', {exact: true}).waitFor();
    assert.deepEqual(requests, [{url: sourceUrl, format: 'mp4', quality: '1080p', keepOld: false}]);
  });

  scenario('SONGS deletion and undo failures leave the appropriate track state visible', {}, async page => {
    let deleted = false;
    let deletes = 0;
    await page.route('**/api/library', route => route.fulfill({json: deleted ? tracksWithIDs.slice(1) : tracksWithIDs}));
    await page.route('**/api/songs/song-0', async route => {
      deletes++;
      if (deletes === 1) return route.fulfill({status: 409, json: {}});
      deleted = true;
      await route.fulfill({status: 204});
    });
    await page.route('**/api/songs/song-0/restore', route => route.fulfill({status: 409, json: {}}));
    await page.locator('#track-refresh').click();
    await edit(page);
    const dialog = page.getByRole('dialog');
    const remove = dialog.getByRole('button', {name: 'Remove track'});
    await remove.click();
    await page.locator('.toast.bad').getByText('Couldn’t save the change.').waitFor();
    assert.equal(deleted, false);
    await remove.click();
    await dialog.waitFor({state: 'hidden'});
    const undo = page.getByRole('button', {name: 'Undo'});
    const restored = page.waitForResponse(response => response.url().endsWith('/restore'));
    await undo.click();
    assert.equal((await restored).status(), 409);
    await page.locator('.toast.bad').waitFor();
    assert.ok(await undo.isEnabled());
    await page.locator('.track-row').filter({hasText: tracks[0].title}).waitFor({state: 'detached'});
  });
};
