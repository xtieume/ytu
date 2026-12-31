'use strict';

(() => {
  const mount = document.getElementById('redesign-sync');
  const text = (vi, en) => document.documentElement.lang === 'vi' ? vi : en;
  const nodes = Object.create(null);
  const supported = typeof window.showDirectoryPicker === 'function';
  let autoTarget = '';
  try { autoTarget = localStorage.getItem('ytu.sync-auto') || ''; } catch {}
  let target = autoTarget || 'usb', folder, reachable = true, plan, targets, active, secret, stop, timer, request, note, asking = false;
  let dropped, hidden, fixing = false; // The dropped drive, and its music that the browser leaves out.
  let order = []; // The rows of the run started here, in the order they are handled.
  let options = { mode: 'merge', policy: 'quality', delete: false, manual: {} };
  const peerName = () => target === 'usb' ? 'USB' : 'Google Drive';
  const shortName = () => target === 'usb' ? 'USB' : 'Drive';
  const actionIcons = { toRight: 'right', toLeft: 'left', deleteLeft: 'trash', deleteRight: 'trash', both: 'two', keepOnRight: 'two', keepOnLeft: 'two', moveRight: 'folder', moveLeft: 'folder', skip: 'minus' };
  const outgoing = ['toRight', 'both', 'keepOnRight'], incoming = ['toLeft', 'both', 'keepOnLeft'];
  const label = action => {
    const short = shortName();
    const phone = document.body.classList.contains('m'); // The arrow and columns already name both sides.
    return {
      toRight: phone ? text('Chép sang', 'Copy over') : text('Chép sang ' + short, 'Copy to ' + short),
      toLeft: phone ? text('Chép về', 'Copy back') : text('Chép về thư viện', 'Copy to library'),
      deleteLeft: text('Xóa trong thư viện', 'Delete from library'), deleteRight: text('Xóa trên ' + short, 'Delete on ' + short),
      both: text('Giữ cả hai bản', 'Keep both'), keepOnRight: text('Giữ cả hai trên ' + short, 'Keep both on ' + short),
      keepOnLeft: text('Giữ cả hai trong thư viện', 'Keep both in library'),
      moveRight: phone ? text('Theo thư viện', 'As in library') : text('Xếp lại trên ' + short, 'Move on ' + short),
      moveLeft: phone ? text('Theo ', 'As on ') + short : text('Xếp lại trong thư viện', 'Move in library'), skip: text('Bỏ qua', 'Skip'),
    }[action] || action;
  };
  const message = code => ({
    usb_unavailable: text('Chọn thư mục USB để tiếp tục.', 'Choose a USB folder to continue.'),
    usb_unsupported: text('Mở ytu bằng Chrome hoặc Edge qua HTTPS hoặc localhost.', 'Open ytu in Chrome or Edge over HTTPS or localhost.'),
    usb_removed: text('Không truy cập được USB. Cắm đúng ổ và chọn lại thư mục.', 'USB is unavailable. Reconnect the drive and choose the folder again.'),
    usb_unreadable: text('Có thư mục trên USB không đọc được, nên chưa so sánh.', 'A folder on the USB drive cannot be read, so nothing was compared.'),
    music_folder_unreadable: text('Có thư mục trong thư viện không đọc được, nên chưa so sánh.', 'A library folder cannot be read, so nothing was compared.'),
    usb_readonly: text('Trình duyệt chưa được phép ghi vào USB. Bấm lại rồi chọn cho phép.', 'The browser may not write to the drive yet. Try again and allow it.'),
    usb_space: text('USB hết chỗ. Xóa bớt file rồi thử lại.', 'The USB drive is full. Free space and try again.'),
    sync_local_space: text('Thư viện không đủ chỗ trống.', 'The library does not have enough free space.'),
    sync_remote_space: text(peerName() + ' không đủ chỗ trống.', peerName() + ' does not have enough free space.'),
    sync_empty_delete: text('Một bên trống. Kiểm tra lại trước khi xóa.', 'One side is empty. Check it before deleting.'),
    sync_plan_changed: text('Thư viện đã đổi. Hãy xem lại kế hoạch.', 'The library changed. Review the new plan.'),
    sync_running: text('Đang có một lượt đồng bộ khác.', 'Another sync is running.'),
    drive_expired: text('Phiên Google Drive đã hết. Đăng nhập lại.', 'Google Drive session expired. Sign in again.'),
  }[code] || text('Không hoàn tất được đồng bộ. Kiểm tra kết nối rồi thử lại.', 'Sync did not complete. Check the connection and try again.'));

  function node(tag, value, css) {
    const result = document.createElement(tag);
    if (value) result.textContent = value;
    if (css) result.className = css;
    return result;
  }

  function button(value, fn, css = 'gh', glyph) {
    const result = node('button', '', css);
    result.type = 'button';
    if (glyph) result.append(uiIcon(glyph, 16));
    if (value) result.append(value);
    result.addEventListener('click', fn);
    return result;
  }

  function iconButton(name, glyph, fn) {
    const result = node('button', '', 'ib');
    result.type = 'button';
    result.setAttribute('aria-label', name);
    result.title = name;
    result.append(uiIcon(glyph, 18));
    result.addEventListener('click', fn);
    return result;
  }

  function option(title, checked, change) {
    const row = node('label', '', 'opt');
    const input = node('input');
    const box = uiTick(input);
    input.checked = checked;
    input.addEventListener('change', () => change(input.checked));
    row.append(box, title);
    return row;
  }

  async function apiRequest(url, method = 'GET', body, extra = {}) {
    const headers = new Headers(extra.headers);
    if (body !== undefined) headers.set('Content-Type', 'application/json');
    const response = await fetch(url, { ...extra, method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
    const result = await response.json();
    if (!response.ok) throw Object.assign(Error(result.code), result);
    return result;
  }

  function report(title, error = false, detail = '') {
    note = title ? { title, error, detail } : undefined;
    renderSummary();
  }

  const connected = () => target === 'usb' ? !!folder && reachable : !!targets?.driveConnected && !targets.driveExpired;
  const changes = () => plan?.items.filter(row => row.action !== 'skip' && row.kind !== 'same') || [];

  // Digests by path, size and time, so a file that did not change is read once.
  let digests = {};
  try { digests = JSON.parse(localStorage.getItem('ytu.usb-digests')) || {}; } catch {}

  // USB drives are slow. A file is read only when its size equals that of another track.
  async function inventory(directory, current) {
    const files = [], count = new Map();
    for (const size of await apiRequest('/api/sync/sizes')) count.set(size, 1);
    for await (const [name, handle] of usbFiles(directory)) {
      if (!current()) throw Error('sync_changed');
      const file = await handle.getFile();
      if (!file.size) continue;
      files.push([name, file, name + '|' + file.size + '|' + file.lastModified]);
      count.set(file.size, (count.get(file.size) || 0) + 1);
    }
    const compared = files.filter(([, file]) => file.size <= 32 * 1024 * 1024 && count.get(file.size) > 1);
    const unread = compared.filter(([, , key]) => !digests[key]);
    for (const [index, [, file, key]] of unread.entries()) {
      if (!current()) throw Error('sync_changed');
      const wait = nodes.rows.querySelector('.sync-plan-empty small');
      if (wait) wait.textContent = text('Đang đọc nhạc trên USB: ', 'Reading music on USB: ') + (index + 1) + '/' + unread.length;
      digests[key] = Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', await file.arrayBuffer())), byte => byte.toString(16).padStart(2, '0')).join('');
    }
    if (unread.length) {
      digests = Object.fromEntries(compared.map(([, , key]) => [key, digests[key]]));
      try { localStorage.setItem('ytu.usb-digests', JSON.stringify(digests)); } catch {}
    }
    return files.map(([name, file, key]) => {
      const type = name.split('.').pop().toLowerCase();
      return { file: name, type, title: name.split('/').pop().slice(0, -type.length - 1), bytes: file.size, digest: digests[key], stamp: String(file.lastModified) };
    });
  }

  async function makeRequest(current = () => true) {
    const result = { target, options: structuredClone(options), available: true };
    if (target === 'usb') {
      if (!folder) throw Error('usb_unavailable');
      result.peer = folder.name;
      result.right = await inventory(folder, current);
    }
    return result;
  }

  async function predict(keepNote = false) {
    if (active) return;
    const sequence = request = {};
    plan = null;
    asking = false;
    if (!keepNote) note = undefined;
    render();
    if (!connected()) return;
    try {
      const data = await makeRequest(() => request === sequence);
      const next = await apiRequest('/api/sync/plan', 'POST', data);
      if (request !== sequence) return;
      plan = next;
      if (plan.blocked) note = { title: message(plan.blocked), error: true };
      render();
    } catch (error) {
      if (request !== sequence) return;
      if (error.name === 'NotFoundError' || error.name === 'NotAllowedError') reachable = false;
      else note = { title: message(error.name === 'NotReadableError' ? 'usb_unreadable' : error.message), error: true };
      render();
    }
  }

  function showCapacity(container, name, detail, data, glyph, ...actions) {
    const heading = node('div', '', 'sd');
    const words = node('div');
    words.append(node('b', name), node('span', detail));
    heading.append(uiIcon(glyph, 24), words, ...actions);
    const known = data?.known && data.total;
    const free = known ? Math.max(0, data.free - (data.delta || 0)) : 0;
    const filled = node('i');
    filled.style.width = known ? Math.max(0, Math.min(100, 100 * (1 - free / data.total))) + '%' : '0%';
    const bar = node('div', '', 'cap');
    bar.append(filled);
    const details = node('div', '', 'ct');
    if (known) {
      bar.setAttribute('role', 'meter');
      bar.setAttribute('aria-label', name);
      bar.setAttribute('aria-valuenow', String(data.total - free));
      bar.setAttribute('aria-valuemax', String(data.total));
      details.append(node('span', text('Còn ', 'Free ') + formatBytes(free) + ' / ' + formatBytes(data.total)));
      if (data.delta) details.append(node('b', (data.delta > 0 ? '+' : '−') + formatBytes(Math.abs(data.delta))));
    }
    container.setAttribute('aria-label', name);
    container.replaceChildren(heading, bar, details);
  }

  function chooseFolder() {
    document.querySelector('[data-tab="settings"]').click();
    document.getElementById('btn-change-dir').click();
  }

  async function selectUSB() {
    try {
      const mode = options.mode === 'fromTarget' && !options.delete ? 'read' : 'readwrite';
      folder = await showDirectoryPicker({ id: 'ytu-sync', mode });
      dropped = hidden = undefined;
      reachable = true;
      usbPreference('readwrite', folder).catch(() => {});
      options.manual = {};
      await predict();
    } catch (error) { if (error.name !== 'AbortError') showToast(message('usb_removed'), 'error'); }
  }

  async function dropUSB(item) {
    const entry = item.webkitGetAsEntry(); // Both calls work only before the first await.
    const handle = await item.getAsFileSystemHandle();
    if (handle?.kind !== 'directory') { showToast(text('Hãy kéo cả ổ USB hoặc một thư mục', 'Drop the whole drive or a folder'), 'error'); return; }
    folder = handle;
    dropped = entry;
    hidden = undefined;
    reachable = true;
    usbPreference('readwrite', folder).catch(() => {});
    options.manual = {};
    await predict();
    await checkNames();
  }

  async function checkNames() {
    const entry = dropped;
    try {
      const found = await usbHiddenFiles(entry, folder);
      if (dropped === entry) hidden = found;
    } catch {
      if (dropped !== entry) return;
      dropped = undefined;
      showToast(text('Chưa kiểm tra được tên file. Kéo USB vào lại.', 'File names were not checked. Drop the drive again.'), 'error');
    }
    renderNames();
  }

  // The browser lets a page read these files, but not rename or delete them.
  async function fixNames() {
    if (fixing || active) return;
    const waiting = hidden.filter(item => !item.done);
    try {
      if (await folder.requestPermission({ mode: 'readwrite' }) !== 'granted') { report(message('usb_readonly'), true); return; }
      fixing = true;
      for (const [index, item] of waiting.entries()) {
        report(text('Đang tạo bản tên mới ', 'Making renamed copies ') + (index + 1) + '/' + waiting.length);
        renderNames();
        await copyHiddenUSBFile(folder, item);
        item.done = true;
      }
      fixing = false;
      await predict();
    } catch (error) {
      report(message({ QuotaExceededError: 'usb_space', NotFoundError: 'usb_removed', NotAllowedError: 'usb_readonly' }[error.name] || error.message), true);
    } finally {
      fixing = false;
      renderSummary();
      renderNames();
    }
  }

  function renderNames() {
    if (!nodes.names) return;
    nodes.names.hidden = target !== 'usb' || !connected() || !!active || !DataTransferItem.prototype.getAsFileSystemHandle;
    if (nodes.names.hidden) return;
    const words = node('div');
    const list = (title, items, line) => {
      const details = node('details');
      details.append(node('summary', title));
      const rows = node('ul');
      rows.append(...items.map(item => node('li', line(item))));
      details.append(rows);
      return details;
    };
    if (!hidden) {
      words.append(node('p', dropped ? text('Đang kiểm tra tên file…', 'Checking file names…')
        : text('Trình duyệt bỏ qua bài có ký tự lạ trong tên mà không báo. Kéo USB từ cửa sổ thư mục thả vào trang này để kiểm tra.',
          'The browser silently skips tracks with unusual characters in their name. Drag the drive from your file manager onto this page to check.'), 'mu'));
      nodes.names.replaceChildren(words);
      return;
    }
    const waiting = hidden.filter(item => !item.done), done = hidden.filter(item => item.done);
    if (!hidden.length) words.append(node('p', text('Đã kiểm tra tên file, không có bài nào bị bỏ qua.', 'File names checked. No track is left out.'), 'mu'));
    if (waiting.length) {
      const found = new Set(waiting.flatMap(item => item.file.match(usbOddCharacters)).map(character => usbWide[character] ? character : text('ký tự ẩn', 'hidden characters')));
      words.append(node('b', waiting.length + text(' bài không đồng bộ được vì tên có ', waiting.length === 1 ? ' track cannot sync because its name has ' : ' tracks cannot sync because their names have ') + [...found].join(', ')),
        list(text('Xem tên mới', 'Show new names'), waiting, item => item.name));
    }
    if (done.length) {
      words.append(node('b', done.length + text(' bài đã có bản tên mới, đồng bộ được', done.length === 1 ? ' track has a renamed copy that can sync' : ' tracks have a renamed copy that can sync')),
        node('p', text('Trình duyệt không cho trang web xóa bản tên cũ. Hãy xóa trên máy tính để USB không có hai bản.', 'The browser does not let a page delete the old copies. Delete them on your computer so the drive does not keep both.')),
        list(text('Xem bản cũ cần xóa', 'Show old copies to delete'), done, item => item.file));
    }
    nodes.names.replaceChildren(words);
    if (waiting.length) {
      const fix = button(text('Sửa tên ' + waiting.length + ' bài', 'Fix ' + waiting.length + (waiting.length === 1 ? ' name' : ' names')), fixNames, 'go');
      fix.disabled = fixing;
      nodes.names.append(fix);
    }
  }

  function releaseUSB() {
    folder = dropped = hidden = undefined;
    usbPreference('readwrite', undefined).catch(() => {});
    predict();
    showToast(text('Đã ngắt USB khỏi ytu', 'USB released'), 'success',
      { detail: text('Tháo ổ trong hệ điều hành trước khi rút.', 'Eject the drive in your operating system before unplugging it.') });
  }

  function connectDrive() {
    if (!targets?.driveConfigured) { setupDrive(); return; }
    const popup = window.open('/api/google/login', 'ytu-drive', 'popup,width=540,height=700');
    if (!popup) {
      showToast(text('Trình duyệt chặn cửa sổ đăng nhập', 'The sign-in window was blocked'), 'error',
        { detail: text('Cho phép cửa sổ bật lên cho trang này rồi bấm lại.', 'Allow pop-ups for this page and try again.') });
      return;
    }
    const watcher = setInterval(() => {
      if (popup.closed) { clearInterval(watcher); load(); }
    }, 800);
  }

  async function disconnectDrive() {
    try {
      await apiRequest('/api/google/logout', 'POST', {});
      await load();
      showToast(text('Đã đăng xuất Google Drive', 'Signed out of Google Drive'), 'success',
        { detail: text('File trên Drive vẫn còn nguyên.', 'Files on Drive are unchanged.') });
    } catch (error) { report(message(error.message), true); }
  }

  // Google needs an OAuth client owned by whoever runs the server, so show how to add one.
  function setupDrive() {
    const dialog = node('dialog', '', 'ovd');
    const content = node('div', '', 'dlg');
    const heading = node('div', '', 'dh');
    const title = node('div');
    title.append(node('h2', text('Kết nối Google Drive', 'Connect Google Drive')));
    heading.append(title, iconButton(text('Đóng', 'Close'), 'close', () => dialog.close()));
    const copyable = (name, value) => {
      const area = node('label', name, 'fld');
      const line = node('span', '', 'fi');
      const input = node('input');
      input.readOnly = true;
      input.value = value;
      const copy = button(text('Chép', 'Copy'), async () => {
        try { await navigator.clipboard.writeText(value); copy.lastChild.textContent = text('Đã chép', 'Copied'); }
        catch { input.select(); }
      }, 'gh', 'two');
      line.append(input, copy);
      area.append(line);
      return area;
    };
    const intro = node('p', text('Máy chủ cần một OAuth client của Google. Làm một lần rồi đăng nhập được luôn.',
      'The server needs a Google OAuth client. Set it up once, then sign in.'), 'mu');
    const steps = node('ol', '', 'steps');
    const first = node('li', text('Mở ', 'Open '));
    const link = node('a', 'Google Cloud Console');
    link.href = 'https://console.cloud.google.com/apis/credentials';
    link.target = '_blank';
    link.rel = 'noopener';
    first.append(link, text(', bật Google Drive API, tạo OAuth client loại Web application.', ', enable the Google Drive API and create a Web application OAuth client.'));
    const second = node('li');
    const callback = location.origin + '/api/google/callback';
    second.append(copyable(text('Thêm địa chỉ này vào Authorized redirect URIs', 'Add this to Authorized redirect URIs'), callback));
    const third = node('li', text('Điền vào file .env trên máy chủ rồi khởi động lại ytu.', 'Fill these in the server’s .env file, then restart ytu.'));
    third.append(node('pre', 'YTU_DRIVE_CLIENT_ID=\nYTU_DRIVE_CLIENT_SECRET=\nYTU_DRIVE_REDIRECT_URL=' + callback + '\nYTU_DRIVE_TOKEN_KEY=   # openssl rand -base64 32'));
    steps.append(first, second, third);
    const status = node('p', '', 'warn');
    status.setAttribute('role', 'status');
    const footer = node('div', '', 'ft');
    footer.append(status, node('span', '', 'sp'), button(text('Kiểm tra lại', 'Check again'), async () => {
      await load();
      if (targets?.driveConfigured) dialog.close();
      else status.textContent = text('Máy chủ chưa nhận cấu hình.', 'The server is not configured yet.');
    }, 'go', 'refresh'));
    content.append(heading, intro, steps, footer);
    dialog.append(content);
    dialog.setAttribute('aria-label', text('Kết nối Google Drive', 'Connect Google Drive'));
    dialog.addEventListener('close', () => dialog.remove());
    document.body.append(dialog);
    dialog.showModal();
  }

  function renderOffline() {
    const usb = target === 'usb';
    let title, detail, action, invoke;
    if (usb && !supported) {
      title = text('Trình duyệt này chưa dùng được USB', 'This browser cannot access USB');
      detail = message('usb_unsupported');
    } else if (usb) {
      title = folder ? text('Không đọc được USB', 'USB is unavailable') : text('Chưa chọn USB', 'No USB drive selected');
      detail = folder ? message('usb_removed') : text('Cắm USB vào máy đang mở trang này, rồi kéo ổ thả vào đây hoặc chọn thư mục nhạc trên đó.', 'Plug in the drive on this computer, then drop it here or choose its music folder.');
      action = text('Chọn thư mục USB', 'Choose USB folder');
      invoke = selectUSB;
    } else {
      title = targets?.driveExpired ? text('Google Drive cần đăng nhập lại', 'Google Drive needs you to sign in again') : text('Chưa đăng nhập Google Drive', 'Google Drive is not connected');
      detail = targets?.driveExpired ? text('Phiên cũ đã hết hạn. Các lựa chọn đồng bộ vẫn được giữ.', 'The session expired. Your sync choices are kept.')
        : text('ytu chỉ xem và sửa file do chính nó tạo trong thư mục đã chọn.', 'ytu can only see and change files it created.');
      action = targets?.driveExpired ? text('Đăng nhập lại', 'Connect Google again') : text('Kết nối Google Drive', 'Connect Google Drive');
      invoke = connectDrive;
    }
    const footer = node('div', '', 'ft');
    if (action) footer.append(button(action, invoke, 'go'));
    nodes.offline.replaceChildren(uiIcon(usb ? 'usb' : 'cloud', 44), node('h2', title), node('p', detail), footer);
  }

  function renderSummary() {
    if (!nodes.summary) return;
    const deletes = plan?.deletes || [];
    const count = changes().length;
    const usb = target === 'usb';
    let title = '', detail = '', bad = false;
    if (asking) {
      title = text('Xóa ', 'Delete ') + (deletes.length > 5 ? deletes.length + text(' bài, gồm ', ' tracks, including ') + deletes.slice(0, 3).join(', ')
        : deletes.length + text(' bài: ', deletes.length === 1 ? ' track: ' : ' tracks: ') + deletes.join(', ')) + '?';
      detail = (plan.wipes ? text('Bên bị xóa sẽ không còn bài nào. ', 'One side will have no tracks left. ') : '') +
        (!plan.items.some(row => row.action === 'deleteRight') ? text('Bài xóa còn trong thư mục .trash 30 ngày.', 'Deleted tracks stay in .trash for 30 days.')
          : usb ? text('File xóa trên USB không lấy lại được.', 'Files deleted from USB cannot be recovered.')
            : text('Bài trên Drive vào thùng rác, còn lấy lại được.', 'Drive files go to its trash and can be recovered.'));
      bad = true;
    } else if (note) ({ title, detail, error: bad } = note);
    else if (active) {
      title = (active.completed || 0) + '/' + (active.total || 0) + ' · ' + (active.current || text('Đang đồng bộ', 'Syncing'));
      detail = usb ? text('Đừng rút USB lúc này.', 'Keep the drive connected.') : text('Có thể đóng trang, máy chủ vẫn chạy tiếp.', 'You can close this page. The server keeps going.');
    } else if (count) {
      const sum = actions => plan.items.filter(row => actions.includes(row.action)).length;
      const parts = [
        [sum(['toRight']), n => text('chép ' + n + ' sang ' + peerName(), 'copy ' + n + ' to ' + peerName())],
        [sum(['toLeft']), n => text('chép ' + n + ' về thư viện', 'copy ' + n + ' to the library')],
        [sum(['moveRight', 'moveLeft']), n => text('chuyển thư mục ' + n + ' bài', 'move ' + n + ' to another folder')],
        [sum(['both', 'keepOnRight', 'keepOnLeft']), n => text('giữ cả hai bản của ' + n + ' bài', 'keep both versions of ' + n)],
        [deletes.length, n => text('xóa ' + n, 'delete ' + n)],
      ].filter(([n]) => n).map(([n, say]) => say(n)).join(', ');
      title = parts.charAt(0).toUpperCase() + parts.slice(1);
      if (plan.remote?.known) detail = text('Sau khi xong, ' + peerName() + ' còn trống ', 'Free on ' + peerName() + ' afterwards: ') + formatBytes(Math.max(0, plan.remote.free - (plan.remote.delta || 0)));
    }
    nodes.title.textContent = title;
    nodes.detail.textContent = detail || '';
    nodes.detail.className = bad ? 'warn' : '';
    nodes.title.parentElement.className = note?.error && !detail ? 'warn' : '';
    nodes.words.setAttribute('role', bad ? 'alert' : 'status');
    nodes.run.hidden = !count || asking;
    nodes.run.disabled = !!(active || fixing || plan?.blocked);
    nodes.stop.hidden = !active || target === 'drive' && active.target !== 'drive';
    nodes.back.hidden = nodes.approve.hidden = !asking;
    nodes.summary.hidden = !title || !connected() && !active && !note;
  }

  function render() {
    const usb = target === 'usb';
    const online = connected() || !!active;
    const waiting = !usb && !targets;
    showCapacity(nodes.local, text('Thư viện', 'Library'), targets?.localDisplayPath || targets?.localPath, plan?.local || targets?.local, 'laptop', nodes.changeLocal);
    showCapacity(nodes.remote, peerName(), !online ? text('Chưa kết nối', 'Not connected') : usb ? folder?.name : plan?.label || text('Drive của tôi', 'My Drive'),
      online ? plan?.remote : undefined, usb ? 'usb' : 'cloud', ...(!online ? [] : usb ? [nodes.selectUSB, nodes.releaseUSB] : [nodes.disconnect]));
    nodes.flow.replaceChildren(uiIcon({ merge: 'sync', toTarget: 'right', fromTarget: 'left' }[options.mode], 28));
    nodes.offline.hidden = online || waiting;
    nodes.controls.hidden = nodes.rows.hidden = !online && !waiting;
    if (!nodes.offline.hidden) renderOffline();
    nodes.removal.hidden = options.mode === 'merge';
    nodes.rows.replaceChildren();
    if (!plan) {
      const wait = node('p', note?.error ? '' : text('Đang so sánh hai bên…', 'Comparing both sides…'), 'emp sync-plan-empty mu');
      wait.setAttribute('role', 'status');
      const progress = node('small');
      progress.setAttribute('aria-hidden', 'true');
      wait.append(progress);
      if (note?.error) wait.append(button(text('Kiểm tra lại', 'Check again'), () => predict(), 'gh', 'refresh'));
      nodes.rows.append(wait);
    } else if (!plan.items.length) {
      const same = node('div', '', 'emp sync-plan-empty');
      same.append(uiIcon('check', 28), node('p', text('Hai bên đã giống nhau.', 'Both sides are up to date.')));
      nodes.rows.append(same);
    } else renderRows();
    renderNames();
    renderSummary();
  }

  // Covers of tracks that are only on the drive. One file is read at a time, and only for a row in view.
  const covers = new Map();
  let reading = Promise.resolve();
  const inView = new IntersectionObserver(entries => {
    for (const { isIntersecting, target: art } of entries) {
      if (!isIntersecting) continue;
      inView.unobserve(art);
      reading = reading.then(async () => {
        if (!art.isConnected || !folder) return;
        const { track, key } = art;
        if (!covers.has(key)) {
          const cover = await usbCover(await matchUSB(track));
          covers.set(key, cover ? URL.createObjectURL(cover) : '');
        }
        showCover(art, covers.get(key));
      }).catch(() => {}); // Without a cover the row keeps its icon.
    }
  });

  function showCover(art, url) {
    if (!url) return;
    const image = node('img');
    image.alt = '';
    image.loading = 'lazy';
    image.addEventListener('error', () => image.remove(), { once: true });
    image.src = url;
    art.append(image);
  }

  // The tick, or the warning, at the end of a row that the current run has handled.
  function result(row, track) {
    const at = active ? order.indexOf(row) : -1;
    if (at < 0 || at >= (active.completed || 0)) return;
    const failed = active.failed?.some(name => name === row.key || name === track.title); // Drive reports titles.
    const mark = node('span', '', 'mark' + (failed ? ' warn' : ''));
    mark.setAttribute('role', 'img');
    mark.setAttribute('aria-label', failed ? text('Lỗi', 'Failed') : text('Đã xong', 'Done'));
    mark.title = mark.getAttribute('aria-label');
    mark.append(uiIcon(failed ? 'warning' : 'check', 22));
    return mark;
  }

  function renderRows() {
    inView.disconnect();
    const different = plan.items.filter(row => row.kind !== 'same').length;
    const headings = node('div', '', 'tr hd');
    headings.append(
      node('span', different ? different + text(' bài khác nhau', different === 1 ? ' difference' : ' differences') : text('Hai bên giống nhau', 'Both sides match')),
      node('span', text('Thư viện', 'Library')), node('span', text('Việc cần làm', 'Action')), node('span', peerName()));
    nodes.rows.append(headings);
    for (const row of plan.items) {
      const track = row.left || row.right;
      const title = track.title || track.file;
      const item = node('div', '', 'tr');
      const identity = node('div', '', 'tn');
      const art = node('span', '', 'art');
      art.append(uiIcon('disc', 18));
      if (row.left) showCover(art, '/api/artwork?' + new URLSearchParams({ file: row.left.file }));
      else if (target === 'usb' && track.type === 'mp3') {
        const key = [folder?.name, track.file, track.bytes, track.stamp].join('|');
        if (covers.has(key)) showCover(art, covers.get(key));
        else {
          Object.assign(art, { track, key });
          inView.observe(art);
        }
      }
      const name = node('div');
      name.append(node('b', title));
      if (track.artist) name.append(node('span', track.artist, 'mu'));
      identity.append(art, name);
      const folderOf = file => file.split('/').slice(0, -1).join('/') || text('Chưa xếp', 'Not sorted');
      const version = (side, arriving, leaving, moved) => {
        const display = arriving || side;
        const cell = node('div', display ? [display.type.toUpperCase(), (display.quality || String(display.kbps || '')).replace(/k$/, '')].filter(Boolean).join(' ') : text('Chưa có', 'None'),
          'cell ' + (leaving ? 'bye' : arriving || moved ? 'get' : side ? '' : 'no'));
        if (row.kind === 'moved') cell.append(node('small', moved && !side.file.includes('/') ? text('sẽ vào ', 'will move to ') + folderOf(moved) : folderOf(side.file) + (moved ? text(' sang ', ' to ') + folderOf(moved) : '')));
        else if (display) cell.append(node('small', arriving ? side ? text('thay bản cũ', 'replaces old') : text('sẽ thêm', 'will add') : formatBytes(display.bytes)));
        return cell;
      };
      let menu;
      if (row.kind === 'same') {
        menu = node('div', '', 'st');
        menu.append(uiIcon('check', 18), text('Giống nhau', 'Same'));
      } else if (active && (order.length ? row === order[active.completed || 0] : title === active.current)) {
        menu = node('div', '', 'cap busy');
        menu.append(node('i'));
      } else if (row.allowed?.length && !active) {
        menu = node('span', '', 'do' + (row.action.startsWith('delete') ? ' dx' : ''));
        uiSelect(menu, {
          label: title, value: row.action,
          options: [...new Set([...row.allowed, row.action])].map(key => [key, label(key), actionIcons[key]]),
          change: value => { options.manual[row.key] = value; predict(); },
        });
        menu.querySelector('.selb').prepend(uiIcon(actionIcons[row.action], 16));
      } else menu = node('span', label(row.action), 'mu');
      const both = row.action === 'both';
      item.append(identity, version(row.left, !both && incoming.includes(row.action) && row.right, row.action === 'deleteLeft', row.action === 'moveLeft' && row.leftTo), menu,
        version(row.right, !both && outgoing.includes(row.action) && row.left, row.action === 'deleteRight', row.action === 'moveRight' && row.rightTo));
      const mark = result(row, track);
      if (mark) item.lastChild.append(mark);
      nodes.rows.append(item);
    }
  }

  function route(endpoint, key = '') {
    return '/api/sync/' + endpoint + '?' + new URLSearchParams({ run: active.id, key });
  }

  async function matchUSB(version) {
    const [parent, name] = await usbPlace(folder, version.file);
    const file = await (await parent.getFileHandle(name)).getFile();
    if (file.size !== version.bytes || version.stamp && String(file.lastModified) !== version.stamp) throw Error('sync_plan_changed');
    return file;
  }

  async function copyOut(row, headers, signal) {
    if (row.left.bytes >= 4 * 1024 ** 3) throw Error('usb_file_too_large');
    const replaces = row.action === 'toRight' && row.right;
    if (replaces) await matchUSB(row.right);
    const [parent, name] = await usbPlace(folder, row.rightTo, true);
    if (row.rightTo !== replaces?.file) {
      const copied = await copyMissingUSBFile(parent, { file: name, bytes: row.left.bytes },
        () => fetch(route('file', row.key), { headers, signal }), signal);
      if (!copied) throw Error('sync_plan_changed');
      if (replaces) await removeUSBFile(folder, replaces.file);
      return;
    }
    const response = await fetch(route('file', row.key), { headers, signal });
    if (!response.ok || !response.body) throw Error('sync_io');
    const handle = await parent.getFileHandle(name, { create: true });
    let size = 0;
    const count = new TransformStream({
      transform(chunk, controller) { size += chunk.byteLength; controller.enqueue(chunk); },
      flush() { if (size !== row.left.bytes) throw Error('sync_io'); },
    });
    const writer = await handle.createWritable({ mode: 'exclusive' });
    await response.body.pipeThrough(count).pipeTo(writer, { signal });
  }

  async function transfer(row, headers, signal) {
    if (row.action === 'moveRight') {
      await matchUSB(row.right);
      await moveUSBFile(folder, row.right.file, row.rightTo, signal);
    }
    if (row.action === 'moveLeft') {
      const result = await fetch(route('file', row.key), { method: 'PATCH', headers, signal });
      if (!result.ok) throw Error('sync_io');
    }
    if (['toLeft', 'both', 'keepOnLeft'].includes(row.action)) {
      const file = await matchUSB(row.right);
      // Proxies limit the size of a request (Cloudflare: 100 MB), so a large file goes in parts.
      const part = 32 * 1024 * 1024, large = file.size > part;
      for (let at = 0; at < file.size; at += part) {
        const result = await fetch(route('file', row.key) + (large ? '&offset=' + at : ''),
          { method: 'PUT', body: large ? file.slice(at, at + part) : file, headers, signal: AbortSignal.any([signal, AbortSignal.timeout(600000)]) });
        if (!result.ok) throw Error('sync_io');
      }
    }
    if (['toRight', 'both', 'keepOnRight'].includes(row.action)) await copyOut(row, headers, signal);
  }

  async function runUSB(rows) {
    const headers = { 'X-Ytu-Sync': secret };
    stop = new AbortController();
    const { signal } = stop;
    let completed = 0;
    const failed = [];
    let detached = false;
    let current = '';
    // Moving a long track on the drive sends nothing, and the server ends a silent run after two minutes.
    const alive = setInterval(() => apiRequest(route('progress'), 'POST', { completed, failed, current }, { headers }).catch(() => {}), 30000);
    try {
      for (const row of rows) {
        if (signal.aborted || detached || row.action.startsWith('delete') && failed.length) break;
        current = (row.left || row.right).title;
        active = { ...active, completed, failed, total: rows.length, current };
        note = undefined;
        render();
        try {
          if (row.action === 'deleteLeft') {
            const result = await fetch(route('file', row.key), { method: 'DELETE', headers, signal });
            if (!result.ok) throw Error('sync_io');
          } else if (row.action === 'deleteRight') {
            await matchUSB(row.right);
            await removeUSBFile(folder, row.right.file);
          } else await transfer(row, headers, signal);
        } catch (error) {
          if (signal.aborted) break;
          failed.push(row.key);
          if (['NotFoundError', 'NotAllowedError', 'QuotaExceededError'].includes(error.name)) {
            detached = true;
            report(message(error.name === 'QuotaExceededError' ? 'usb_space' : 'usb_removed'), true);
          }
        }
        completed++;
        await apiRequest(route('progress'), 'POST', { completed, failed, current }, { headers });
      }
    } finally {
      clearInterval(alive);
      try {
        await apiRequest(route('finish'), 'POST', { completed, failed, state: signal.aborted || detached ? 'stopped' : 'done' }, { headers });
      } finally {
        active = secret = stop = undefined;
        order = [];
        if (!detached) report(signal.aborted ? text('Đã dừng đồng bộ.', 'Sync stopped.') :
          text('Đã xử lý ', 'Processed ') + completed + '/' + rows.length + (failed.length ? text(' · Lỗi ', ' · Failed ') + failed.length : ''), !!failed.length);
        document.dispatchEvent(new Event('ytu:songs-changed'));
        await predict(true);
      }
    }
  }

  async function begin(approve = false, automatic = false) {
    if (active || fixing || !plan || plan.blocked) return;
    if (plan.deletes?.length && !approve) {
      asking = true;
      renderSummary();
      nodes.back.focus();
      return;
    }
    const approvedPlan = plan;
    // A dropped drive starts read-only. The browser asks only right after a click.
    if (target === 'usb' && !automatic && (options.mode !== 'fromTarget' || options.delete) &&
      await folder.requestPermission({ mode: 'readwrite' }).catch(() => '') !== 'granted') { report(message('usb_readonly'), true); return; }
    asking = false;
    note = undefined;
    renderSummary();
    nodes.run.disabled = true;
    try {
      const data = await makeRequest();
      const result = await apiRequest('/api/sync/run', 'POST', { ...data, approve, planId: approvedPlan.id, ...(automatic && { automatic }) });
      active = result.status;
      const rows = approvedPlan.items.filter(row => row.action !== 'skip'), removes = row => row.action.startsWith('delete');
      order = [...rows.filter(row => !removes(row)), ...rows.filter(removes)];
      secret = result.client;
      if (target === 'usb') await runUSB(order);
      else poll();
    } catch (error) {
      if (error.plan) plan = error.plan;
      note = { title: message(error.message), error: true };
      render();
    } finally { renderSummary(); }
  }

  async function poll() {
    clearTimeout(timer);
    if (document.querySelector('#tab-sync.active') === null && !active && !autoTarget) return;
    if (!stop) {
      try {
        const status = await apiRequest('/api/sync/status');
        if (status.state === 'running') {
          active = status;
          render();
        } else if (active) {
          active = undefined;
          order = [];
          note = { title: status.completed + '/' + status.total + (status.code ? ' · ' + message(status.code) : text(' · Đã xong', ' · Done')), error: !!status.code };
          document.dispatchEvent(new Event('ytu:songs-changed'));
          await predict(true);
        }
        if (target === 'usb' && folder && !active) await watchUSB();
      } catch (error) { report(message(error.message), true); }
    }
    timer = setTimeout(poll, 2000);
  }

  // Notices when the drive is unplugged or comes back, then runs again if asked to.
  async function watchUSB() {
    const found = await folder.entries().next().then(() => true, () => false);
    if (found === reachable) return;
    reachable = found;
    await predict();
    if (found) runAutomatically();
  }

  function runAutomatically() {
    if (autoTarget !== target || !changes().length) return;
    if (plan.deletes?.length) report(text('Có bài cần xóa. Bấm Đồng bộ ngay để xem lại.', 'Some tracks would be deleted. Run sync to review them.'));
    else begin(false, true);
  }

  // The header shows whose Google Drive this server syncs with.
  const driveUser = document.getElementById('drive-user');
  let account;
  function renderDriveUser() {
    driveUser.hidden = !account?.connected && !account?.expired;
    if (driveUser.hidden) return;
    const label = account.expired ? message('drive_expired') : `Google Drive: ${account.email || account.name}`;
    driveUser.title = label;
    driveUser.setAttribute('aria-label', label);
    driveUser.classList.toggle('expired', account.expired);
    const initial = () => node('span', (account.name || account.email || '?')[0].toUpperCase(), 'avatar');
    if (account.expired) driveUser.replaceChildren(uiIcon('cloud', 22));
    else if (!account.photo) driveUser.replaceChildren(initial());
    else {
      const photo = node('img', '', 'avatar');
      photo.alt = '';
      photo.referrerPolicy = 'no-referrer';
      photo.addEventListener('error', () => photo.replaceWith(initial()));
      photo.src = account.photo;
      driveUser.replaceChildren(photo);
    }
  }
  async function loadDriveUser() {
    account = await apiRequest('/api/google/account').catch(() => null);
    renderDriveUser();
  }
  driveUser.addEventListener('click', () => {
    if (!active && target !== 'drive') {
      target = 'drive';
      options.manual = {};
      note = undefined;
      plan = null;
    }
    document.querySelector('[data-tab=sync]').click();
  });
  loadDriveUser();

  async function load() {
    loadDriveUser();
    try {
      targets = await apiRequest('/api/sync/targets');
      await predict();
    } catch (error) { report(message(error.message), true); }
    poll();
  }

  function build() {
    const heading = node('div', '', 'sh');
    heading.append(node('h1', text('Đồng bộ', 'Sync')));
    const targetChoices = uiSegment(text('Đồng bộ với', 'Target'), [['usb', 'USB', 'usb'], ['drive', 'Google Drive', 'cloud']], target, key => {
      if (active) { build(); render(); return; }
      target = key;
      options.manual = {};
      note = undefined;
      plan = null;
      build();
      mount.querySelector('.sync-targets [aria-pressed=true]').focus();
      load();
    });
    targetChoices.classList.add('sync-targets');
    heading.append(targetChoices);
    nodes.local = node('section', '', 'side glass');
    nodes.remote = node('section', '', 'side glass');
    nodes.flow = node('div', '', 'flow');
    nodes.flow.setAttribute('aria-hidden', 'true');
    const pair = node('div', '', 'pair');
    pair.append(nodes.local, nodes.flow, nodes.remote);
    nodes.changeLocal = button(text('Đổi thư mục', 'Change'), chooseFolder, 'gh sm', 'folder');
    nodes.changeLocal.setAttribute('aria-label', text('Đổi thư mục thư viện', 'Change library folder'));
    nodes.selectUSB = button(text('Đổi thư mục', 'Change'), selectUSB, 'gh sm', 'folder');
    nodes.selectUSB.setAttribute('aria-label', text('Chọn thư mục USB', 'Choose USB folder'));
    nodes.releaseUSB = iconButton(text('Ngắt USB', 'Release USB'), 'eject', releaseUSB);
    nodes.disconnect = iconButton(text('Đăng xuất Google Drive', 'Disconnect Google'), 'logout', disconnectDrive);
    nodes.offline = node('section', '', 'emp glass sync-plan-empty');
    nodes.controls = node('div', '', 'optb');
    const direction = uiSegment(text('Chiều đồng bộ', 'Direction'), [
      ['merge', text('Hai chiều', 'Both ways'), 'sync'],
      ['toTarget', text('Sang ', 'To ') + shortName(), 'right'],
      ['fromTarget', text('Về thư viện', 'To library'), 'left'],
    ], options.mode, mode => {
      options.mode = mode;
      options.manual = {};
      if (mode === 'merge') { options.delete = false; nodes.removal.querySelector('input').checked = false; }
      predict();
    });
    const conflict = node('div', document.body.classList.contains('m') ? text('Khi khác bản', 'If different') : text('Nếu hai bản khác nhau', 'If versions differ'), 'opt');
    const policy = node('span');
    uiSelect(policy, {
      label: text('Nếu hai bản khác nhau', 'If versions differ'), value: options.policy,
      options: [['quality', text('Giữ bản chất lượng cao', 'Keep higher quality')], ['local', text('Giữ bản trong thư viện', 'Keep library version')],
        ['target', text('Giữ bản trên ' + shortName(), 'Keep ' + shortName() + ' version')], ['both', text('Giữ cả hai bản', 'Keep both')]],
      change: value => { options.policy = value; options.manual = {}; predict(); },
    });
    conflict.append(policy);
    nodes.removal = option(text('Xóa bài thừa', 'Remove extra tracks'), options.delete, checked => {
      options.delete = checked;
      options.manual = {};
      predict();
    });
    const automatic = option(target === 'usb' ? text('Tự đồng bộ khi cắm USB', 'Sync when plugged in') : text('Tự đồng bộ khi có bài mới', 'Sync new tracks'), autoTarget === target, checked => {
      autoTarget = checked ? target : '';
      try { localStorage.setItem('ytu.sync-auto', autoTarget); } catch {}
    });
    nodes.controls.append(direction, conflict, nodes.removal, automatic);
    nodes.names = node('section', '', 'names glass');
    nodes.names.setAttribute('aria-label', text('Tên file trên USB', 'File names on USB'));
    nodes.rows = node('section', '', 'tb glass');
    nodes.rows.setAttribute('aria-label', text('So sánh hai bên', 'Comparison'));
    nodes.words = node('div');
    const line = node('p');
    nodes.title = node('b');
    nodes.detail = node('p');
    line.append(nodes.title);
    nodes.words.append(line, nodes.detail);
    nodes.back = button(text('Quay lại', 'Back'), () => { asking = false; renderSummary(); nodes.run.focus(); });
    nodes.approve = button(text('Xóa và đồng bộ', 'Delete and sync'), () => begin(true), 'gh del', 'trash');
    nodes.stop = button(text('Dừng', 'Stop'), async () => {
      if (stop) stop.abort();
      else if (active) { try { await apiRequest(route('stop'), 'POST', {}); } catch (error) { report(message(error.message), true); } }
    });
    nodes.run = button(text('Đồng bộ ngay', 'Run sync'), () => begin(), 'go', 'sync');
    nodes.summary = node('div', '', 'sum glass');
    nodes.summary.append(nodes.words, nodes.back, nodes.approve, nodes.stop, nodes.run);
    mount.className = 'syn';
    mount.replaceChildren(heading, pair, nodes.offline, nodes.controls, nodes.names, nodes.rows, nodes.summary);
    render();
  }

  if (supported) usbPreference('readonly').then(async saved => {
    if (folder || !saved || await saved.queryPermission({ mode: 'read' }) !== 'granted') return;
    folder = saved;
    if (!nodes.summary) return;
    await predict();
    if (autoTarget === 'usb') runAutomatically();
  }).catch(() => {});
  document.addEventListener('ytu:tab', event => { if (event.detail === 'sync') { build(); load(); } });
  for (const type of ['dragover', 'dragleave', 'drop']) document.addEventListener(type, event => {
    if (!document.querySelector('#tab-sync.active') || !event.dataTransfer?.types.includes('Files')) return;
    event.preventDefault(); // Otherwise the browser leaves the page to open the folder.
    const ready = target === 'usb' && supported && !active && !fixing;
    mount.classList.toggle('over', ready && type === 'dragover');
    if (type === 'drop' && ready) dropUSB(event.dataTransfer.items[0]).catch(() => showToast(message('usb_removed'), 'error'));
  });
  document.addEventListener('ytu:locale', () => {
    renderDriveUser();
    if (!autoTarget && !document.querySelector('#tab-sync.active')) return;
    build();
    load();
  });
  document.addEventListener('ytu:download-complete', async () => {
    if (autoTarget !== 'drive' || target !== 'drive' || active) return;
    await predict();
    runAutomatically();
  });
})();
