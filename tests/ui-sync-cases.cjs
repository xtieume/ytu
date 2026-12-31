'use strict';

const usbPicker = () => {
  window.showDirectoryPicker = async () => {
    const root = await navigator.storage.getDirectory();
    return root.getDirectoryHandle('test-usb', {create: true});
  };
};

async function seedUSB(page, files) {
  await page.evaluate(async entries => {
    const root = await navigator.storage.getDirectory();
    const usb = await root.getDirectoryHandle('test-usb', {create: true});
    for (const [name, contents] of Object.entries(entries)) {
      const writer = await (await usb.getFileHandle(name, {create: true})).createWritable();
      await writer.write(contents);
      await writer.close();
    }
  }, files);
}

const readUSB = (page, name) => page.evaluate(async name => {
  const usb = await (await navigator.storage.getDirectory()).getDirectoryHandle('test-usb');
  try { return await (await (await usb.getFileHandle(name)).getFile()).text(); }
  catch (error) { if (error.name === 'NotFoundError') return null; throw error; }
}, name);

const file = (name, contents) => ({file: name + '.mp3', title: name, type: 'mp3', bytes: Buffer.byteLength(contents)});
const row = (action, left, right, rightTo = (action === 'keepOnRight' ? left.title + ' (MP3 320).mp3' : right?.file || left?.file)) => ({key: (left || right).title, action, left, right, rightTo});
const plan = (items, options = {}) => ({id: 'reviewed', items, deletes: [], ...options});
const runButton = page => page.getByRole('button', {name: 'Run sync'});
const usbButton = page => page.getByRole('button', {name: 'Choose USB folder'});

module.exports = ({scenario, tab, value, assert}) => {
  scenario('SYNC Drive expiry, connection, stop and disconnect are reflected in the UI', {
    init: () => {
      window.open = url => { window.testDrivePopup = url; return {closed: true}; };
    },
  }, async page => {
    let connected = false;
    let expired = true;
    let rejectStop = true;
    let status = {state: 'idle'};
    await page.route('**/api/sync/targets', route => route.fulfill({json: {
      driveConfigured: true, driveConnected: connected, driveExpired: expired,
    }}));
    await page.route('**/api/sync/status', route => route.fulfill({json: status}));
    await page.route('**/api/sync/plan', async route => {
      assert.equal(route.request().postDataJSON().target, 'drive');
      await route.fulfill({json: plan([row('toRight', file('Cloud track', 'bytes'))])});
    });
    await page.route('**/api/sync/run', async route => {
      assert.deepEqual(route.request().postDataJSON(), {
        target: 'drive', options: {mode: 'merge', policy: 'quality', delete: false, manual: {}},
        available: true, approve: false, planId: 'reviewed',
      });
      status = {state: 'running', id: 'cloud-run', target: 'drive', completed: 1, total: 2};
      await route.fulfill({json: {status}});
    });
    await page.route('**/api/sync/stop?**', async route => {
      assert.equal(new URL(route.request().url()).searchParams.get('run'), 'cloud-run');
      assert.equal(route.request().method(), 'POST');
      if (rejectStop) return route.fulfill({status: 409, json: {code: 'sync_running'}});
      status = {...status, state: 'stopped', code: 'drive_expired'};
      await route.fulfill({json: status});
    });
    await page.route('**/api/google/logout', async route => {
      assert.equal(route.request().method(), 'POST');
      connected = false;
      expired = true;
      await route.fulfill({json: {ok: true}});
    });

    await tab(page, 'sync');
    const target = page.getByRole('button', {name: 'Google Drive', exact: true});
    const connect = page.getByRole('button', {name: 'Connect Google'});
    const disconnect = page.getByRole('button', {name: 'Disconnect Google'});
    await target.click();
    await page.getByText(/session expired/i).waitFor();
    await connect.waitFor();
    connected = true;
    expired = false;
    await connect.click();
    assert.equal(await page.evaluate(() => window.testDrivePopup), '/api/google/login');
    await disconnect.waitFor();
    await page.getByText('Cloud track', {exact: true}).waitFor();
    await runButton(page).click();
    await page.getByText('1/2 · Syncing', {exact: true}).waitFor();
    assert.ok(await runButton(page).isDisabled());
    assert.equal(await target.getAttribute('aria-pressed'), 'true');

    const stop = page.getByRole('button', {name: 'Stop', exact: true});
    await stop.click();
    await page.getByRole('alert').getByText(/another sync is running/i).waitFor();
    rejectStop = false;
    await stop.click();
    await page.getByRole('alert').getByText(/^1\/2.*session expired/i).waitFor();
    await stop.waitFor({state: 'hidden'});
    assert.ok(await runButton(page).isEnabled());
    await disconnect.waitFor();
    await disconnect.click();
    await connect.waitFor();
  });

  scenario('SYNC USB reviews destructive plans and runs copies before either deletion', {init: usbPicker}, async page => {
    await seedUSB(page, {'shared.mp3': 'old', 'extra.mp3': 'remove-me', '.hidden.mp3': 'skip', 'readme.txt': 'skip', 'empty.mp3': ''});
    const incoming = 'new audio';
    const operations = [];
    let runCount = 0;
    await page.route('**/api/sync/plan', async route => {
      const {right, options} = route.request().postDataJSON();
      if (runCount) return route.fulfill({json: plan([])}); // Compared again after the run.
      assert.deepEqual(right.map(item => item.file).sort(), ['extra.mp3', 'shared.mp3']);
      assert.match(right[0].digest, /^[0-9a-f]{64}$/);
      const shared = right.find(item => item.file === 'shared.mp3');
      const extra = right.find(item => item.file === 'extra.mp3');
      await route.fulfill({json: plan([
        row('deleteRight', undefined, extra),
        row('deleteLeft', file('Old local', 'trash')),
        row('toLeft', undefined, {...shared, title: 'Backup copy'}),
        row('toRight', file('Replacement', incoming), shared),
      ], {deletes: ['extra', 'Old local', 'third', 'fourth', 'fifth', 'sixth'], wipes: true,
        blocked: options.delete ? '' : 'sync_empty_delete'})});
    });
    await page.route('**/api/sync/run', async route => {
      runCount++;
      assert.equal(route.request().postDataJSON().approve, true);
      await route.fulfill({json: {status: {id: 'usb-run'}, client: 'fixture'}});
    });
    await page.route('**/api/sync/file?**', async route => {
      const request = route.request();
      assert.equal(request.headers()['x-ytu-sync'], 'fixture');
      operations.push(request.method());
      if (request.method() === 'GET') return route.fulfill({body: incoming});
      if (request.method() === 'PUT') assert.equal(request.postDataBuffer().toString(), 'old');
      await route.fulfill({json: {ok: true}});
    });
    await page.route('**/api/sync/progress?**', route => route.fulfill({json: {}}));
    await page.route('**/api/sync/finish?**', async route => {
      assert.deepEqual(route.request().postDataJSON(), {completed: 4, failed: [], state: 'done'});
      await route.fulfill({json: {}});
    });

    await tab(page, 'sync');
    await usbButton(page).click();
    await page.getByRole('alert').getByText(/one side is empty/i).waitFor();
    assert.ok(await runButton(page).isDisabled());
    assert.equal(await page.getByRole('checkbox', {name: 'Remove extra tracks'}).isVisible(), false);
    await page.getByRole('button', {name: 'To USB'}).click();
    await page.getByRole('checkbox', {name: 'Remove extra tracks'}).check();
    await runButton(page).click();
    const question = page.getByText('Delete 6 tracks, including extra, Old local, third?', {exact: true});
    await question.waitFor();
    await page.getByText(/One side will have no tracks left/).waitFor();
    await page.getByRole('button', {name: 'Back', exact: true}).click();
    await question.waitFor({state: 'detached'});
    assert.equal(runCount, 0);
    await runButton(page).click();
    await page.getByRole('button', {name: 'Delete and sync'}).click();
    await page.getByText('Processed 4/4', {exact: true}).waitFor();
    assert.deepEqual(operations, ['PUT', 'GET', 'DELETE']);
    assert.equal(await readUSB(page, 'shared.mp3'), incoming);
    assert.equal(await readUSB(page, 'extra.mp3'), null);
  });

  scenario('SYNC USB preserves previous bytes and skips deletions after a short write', {init: usbPicker}, async page => {
    await seedUSB(page, {'shared.mp3': 'preserve', 'extra.mp3': 'keep'});
    let deleted = false;
    await page.route('**/api/sync/plan', async route => {
      const {right} = route.request().postDataJSON();
      await route.fulfill({json: plan([
        row('toRight', file('Replacement', 'complete bytes'), right.find(item => item.file === 'shared.mp3')),
        row('deleteLeft', file('Extra local', 'do not delete')),
        row('deleteRight', undefined, right.find(item => item.file === 'extra.mp3')),
      ], {deletes: ['Extra local', 'extra']})});
    });
    await page.route('**/api/sync/run', route => route.fulfill({json: {status: {id: 'usb-run'}, client: 'fixture'}}));
    await page.route('**/api/sync/file?**', async route => {
      if (route.request().method() === 'DELETE') deleted = true;
      await route.fulfill({body: 'short'});
    });
    await page.route('**/api/sync/progress?**', route => route.fulfill({json: {}}));
    await page.route('**/api/sync/finish?**', async route => {
      assert.deepEqual(route.request().postDataJSON(), {completed: 1, failed: ['Replacement'], state: 'done'});
      await route.fulfill({json: {}});
    });
    await tab(page, 'sync');
    await usbButton(page).click();
    await runButton(page).click();
    await page.getByRole('button', {name: 'Delete and sync'}).click();
    await page.getByRole('alert').getByText('Processed 1/3 · Failed 1', {exact:true}).waitFor();
    assert.equal(await readUSB(page, 'shared.mp3'), 'preserve');
    assert.equal(await readUSB(page, 'extra.mp3'), 'keep');
    assert.equal(deleted, false);
  });
  scenario('SYNC USB requires review when the plan changes and keeps both versions on retry', {init: usbPicker}, async page => {
    await seedUSB(page, {'shared.mp3': 'USB original'});
    let attempts = 0;
    await page.route('**/api/sync/plan', route => route.fulfill({
      json: plan([row('toRight', file('Original plan', 'NAS original'))]),
    }));
    await page.route('**/api/sync/run', async route => {
      attempts++;
      const offered = route.request().postDataJSON();
      if (attempts === 1) {
        assert.equal(offered.planId, 'reviewed');
        const changed = row('keepOnRight', {...file('shared', 'NAS original'), quality: '320'}, offered.right[0]);
        return route.fulfill({status: 409, json: {
          code: 'sync_plan_changed', plan: plan([changed], {id: 'revised'}),
        }});
      }
      assert.equal(offered.planId, 'revised');
      await route.fulfill({json: {status: {id: 'usb-retry'}, client: 'fixture'}});
    });
    await page.route('**/api/sync/file?**', route => route.fulfill({body: 'NAS original'}));
    await page.route('**/api/sync/progress?**', route => route.fulfill({json: {}}));
    await page.route('**/api/sync/finish?**', route => route.fulfill({json: {}}));

    await tab(page, 'sync');
    await usbButton(page).click();
    await runButton(page).click();
    await page.getByRole('alert').getByText(/review the new plan/i).waitFor();
    await page.getByText('Keep both on USB', {exact: true}).waitFor();
    assert.equal(attempts, 1);
    await runButton(page).click();
    await page.getByText('Processed 1/1', {exact: true}).waitFor();
    assert.equal(await readUSB(page, 'shared.mp3'), 'USB original');
    assert.equal(await readUSB(page, 'shared (MP3 320).mp3'), 'NAS original');
  });

  scenario('SYNC USB stops when a source is removed after review', {init: usbPicker}, async page => {
    await seedUSB(page, {'missing.mp3': 'temporary', 'extra.mp3': 'retain'});
    await page.route('**/api/sync/plan', async route => {
      const {right} = route.request().postDataJSON();
      if (!right.some(item => item.file === 'missing.mp3')) return route.fulfill({json: plan([])});
      await route.fulfill({json: plan([
        row('toLeft', undefined, right.find(item => item.file === 'missing.mp3')),
        row('deleteRight', undefined, right.find(item => item.file === 'extra.mp3')),
      ], {deletes: ['extra']})});
    });
    await page.route('**/api/sync/run', route => route.fulfill({json: {status: {id: 'usb-detached'}, client: 'fixture'}}));
    await page.route('**/api/sync/progress?**', route => route.fulfill({json: {}}));
    const finished = page.waitForRequest('**/api/sync/finish?**');
    await page.route('**/api/sync/finish?**', route => route.fulfill({json: {}}));

    await tab(page, 'sync');
    await usbButton(page).click();
    await runButton(page).waitFor();
    await page.evaluate(async () => {
      const root = await navigator.storage.getDirectory();
      const usb = await root.getDirectoryHandle('test-usb');
      await usb.removeEntry('missing.mp3');
    });
    await runButton(page).click();
    await page.getByRole('button', {name: 'Delete and sync'}).click();
    await page.getByRole('alert').getByText(/reconnect the drive/i).waitFor();
    assert.deepEqual((await finished).postDataJSON(), {completed: 1, failed: ['missing'], state: 'stopped'});
    assert.equal(await readUSB(page, 'extra.mp3'), 'retain');
  });

  scenario('SYNC USB runs by itself when chosen and can be released', {init: usbPicker}, async page => {
    await seedUSB(page, {'old.mp3': 'old'});
    let runs = 0;
    await page.route('**/api/sync/plan', route => route.fulfill({json: plan(runs ? [] : [row('toRight', file('Auto track', 'auto'))])}));
    await page.route('**/api/sync/run', route => { runs++; return route.fulfill({json: {status: {id: 'auto'}, client: 'fixture'}}); });
    await page.route('**/api/sync/file?**', route => route.fulfill({body: 'auto'}));
    await page.route('**/api/sync/progress?**', route => route.fulfill({json: {}}));
    await page.route('**/api/sync/finish?**', route => route.fulfill({json: {}}));
    await tab(page, 'sync');
    await usbButton(page).click();
    const automatic = page.getByRole('checkbox', {name: 'Sync when plugged in'});
    await automatic.check();
    assert.equal(await page.evaluate(() => localStorage.getItem('ytu.sync-auto')), 'usb');
    await page.evaluate(async () => (await navigator.storage.getDirectory()).removeEntry('test-usb', {recursive: true}));
    await page.getByText('USB is unavailable', {exact: true}).waitFor({timeout: 6000});
    assert.equal(runs, 0);
    await seedUSB(page, {'old.mp3': 'old'});
    await page.getByText('Processed 1/1', {exact: true}).waitFor({timeout: 6000});
    assert.equal(await readUSB(page, 'Auto track.mp3'), 'auto');
    assert.equal(runs, 1);
    assert.ok(await automatic.isChecked());
    await automatic.uncheck();
    assert.equal(await page.evaluate(() => localStorage.getItem('ytu.sync-auto')), '');
    await page.getByRole('button', {name: 'Release USB'}).click();
    await page.getByText('USB released').waitFor();
    await usbButton(page).waitFor();
  });

  scenario('SYNC Drive setup copies the redirect address and notices a configured server', {
    init: () => Object.defineProperty(navigator, 'clipboard', {value: {writeText: async text => { window.copied = text; }}}),
  }, async page => {
    await tab(page, 'sync');
    await page.getByRole('button', {name: 'Google Drive', exact: true}).click();
    const connect = page.getByRole('button', {name: 'Connect Google Drive'});
    await connect.click();
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('button', {name: 'Copy', exact: true}).click();
    await dialog.getByText('Copied').waitFor();
    assert.match(await page.evaluate(() => window.copied), /^http.*\/api\/google\/callback$/);
    await dialog.getByRole('button', {name: 'Check again'}).click();
    assert.ok(await dialog.isVisible());
    await page.route('**/api/sync/targets', route => route.fulfill({json: {driveConfigured: true, driveConnected: false}}));
    await dialog.getByRole('button', {name: 'Check again'}).click();
    await dialog.waitFor({state: 'detached'});
    await connect.waitFor();
  });
};
