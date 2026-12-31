'use strict';

(() => {
  const dialog = document.getElementById('song-dialog');
  const title = document.getElementById('song-dialog-title');
  const artist = document.getElementById('song-dialog-artist');
  const body = document.getElementById('song-dialog-content');
  const words = (vi, en) => document.documentElement.lang === 'vi' ? vi : en;
  const locationFor = track => '/api/songs/' + encodeURIComponent(track.id);
  let request;
  let ratio = '1:1';
  try { ratio = localStorage.getItem('ytu.cover-ratio') || ratio; } catch {}

  function element(tag, text, className) {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    if (className) node.className = className;
    return node;
  }

  function action(text, invoke, className = 'gh', glyph) {
    const button = element('button', '', className);
    button.type = 'button';
    if (glyph) button.append(uiIcon(glyph, 16));
    button.append(text);
    button.addEventListener('click', invoke);
    return button;
  }

  function tick(name, checked) {
    const input = document.createElement('input');
    const box = uiTick(input);
    input.checked = checked;
    input.setAttribute('aria-label', name);
    return [input, box];
  }

  function footer(...items) {
    const row = element('div', '', 'ft');
    row.append(...items);
    return row;
  }
  const spacer = () => element('span', '', 'sp');

  function field(label, input) {
    const node = element('label', label, 'fld');
    const box = element('span', '', 'fi');
    box.append(input);
    node.append(box);
    return node;
  }

  function note(text, error = false) {
    const item = element('p', text, error ? 'bad-t' : 'mu');
    item.setAttribute('role', error ? 'alert' : 'status');
    return item;
  }

  function chooseRatio() {
    const group = element('div', '', 'rat');
    const problem = note(words('Nhập số nguyên từ 1 đến 100.', 'Enter whole numbers from 1 to 100.'), true);
    problem.hidden = true;
    const [initialWidth, initialHeight] = ratio.split(':');
    const sizes = ['1:1', '4:3', '16:9', 'custom'];
    let current = sizes.includes(ratio) ? ratio : 'custom';
    const width = document.createElement('input');
    const height = document.createElement('input');
    [width, height].forEach((input, index) => {
      input.type = 'number';
      input.min = 1;
      input.max = 100;
      input.required = true;
      input.setAttribute('aria-label', index ? words('Chiều cao', 'Height') : words('Chiều rộng', 'Width'));
    });
    width.value = initialWidth;
    height.value = initialHeight;
    const custom = element('span', '', 'wh');
    custom.append(width, element('span', ':'), height);
    const buttons = uiSegment(words('Tỉ lệ ảnh', 'Crop ratio'), sizes.map(size => [size, size === 'custom' ? words('Tự nhập', 'Custom') : size]), current, size => {
      current = size;
      show();
    });
    [width, height].forEach(input => input.addEventListener('input', show));
    function show() {
      custom.hidden = current !== 'custom';
      problem.hidden = true;
      const parts = current === 'custom' ? [width.value, height.value] : current.split(':');
      if (current !== 'custom' || valid()) group.parentElement?.style.setProperty('--r', parts.join(' / '));
    }
    const valid = () => width.checkValidity() && height.checkValidity();
    group.append(element('span', words('Cắt ảnh', 'Crop ratio')), buttons, custom, problem);
    custom.hidden = current !== 'custom';
    return {
      group,
      show,
      get() {
        if (current === 'custom' && !valid()) {
          problem.hidden = false;
          (width.checkValidity() ? height : width).focus();
          return '';
        }
        ratio = current === 'custom' ? width.value + ':' + height.value : current;
        try { localStorage.setItem('ytu.cover-ratio', ratio); } catch {}
        return ratio;
      },
    };
  }

  async function call(url, options = {}) {
    const response = await fetch(url, options);
    if (!response.ok) throw Error((await response.json().catch(() => ({}))).code || 'request_failed');
    if (response.status === 204) return null;
    return response.json();
  }

  const json = (method, body) => ({ method, body: JSON.stringify(body), headers: { 'Content-Type': 'application/json' } });
  const changed = () => document.dispatchEvent(new Event('ytu:songs-changed'));
  const jobQueued = () => {
    document.dispatchEvent(new Event('ytu:jobs-changed'));
    showToast(t('link.queued'));
  };

  function launch() {
    if (!dialog.open) dialog.showModal();
  }

  // Recoverable for 30 days, so it runs at once and offers Undo.
  async function removeTrack(track, button) {
    button.disabled = true;
    try {
      await call(locationFor(track), { method: 'DELETE' });
      dialog.close();
      document.dispatchEvent(new CustomEvent('ytu:song-removed', { detail: track.id }));
      changed();
      const undo = { id: 'notice-undo', action: words('Hoàn tác', 'Undo'), invoke: async toast => {
        try { await call(locationFor(track) + '/restore', { method: 'POST' }); changed(); toast.remove(); }
        catch { showToast(t('design.save_error'), 'error', undo); }
      } };
      showToast(words('Đã xóa ', 'Removed ') + track.title, 'success', { ...undo, detail: words('Còn trong thư mục .trash 30 ngày', 'Kept in .trash for 30 days') });
    } catch { showToast(t('design.save_error'), 'error'); button.disabled = false; }
  }

  // One click: the server uses the song's own link, or finds the song by name.
  async function refresh(track, button) {
    button.disabled = true;
    button.setAttribute('aria-busy', 'true');
    try {
      const { match } = await call(locationFor(track) + '/redownload', json('POST', { same: true }));
      document.dispatchEvent(new Event('ytu:jobs-changed'));
      showToast(words('Đang tải lại ', 'Downloading again: ') + track.title, 'success', { detail: match ? words('Theo video: ', 'From video: ') + match : '' });
    } catch ({ message: code }) {
      if (code === 'song_not_found') open(track, 'version', words('Không thấy video nào khớp chắc với bài này. Dán link YouTube để tải lại.', 'No video clearly matches this track. Paste its YouTube link.'));
      else showToast(code === 'duplicate' ? words('Bài này đang được tải rồi', 'This track is already downloading') : downloadMessage({ code }), 'error', { detail: track.title });
    } finally {
      button.disabled = false;
      button.removeAttribute('aria-busy');
    }
  }

  function covers(track) {
    const query = document.createElement('input');
    query.type = 'text';
    query.value = track.title;
    query.setAttribute('aria-label', words('Từ khóa tìm ảnh bìa', 'Cover search'));
    const file = document.createElement('input');
    file.type = 'file';
    file.accept = 'image/jpeg,image/png,image/webp';
    file.setAttribute('aria-label', words('Chọn ảnh từ máy', 'Choose a local image'));
    const options = element('div', '', 'gal');
    const cropping = chooseRatio();
    let selected;
    let original = false;
    let localURL;

    function say(title, detail, error = true) {
      const box = element('div', '', 'emp');
      box.setAttribute('role', error ? 'alert' : 'status');
      box.append(element('h2', title), element('p', detail));
      options.replaceChildren(box);
    }

    function cover(url, name, pick, pressed) {
      const button = action('', () => {
        pick();
        options.querySelectorAll('button').forEach(item => item.setAttribute('aria-pressed', String(item === button)));
        use.disabled = false;
      }, '');
      button.setAttribute('aria-label', name);
      button.setAttribute('aria-pressed', String(pressed));
      const image = element('img');
      image.src = url;
      image.alt = '';
      button.append(image);
      return button;
    }

    const use = action(words('Dùng ảnh này', 'Apply cover'), async () => {
      const size = cropping.get();
      if (!size) return;
      use.disabled = true;
      try {
        let body = json('PUT', { url: selected || '', ratio: size }); // Without a link the server crops the current cover again.
        if (file.files[0]) {
          const form = new FormData();
          form.set('ratio', size);
          form.set('image', file.files[0]);
          body = { method: 'PUT', body: form };
        }
        await call(locationFor(track) + '/cover', body);
        changed();
        dialog.close();
        showToast(words('Đã đổi ảnh bìa', 'Cover updated'), 'success', { detail: track.title });
      } catch {
        say(words('Không lưu được ảnh', 'Cover could not be saved'), words('Chọn ảnh JPG, PNG hoặc WebP, nặng tối đa 10 MB.', 'Use JPG, PNG or WebP up to 10 MB.'));
      } finally { use.disabled = false; }
    }, 'go', 'check');
    use.disabled = true;

    async function find() {
      request?.abort();
      request = new AbortController();
      const { signal } = request;
      search.disabled = true;
      options.setAttribute('aria-busy', 'true');
      options.replaceChildren(...Array.from({ length: 4 }, () => element('div', '', 'sk')));
      try {
        const data = await call(locationFor(track) + '/covers?' + new URLSearchParams({ q: query.value }), { signal });
        if (signal.aborted) return;
        original = data.original;
        selected = undefined;
        file.value = '';
        const candidates = data.candidates || [];
        if (candidates.length) {
          options.replaceChildren(...candidates.map((candidate, index) =>
            cover(candidate.url, candidate.title || candidate.source || words('Ảnh bìa ', 'Cover ') + (index + 1), () => { selected = candidate.url; file.value = ''; }, false)));
        } else say(words('Không thấy ảnh nào', 'No covers found'), words('Bớt chữ trong tên, thêm tên ca sĩ, hoặc chọn ảnh từ máy.', 'Shorten the title, add the artist, or choose an image.'), false);
        use.disabled = !original;
      } catch {
        if (signal.aborted) return;
        say(words('Chưa tìm được ảnh', 'Couldn’t find covers'), words('Nguồn ảnh không phản hồi. Bấm tìm lại sau ít phút.', 'The image source did not respond. Try again.'));
      } finally {
        search.disabled = false;
        options.removeAttribute('aria-busy');
      }
    }
    const search = action(words('Tìm ảnh', 'Find cover'), find, 'gh', 'search');
    query.addEventListener('keydown', event => { if (event.key === 'Enter') find(); });
    file.addEventListener('change', () => {
      const picked = file.files[0];
      if (!picked) return;
      request?.abort();
      selected = undefined;
      if (picked.size > 10 * 1024 * 1024 || !['image/jpeg','image/png','image/webp'].includes(picked.type)) {
        file.value = '';
        say(words('Không dùng được file này', 'This file can’t be used'), words('Chọn ảnh JPG, PNG hoặc WebP, nặng tối đa 10 MB.', 'Choose a JPG, PNG or WebP up to 10 MB.'));
        use.disabled = !original;
        return;
      }
      if (localURL) URL.revokeObjectURL(localURL);
      localURL = URL.createObjectURL(picked);
      options.replaceChildren(cover(localURL, picked.name, () => {}, true));
      use.disabled = false;
    });
    const line = element('div', '', 'fi');
    line.append(query, search);
    const upload = element('label', '', 'gh file');
    upload.append(uiIcon('upload', 16), words('Chọn từ máy', 'Choose file'), file);
    body.append(line, cropping.group, options, footer(upload, spacer(), use));
    cropping.show();
    find();
  }

  function versions(track, problem) {
    const current = track.current || { type: track.format, quality: '' };
    const labels = Object.fromEntries(FORMAT_OPTIONS.map(item => [item.format + item.quality, t(item.i18n).split(' · ')[1]]));
    const version = (type, quality) => type.toUpperCase() + ' ' + (type === 'mp3' ? quality.replace(/k$/, '') : labels[type + quality] || quality);
    const rates = { mp4: { best: 4500, '1080p': 2600, '720p': 1500 }, webm: { best: 4000, '1080p': 2300, '720p': 1300 } };
    let type = current.type in rates || current.type === 'mp3' ? current.type : 'mp3';
    let quality = FORMAT_OPTIONS.some(item => item.format === type && item.quality === current.quality) ? current.quality : FORMAT_OPTIONS.find(item => item.format === type).quality;
    const source = document.createElement('input');
    source.type = 'url';
    source.value = track.sourceUrl || '';
    const [keep, keepBox] = tick(words('Giữ lại bản cũ', 'Keep the old version'), false);
    const keepRow = element('label', '', 'opt');
    keepRow.append(keepBox, words('Giữ lại bản cũ', 'Keep the old version'));
    const compare = element('div', '', 'cmp');
    const pickers = element('div', '', 'fqs');
    const hint = note('');
    const run = action(words('Tải lại', 'Redownload'), async () => {
      if (!downloadURL(source.value)) {
        say(words('Dán link YouTube của bài này trước.', 'Add the YouTube link for this track first.'), true);
        source.focus();
        return;
      }
      run.disabled = true;
      try {
        await call(locationFor(track) + '/redownload', json('POST', { url: source.value, format: type, quality, keepOld: keep.checked }));
        dialog.close();
        jobQueued();
      } catch {
        update();
        say(words('Không xếp được lượt tải lại. Bản cũ vẫn còn.', 'Could not queue the replacement. The old version is still available.'), true);
      }
    }, 'go', 'download');

    function say(text, bad) {
      hint.textContent = text;
      hint.className = bad ? 'warn' : 'mu';
      hint.setAttribute('role', bad ? 'alert' : 'status');
    }
    function side(title, name, size) {
      const box = element('div');
      box.append(element('span', title), element('b', name), element('span', size));
      return box;
    }
    function update() {
      const kbps = type === 'mp3' ? parseInt(quality, 10) : rates[type][quality];
      const oldKbps = current.kbps || parseInt(current.quality, 10) || 0;
      const same = type === current.type && quality === current.quality && source.value === (track.sourceUrl || '');
      const size = (track.seconds || 0) * kbps * 125;
      compare.replaceChildren(side(words('Đang có', 'Current'), version(current.type || '', current.quality || ''), track.fileMissing ? words('mất file', 'file missing') : formatBytes(current.bytes)),
        uiIcon('right', 16), side(words('Bản mới', 'New'), version(type, quality), size ? words('khoảng ', 'about ') + formatBytes(size) : ''));
      run.disabled = same && !track.fileMissing;
      if (run.disabled) say(words('Đang có đúng bản này rồi, chọn mức khác để tải.', 'You already have this version. Choose another one.'), true);
      else if (type === current.type && kbps < oldKbps) say(words('Bản mới kém hơn bản đang có.', 'Lower quality than the current version.'), true);
      else if (type !== 'mp3') say(words('Video tải kèm cả hình nên nặng hơn nhiều.', 'Video files include the picture, so they are much larger.'));
      else say(words('Chất lượng thật phụ thuộc bản gốc trên YouTube. Chọn số cao hơn bản gốc thì file nặng hơn chứ không hay hơn.', 'Real quality depends on the YouTube original. A higher number makes the file larger, not better.'));
    }
    function picks() {
      pickers.replaceChildren(
        uiSegment(words('Định dạng', 'Format'), ['mp3', 'mp4', 'webm'].map(item => [item, item.toUpperCase()]), type, value => {
          type = value;
          quality = FORMAT_OPTIONS.find(item => item.format === type).quality;
          picks();
          pickers.querySelector('[aria-pressed=true]').focus();
        }),
        uiSegment(words('Chất lượng', 'Quality'), FORMAT_OPTIONS.filter(item => item.format === type).map(item => [item.quality, labels[type + item.quality]]), quality, value => {
          quality = value;
          update();
        }));
      pickers.querySelector('[value=mp3]').disabled = !converterAvailable;
      update();
    }
    source.addEventListener('input', update);
    picks();
    if (problem) say(problem, true);
    body.append(compare, pickers, field(words('Link nguồn', 'Source link'), source), hint, footer(keepRow, spacer(), run));
  }

  function open(track, mode, problem) {
    if (!track?.id) return;
    request?.abort();
    title.textContent = track.title;
    artist.textContent = track.artist || '';
    dialog.classList.remove('bulk-cover-dialog');
    dialog.querySelector('.dh img')?.remove();
    if (track.coverUrl) {
      const thumbnail = element('img');
      thumbnail.src = track.coverUrl;
      thumbnail.alt = '';
      thumbnail.addEventListener('error', () => thumbnail.remove(), { once: true });
      dialog.querySelector('.dh').prepend(thumbnail);
    }
    body.replaceChildren(uiSegment(words('Việc cần làm', 'Task'), [
      ['cover', words('Ảnh bìa', 'Cover art'), 'cover'], ['version', words('Tải lại bản khác', 'Redownload'), 'refresh'],
    ], mode, next => {
      open(track, next);
      body.querySelector('[aria-pressed=true]').focus();
    }));
    if (mode === 'cover') covers(track);
    else versions(track, problem);
    const queue = action(words('Thêm vào hàng chờ', 'Add to queue'), () => {
      dialog.close();
      document.dispatchEvent(new CustomEvent('ytu:queue', { detail: track }));
    }, 'gh sm', 'add');
    const remove = action(words('Xóa khỏi thư viện', 'Remove track'), () => removeTrack(track, remove), 'gh sm del', 'trash');
    const actions = footer(queue, spacer(), remove);
    actions.classList.add('fin');
    body.append(actions);
    launch();
  }

  function bulk(tracks) {
    if (!tracks.length) return;
    request?.abort();
    title.textContent = words('Tải ảnh bìa', 'Cover art');
    artist.textContent = '';
    dialog.classList.add('bulk-cover-dialog');
    dialog.querySelector('.dh img')?.remove();
    body.replaceChildren();
    const cropping = chooseRatio();
    const entries = element('div', '', 'bk');
    const status = element('span', '', 'mu');
    status.setAttribute('role', 'status');
    const [overall, overallBox] = tick(words('Chọn tất cả', 'Select all'), true);
    const count = element('span', '', 'mu bulk-selection-count');
    let running = false;
    let failure = '';

    const selected = tracks.map(track => {
      const row = element('div', '', 'br');
      const [choice, box] = tick(track.title, true);
      const preview = element('div', '', 'nw');
      const old = element('span', '', 'art old');
      old.append(uiIcon('disc', 20));
      const previous = element('img');
      previous.src = track.coverUrl || '/api/artwork?' + new URLSearchParams({ file: track.file });
      previous.alt = '';
      previous.addEventListener('error', () => previous.remove(), { once: true });
      old.append(previous);
      const name = element('div');
      name.append(element('b', track.title));
      if (track.artist) name.append(element('span', track.artist, 'mu'));
      const identity = element('label');
      identity.append(box, old, name);
      const next = action('', () => {
        if (!state.results.length) { open(track, 'cover'); return; }
        state.index = (state.index + 1) % state.results.length;
        display(state);
      }, 'ib');
      const state = { track, choice, preview, next, index: 0, results: [], searched: false, waiting: false };
      row.append(identity, uiIcon('right', 16), preview, next);
      entries.append(row);
      display(state);
      choice.addEventListener('change', render);
      return state;
    });

    function display(item) {
      const missing = item.searched && !item.results.length;
      item.next.disabled = item.waiting || !item.searched || item.results.length === 1;
      item.next.setAttribute('aria-label', (missing ? words('Tìm tay ảnh cho ', 'Search manually for ') : words('Ảnh khác cho ', 'Next cover for ')) + item.track.title);
      item.next.replaceChildren(uiIcon(missing ? 'search' : 'refresh', missing ? 16 : 18));
      if (item.waiting) item.preview.replaceChildren(element('div', '', 'sk'));
      else if (!item.results.length) item.preview.replaceChildren(element('span', missing ? words('Không thấy', 'No cover') : words('Chưa tìm', 'Not searched'), missing ? 'no bad-t' : 'no'));
      else {
        const image = element('img');
        image.src = item.results[item.index].url;
        image.alt = words('Ảnh mới của ', 'New cover for ') + item.track.title;
        item.preview.replaceChildren(image);
      }
    }

    const chosen = () => selected.filter(item => item.choice.checked);
    function render() {
      const picked = chosen();
      const ready = picked.filter(item => item.results.length);
      const left = picked.filter(item => !item.searched);
      const missing = picked.length - ready.length - left.length;
      overall.checked = picked.length === selected.length;
      overall.indeterminate = picked.length > 0 && picked.length < selected.length;
      count.textContent = words('Đã chọn ', 'Selected ') + picked.length + ' / ' + selected.length + words(' bài', ' tracks');
      stop.hidden = !running;
      find.hidden = running || !left.length;
      find.className = ready.length ? 'gh' : 'go';
      find.lastChild.textContent = words('Tìm ' + left.length + (ready.length ? ' ảnh còn lại' : ' ảnh'), 'Find ' + left.length + (ready.length ? ' more covers' : ' covers'));
      apply.hidden = running || !ready.length;
      apply.lastChild.textContent = words('Dùng ' + ready.length + ' ảnh', 'Apply ' + ready.length + (ready.length === 1 ? ' cover' : ' covers'));
      status.textContent = failure || (running ? words('Đang tìm, còn ' + left.length + ' bài', 'Searching, ' + left.length + ' left')
        : !picked.length ? words('Chọn ít nhất một bài', 'Select at least one track')
          : missing ? words(missing + ' bài không thấy ảnh, giữ ảnh cũ', missing + ' without a match keep the old cover')
            : ready.length ? words('Ảnh cũ sẽ bị thay', 'Old covers will be replaced') : '');
      status.className = failure ? 'warn' : 'mu';
      failure = '';
    }

    const stop = action(words('Dừng', 'Stop'), () => request?.abort());
    const find = action('…', async () => {
      request?.abort();
      const current = request = new AbortController();
      const { signal } = current;
      running = true;
      let unreachable = 0;
      for (const item of chosen().filter(item => !item.searched)) {
        if (signal.aborted) break;
        item.waiting = true;
        display(item);
        render();
        try {
          item.results = (await call(locationFor(item.track) + '/covers', { signal })).candidates || [];
          item.index = 0;
          item.searched = true;
        } catch { if (!signal.aborted) unreachable++; }
        item.waiting = false;
        display(item);
      }
      running = false;
      if (unreachable) failure = words(unreachable + ' bài chưa tìm được, nguồn ảnh không phản hồi.', unreachable + ' searches failed. The image source did not respond.');
      render();
    }, 'go', 'search');
    const apply = action('…', async () => {
      const size = cropping.get();
      if (!size) return;
      apply.disabled = true;
      let failed = 0;
      for (const item of chosen().filter(item => item.results.length)) {
        try { await call(locationFor(item.track) + '/cover', json('PUT', { url: item.results[item.index].url, ratio: size })); }
        catch { failed++; }
      }
      apply.disabled = false;
      changed();
      if (failed) failure = words(failed + ' bài không lưu được ảnh.', failed + (failed === 1 ? ' cover' : ' covers') + ' could not be saved.');
      else dialog.close();
      render();
    }, 'go', 'check');

    overall.addEventListener('change', () => {
      selected.forEach(item => { item.choice.checked = overall.checked; });
      render();
    });
    const all = element('div', '', 'ball');
    const pickAll = element('label');
    pickAll.append(overallBox, words('Chọn tất cả', 'Select all'));
    all.append(pickAll, count);
    const actions = footer(status, spacer(), stop, find, apply);
    actions.classList.add('fin');
    body.append(cropping.group, all, entries, actions);
    cropping.show();
    render();
    launch();
  }

  const arrangeError = code => ({
    sync_running: words('Đang đồng bộ. Đợi xong rồi làm lại.', 'A sync is running. Try again when it finishes.'),
    genre_exists: words('Đã có thư mục tên này.', 'That folder already exists.'),
    genre_used: words('Thể loại này còn bài nên chưa xóa được.', 'This genre still has tracks.'),
    genre_invalid: words('Tên không dùng được. Bỏ các ký tự / \\ : * ? " < > | và dấu chấm ở đầu, cuối.', 'That name cannot be a folder. Remove / \\ : * ? " < > | and dots at the start or end.'),
  }[code] || t('design.save_error'));

  // Suggests a genre folder for each track. Nothing moves before Apply.
  async function arrange() {
    request?.abort();
    title.textContent = words('Sắp xếp nhạc', 'Organize music');
    artist.textContent = '';
    dialog.classList.remove('bulk-cover-dialog');
    dialog.querySelector('.dh img')?.remove();
    const choices = new Map();
    let data, sortedToo = false, problem = '';

    async function load() {
      request?.abort();
      const { signal } = request = new AbortController();
      try { data = await call('/api/arrange', { signal }); }
      catch (error) { if (!signal.aborted) body.replaceChildren(note(arrangeError(error.message), true), footer(spacer(), action(words('Thử lại', 'Try again'), load, 'gh', 'refresh'))); return; }
      show('songs');
    }

    function show(page) {
      artist.textContent = '';
      const pages = uiSegment(words('Việc cần làm', 'Task'), [['songs', words('Xếp bài', 'Tracks'), 'folder'], ['genres', words('Thể loại', 'Genres'), 'disc']], page, next => {
        problem = '';
        show(next);
        body.querySelector('[aria-pressed=true]').focus();
      });
      body.replaceChildren(pages, ...(page === 'songs' ? songs() : genreList()));
    }

    // '' keeps a track where it is.
    const target = item => choices.has(item.id) ? choices.get(item.id) : item.folder ? '' : item.genre;
    const pending = () => data.items.filter(item => target(item) && target(item) !== item.folder);

    function songs() {
      const unsorted = data.items.filter(item => !item.folder);
      const shown = sortedToo ? data.items : unsorted;
      const reasons = {
        artist: words('Cùng ca sĩ đã xếp', 'Same artist as before'), tag: words('Theo thẻ trong file', 'From the file tag'),
        keyword: words('Theo tên bài', 'From the title'), unsure: words('Chưa chắc, nên xem lại', 'Not sure, please check'),
      };
      artist.textContent = words(unsorted.length + ' bài chưa xếp', unsorted.length + ' not sorted');
      const [input, box] = tick(words('Hiện cả bài đã xếp', 'Show sorted tracks'), sortedToo);
      input.addEventListener('change', () => { sortedToo = input.checked; show('songs'); body.querySelector('input').focus(); });
      const toggle = element('label', '', 'opt');
      toggle.append(box, words('Hiện cả bài đã xếp', 'Show sorted tracks'));
      const list = element('div', '', 'bk');
      list.append(...shown.map(item => {
        const row = element('div', '', 'br arr');
        const name = element('div');
        name.append(element('b', item.title), element('span', [item.artist, item.folder ? words('Đang ở ', 'In ') + item.folder : reasons[item.reason]].filter(Boolean).join(' · '), item.reason === 'unsure' ? 'bad-t' : 'mu'));
        const picker = element('span');
        uiSelect(picker, {
          label: words('Thư mục cho ', 'Folder for ') + item.title, value: target(item),
          options: [['', words('Để nguyên', 'Leave as is')], ...data.genres.filter(genre => genre !== item.folder).map(genre => [genre, genre])],
          change: genre => { choices.set(item.id, genre); problem = ''; update(); },
        });
        row.append(name, picker);
        return row;
      }));
      const status = element('span', '', 'mu');
      const run = action('…', apply, 'go', 'check');
      function update() {
        const count = pending().length;
        run.disabled = !count;
        run.lastChild.textContent = words('Xếp ' + count + ' bài', 'Move ' + count + (count === 1 ? ' track' : ' tracks'));
        status.textContent = problem;
        status.className = problem ? 'warn' : 'mu';
        status.setAttribute('role', problem ? 'alert' : 'status');
      }
      async function apply() {
        const items = pending().map(item => ({ id: item.id, folder: target(item) }));
        run.disabled = true;
        let result;
        try { result = await call('/api/arrange', json('POST', { items })); }
        catch (error) { problem = arrangeError(error.message); update(); return; }
        if (result.moved.length) changed();
        const names = result.failed.map(({ id }) => data.items.find(item => item.id === id).title);
        if (names.length) {
          problem = words('Chưa xếp được: ', 'Could not move: ') + names.join(', ');
          await load();
        } else dialog.close();
        if (result.moved.length) offerUndo(result.moved);
      }
      update();
      const actions = footer(status, spacer(), run);
      actions.classList.add('fin');
      return [toggle, shown.length ? list : note(words('Bài nào cũng có thư mục rồi.', 'Every track is in a folder.')), actions];
    }

    // Backwards, so a track finds its old name free again.
    function offerUndo(moved) {
      const undo = { id: 'notice-undo', action: words('Hoàn tác', 'Undo'), invoke: async toast => {
        try {
          const result = await call('/api/arrange', json('POST', { items: moved.toReversed() }));
          changed();
          if (result.failed.length) throw Error('move_failed');
          toast.remove();
          if (dialog.open) load();
        } catch (error) { showToast(arrangeError(error.message), 'error', undo); }
      } };
      showToast(words('Đã xếp ' + moved.length + ' bài', 'Moved ' + moved.length + (moved.length === 1 ? ' track' : ' tracks')), 'success', undo);
    }

    function genreList() {
      const status = note(problem, true);
      status.hidden = !problem;
      async function change(from, to) {
        to = to.normalize('NFC').trim();
        if (from === to) { show('genres'); return; }
        try {
          const result = await call('/api/genres', json('POST', { from, to }));
          document.dispatchEvent(new CustomEvent('ytu:genres', { detail: result.genres }));
          for (const [id, genre] of choices) {
            if (from && genre === from) {
              if (to) choices.set(id, to);
              else choices.delete(id);
            }
          }
          if (from) changed();
          problem = '';
          await load();
        } catch (error) { problem = arrangeError(error.message); }
        show('genres');
      }
      function editor(label, value, save, glyph, submit) {
        const form = element('form', '', 'fi');
        const input = element('input');
        input.type = 'text';
        input.value = value;
        input.maxLength = 60;
        input.required = true;
        input.placeholder = label;
        input.setAttribute('aria-label', label);
        const button = action(submit, () => {}, 'gh', glyph);
        button.type = 'submit';
        form.append(input, button);
        form.addEventListener('submit', event => { event.preventDefault(); save(input.value); });
        return form;
      }
      const list = element('div', '', 'bk');
      list.append(...data.genres.map(genre => {
        const row = element('div', '', 'br arr');
        const count = data.items.filter(item => item.genre === genre && item.folder).length;
        const name = element('div');
        name.append(element('b', genre), element('span', words(count + ' bài', count + (count === 1 ? ' track' : ' tracks')), 'mu'));
        row.append(name);
        if (genre === 'Khác') return row; // The server keeps it for tracks nothing else fits.
        const icon = (label, glyph, invoke) => {
          const button = action('', invoke, 'ib', glyph);
          button.setAttribute('aria-label', label);
          button.title = label;
          return button;
        };
        const rename = icon(words('Đổi tên ', 'Rename ') + genre, 'edit', () => {
          row.replaceChildren(editor(words('Tên mới của ', 'New name for ') + genre, genre, next => change(genre, next), 'check', words('Lưu', 'Save')));
          row.querySelector('input').select();
        });
        const remove = icon(words('Xóa ', 'Delete ') + genre, 'trash', () => change(genre, ''));
        remove.disabled = count > 0;
        row.append(rename, remove);
        return row;
      }));
      return [list, status, editor(words('Thể loại mới', 'New genre'), '', name => change('', name), 'add', words('Thêm', 'Add'))];
    }

    body.replaceChildren(note(words('Đang đọc thư viện…', 'Reading the library…')));
    launch();
    await load();
  }

  dialog.addEventListener('close', () => request?.abort());
  document.getElementById('song-close').addEventListener('click', () => dialog.close());
  window.songActions = { open, refresh, bulk, arrange };
})();
