'use strict';

// ============================================================
// i18n
// ============================================================
let locale = {};

async function loadLocale(lang) {
  try {
    const res = await fetch(`/locales/${lang}.json`);
    if (res.ok) {
      locale = { ...await res.json(), _lang: lang };
      document.documentElement.lang = lang;
      applyI18n();
      return true;
    }
  } catch (_) {}
  return false;
}

function t(key, vars = {}) {
  let s = locale[key] || key;
  for (const [k, v] of Object.entries(vars)) s = s.replace(`{${k}}`, v);
  return s;
}

function applyI18n() {
  // Static text nodes
  document.querySelectorAll('[data-i18n]').forEach(el => {
    el.textContent = t(el.dataset.i18n);
  });
  // Placeholder attributes
  document.querySelectorAll('[data-i18n-placeholder]').forEach(el => {
    el.placeholder = t(el.dataset.i18nPlaceholder);
  });
  document.querySelectorAll('[data-i18n-label]').forEach(el => {
    el.setAttribute('aria-label', t(el.dataset.i18nLabel));
  });
  // Re-render any fq-chip containers that are already populated
  ['fq-chips', 'fq-chips-default', 'fq-chips-playlist'].forEach(id => {
    const el = document.getElementById(id);
    if (el && el.children.length > 0) renderFQChips(id, fqSelections[id]);
  });
  sLanguage.update({ label: t('settings.language') });
  languageSwitch.firstElementChild.textContent = locale._lang === 'vi' ? 'EN' : 'VI';
  document.dispatchEvent(new Event('ytu:locale'));
}

// ============================================================
// Format / Quality options (combined chips)
// ============================================================
const FORMAT_OPTIONS = [
  { id: 'mp3-320k',  format: 'mp3',  quality: '320k',  i18n: 'fq.mp3_320',  group: 'audio' },
  { id: 'mp3-192k',  format: 'mp3',  quality: '192k',  i18n: 'fq.mp3_192',  group: 'audio' },
  { id: 'mp3-128k',  format: 'mp3',  quality: '128k',  i18n: 'fq.mp3_128',  group: 'audio' },
  { id: 'mp4-best',  format: 'mp4',  quality: 'best',  i18n: 'fq.mp4_best', group: 'video' },
  { id: 'mp4-1080p', format: 'mp4',  quality: '1080p', i18n: 'fq.mp4_1080', group: 'video' },
  { id: 'mp4-720p',  format: 'mp4',  quality: '720p',  i18n: 'fq.mp4_720',  group: 'video' },
  { id: 'webm-best', format: 'webm', quality: 'best',  i18n: 'fq.webm_best',group: 'video' },
  { id: 'webm-1080p',format: 'webm', quality: '1080p', i18n: 'fq.webm_1080',group: 'video' },
  { id: 'webm-720p', format: 'webm', quality: '720p',  i18n: 'fq.webm_720', group: 'video' },
];

// Active selections per chip container id → fqId
let converterAvailable = true;
const fqSelections = {
  'fq-chips': 'mp3-128k',
  'fq-chips-default': 'mp3-128k',
  'fq-chips-playlist': 'mp3-128k',
};

function renderFQChips(containerId, selectedId) {
  const container = document.getElementById(containerId);
  const saves = containerId === 'fq-chips-default';
  const { format } = FORMAT_OPTIONS.find(option => option.id === selectedId);
  const types = ['mp3-128k', 'mp4-best', 'webm-best'];

  async function choose(id) {
    const selected = FORMAT_OPTIONS.find(option => option.id === id);
    const typeChanged = selected.format !== format;
    if (saves) {
      container.querySelectorAll('button').forEach(button => { button.disabled = true; });
      if (await saveSetting({ defaultFormat: selected.format, defaultQuality: selected.quality })) {
        fqSelections[containerId] = fqSelections['fq-chips'] = fqSelections['fq-chips-playlist'] = id;
      }
    } else fqSelections[containerId] = id;
    renderFQChips(containerId, fqSelections[containerId]);
    container.querySelector(typeChanged ? '[data-format][aria-pressed=true]' : '.selected').focus({ preventScroll: true });
  }

  const formats = uiSegment(t('settings.file_type'), types.map(id => [id, id.split('-')[0].toUpperCase()]), types.find(id => id.startsWith(format)), choose);
  const qualities = uiSegment(t('settings.quality'), FORMAT_OPTIONS.filter(option => option.format === format)
    .map(option => [option.id, t(option.i18n).split(' · ')[1]]), selectedId, choose);
  formats.querySelectorAll('button').forEach(button => {
    button.dataset.fq = button.value;
    button.dataset.format = button.value.split('-')[0];
    button.disabled = !converterAvailable && button.dataset.format === 'mp3';
  });
  qualities.querySelectorAll('button').forEach(button => {
    button.dataset.fq = button.value;
    button.classList.toggle('selected', button.value === selectedId);
  });
  if (!saves) { container.replaceChildren(formats, qualities); return; }
  container.replaceChildren(...[['settings.file_type', formats], ['settings.quality', qualities]].map(([key, control]) => {
    const line = document.createElement('div');
    const name = document.createElement('span');
    line.className = 'ln';
    name.textContent = t(key);
    line.append(name, control);
    return line;
  }));
}

// Where a download goes: the top level or one genre folder.
let genres = [];
function renderFolderChoice(suffix = '') {
  const root = document.getElementById('folder-choice' + suffix);
  document.getElementById('folder-line' + suffix).hidden = !genres.length;
  root.dataset.folder = '';
  uiSelect(root, {
    label: t('link.folder'), icon: 'folder', value: '',
    options: [['', t('link.folder_none')], ...genres.map(name => [name, name])],
    change: name => { root.dataset.folder = name; },
  });
}
const chosenFolder = (suffix = '') => document.getElementById('folder-choice' + suffix).dataset.folder;
document.addEventListener('ytu:genres', event => { genres = event.detail; });

function getFQ(containerId) {
  return FORMAT_OPTIONS.find(option => option.id === fqSelections[containerId]);
}

// ============================================================
// State
// ============================================================
let jobs = [];
let historyItems = [];
let pendingMeta = null;
let playlistItems = [];

// ============================================================
// DOM refs
// ============================================================
const urlInput       = document.getElementById('url-input');
const btnFetch       = document.getElementById('btn-fetch');
const preview        = document.getElementById('preview');
const previewThumb   = document.getElementById('preview-thumb');
const previewTitle   = document.getElementById('preview-title');
const btnDownload    = document.getElementById('btn-download');
const btnCancelPrev  = document.getElementById('btn-cancel-preview');
const jobList        = document.getElementById('job-list');
const historyList    = document.getElementById('history-list');
const btnClearHist   = document.getElementById('btn-clear-history');
const playlistModal  = document.getElementById('playlist-modal');
const playlistItems$ = document.getElementById('playlist-items');
const chkSelectAll   = document.getElementById('chk-select-all');
const playlistCount  = document.getElementById('playlist-count');
const playlistWarn   = document.getElementById('playlist-warning');
const btnClosePl     = document.getElementById('btn-close-playlist');
const btnDlPlaylist  = document.getElementById('btn-download-playlist');
const urlChoice      = document.getElementById('url-choice');
const btnChoiceSingle   = document.getElementById('btn-choice-single');
const btnChoicePlaylist = document.getElementById('btn-choice-playlist');
const btnChoiceCancel   = document.getElementById('btn-choice-cancel');

// ============================================================
// Tab switching
// ============================================================
function switchTab(name, pushHash = true) {
  if (document.querySelector('main .tab-content.active')?.id !== 'tab-' + name) {
    document.querySelector('main').scrollTop = document.getElementById('track-list').scrollTop = 0;
  }
  document.querySelectorAll('.tab').forEach((tab, index) => {
    const active = tab.dataset.tab === name;
    if (active) document.querySelector('.pill').style.transform = 'translateX(' + index * 100 + '%)';
    tab.classList.toggle('active', active);
    if (active) tab.setAttribute('aria-current', 'page');
    else tab.removeAttribute('aria-current');
  });
  document.querySelectorAll('.tab-content').forEach(c => c.classList.toggle('active', c.id === 'tab-' + name));
  if (pushHash) location.hash = name;
  if (name === 'history') { loadHistory(); renderJobs(); }
  if (name === 'settings') loadSettings();
  document.dispatchEvent(new CustomEvent('ytu:tab', { detail: name }));
}

function currentTab() {
  const raw = location.hash.slice(1);
  const designTab = new URLSearchParams(raw).get('tab');
  const aliases = { 'thu-vien': 'library', 'yeu-thich': 'favorites', 'dong-bo': 'sync', 'lich-su': 'history', 'cai-dat': 'settings' };
  const name = aliases[designTab] || raw;
  return ['library', 'favorites', 'sync', 'history', 'settings'].includes(name) ? name : 'library';
}

window.addEventListener('hashchange', () => {
  const name = currentTab();
  if (!document.getElementById('tab-' + name).classList.contains('active')) switchTab(name, false);
});

document.querySelectorAll('.tab').forEach(tab => {
  tab.addEventListener('click', () => switchTab(tab.dataset.tab));
});

document.querySelectorAll('[data-go-view]').forEach(button => {
  button.addEventListener('click', () => switchTab(button.dataset.goView));
});

async function pasteFromClipboard() {
  urlInput.focus();
  try {
    const pasted = await navigator.clipboard.readText();
    if (!pasted.trim()) return;
    urlInput.value = pasted.trim();
    urlInput.dispatchEvent(new Event('input'));
    fetchInfo();
  } catch { /* Keyboard paste remains available when clipboard access is denied. */ }
}
document.querySelectorAll('#paste-link, [data-paste-link]').forEach(button => button.addEventListener('click', pasteFromClipboard));

// Logo opens the music library.
document.getElementById('logo').addEventListener('click', () => switchTab('library'));

// ============================================================
// Mixed URL detection
// ============================================================
let _mixedURL = '';

btnChoiceSingle.addEventListener('click', () => withLinkLoading(() => fetchSingleInfo(_mixedURL)));
btnChoicePlaylist.addEventListener('click', () => withLinkLoading(() => fetchPlaylist(_mixedURL)));
btnChoiceCancel.addEventListener('click', clearLibraryInput);

function downloadURL(value) {
  let input = value.trim();
  if (/\s/.test(input)) return '';
  if (!/^https?:/i.test(input) && /(?:youtube\.com|youtu\.be)\//i.test(input)) input = 'https://' + input;
  if (!/^https?:\/\//i.test(input)) return '';
  try {
    const url = new URL(input);
    return url.username || url.password ? '' : url.href;
  } catch {
    return '';
  }
}

function clearLibraryInput() {
  urlInput.value = '';
  urlInput.dispatchEvent(new Event('input'));
  urlInput.focus();
}

function isMixedURL(url) {
  try { const u = new URL(url); return u.searchParams.has('list') && u.searchParams.has('v'); }
  catch { return false; }
}
function isPlaylistOnly(url) {
  try { const u = new URL(url); return u.searchParams.has('list') && !u.searchParams.has('v'); }
  catch { return false; }
}

// ============================================================
// Fetch info / detect URL type
// ============================================================
document.getElementById('library-search').addEventListener('submit', event => {
  event.preventDefault();
  fetchInfo();
});
urlInput.addEventListener('paste', () => setTimeout(fetchInfo, 0));
urlInput.addEventListener('input', () => {
  btnFetch.hidden = !downloadURL(urlInput.value);
  preview.hidden = true;
  urlChoice.hidden = true;
  pendingMeta = null;
  showError('');
});

// The panel under the search box opens while one of its parts has something to show.
const importPanel = document.getElementById('import-panel');
const linkLoading = document.getElementById('link-loading');
new MutationObserver(() => {
  const empty = [...importPanel.children].every(part => part.hidden);
  if (importPanel.hidden !== empty) importPanel.hidden = empty; // Writing the same value would trigger this observer again.
}).observe(importPanel, { attributes: true, attributeFilter: ['hidden'], subtree: true });

const addError = document.getElementById('add-error');
const addErrorMsg = document.getElementById('add-error-msg');
const addErrorDetail = document.getElementById('add-error-detail');
const addErrorRetry = document.getElementById('add-error-retry');
const addErrorRaw = document.getElementById('add-error-raw');
function showError(message, detail = '', retry = false, raw = '') {
  addErrorMsg.textContent = message;
  addErrorDetail.textContent = detail;
  addErrorRaw.hidden = !raw;
  addErrorRaw.open = false;
  addErrorRaw.lastElementChild.textContent = raw;
  addErrorRetry.hidden = !retry;
  addError.hidden = !message;
}
function showLinkError(result) {
  const code = result.code || result.errorCode;
  showError(downloadMessage(result), downloadDetail(code), result.retryable || code === 'network', result.detail);
}
document.getElementById('add-error-close').addEventListener('click', clearLibraryInput);
addErrorRetry.addEventListener('click', fetchInfo);

function fetchInfo() {
  const url = downloadURL(urlInput.value);
  if (!url || btnFetch.disabled) return;
  if (currentTab() !== 'library') switchTab('library');
  if (isMixedURL(url)) {
    _mixedURL = url;
    urlChoice.hidden = false;
  } else if (isPlaylistOnly(url)) {
    withLinkLoading(() => fetchPlaylist(url));
  } else {
    withLinkLoading(() => fetchSingleInfo(url));
  }
}

async function withLinkLoading(fetchLink) {
  showError('');
  preview.hidden = true;
  urlChoice.hidden = true;
  pendingMeta = null;
  setFetchLoading(true);
  try {
    await fetchLink();
  } catch {
    showLinkError({ code: 'network' });
  } finally {
    setFetchLoading(false);
  }
}

// code: [title vi, title en, detail vi, detail en]
const DOWNLOAD_MESSAGES = {
  invalid_link: ['Đây không phải link YouTube', 'This is not a YouTube link', 'Link đúng có dạng youtube.com/watch hoặc youtu.be.', 'Use a youtube.com/watch or youtu.be link.'],
  private: ['Video ở chế độ riêng tư', 'This video is private.', 'Chủ kênh không cho xem nên không tải được.', 'The channel owner does not allow access.'],
  members_only: ['Video chỉ dành cho hội viên kênh', 'This video is for channel members only.', 'Phải tham gia hội viên của kênh mới xem được, nên không tải được.', 'Only paying members of the channel can watch it, so it cannot be downloaded.'],
  removed: ['Video không còn nữa', 'This video is no longer available.', 'Video đã bị gỡ hoặc link bị thiếu chữ.', 'It was removed, or the link is incomplete.'],
  age_restricted: ['Video giới hạn tuổi', 'This video has an age restriction.', 'YouTube bắt đăng nhập mới cho xem nên chưa tải được.', 'YouTube requires a signed-in viewer.'],
  region_blocked: ['Video bị chặn ở khu vực này', 'This video is blocked in this region.', 'Máy chủ không xem được video này.', 'The server cannot watch this video.'],
  live: ['Video đang phát trực tiếp', 'This video is live', 'Đợi buổi phát kết thúc rồi dán lại link.', 'Wait until the live stream ends, then paste the link again.'],
  network: ['Không đọc được link', 'Could not read the link. Try again.', 'Máy chủ không nối được tới YouTube. Thử lại sau ít phút.', 'The server cannot reach YouTube. Try again in a few minutes.'],
  disk_full: ['Ổ lưu nhạc hết chỗ', 'The music drive is full.', 'Lượt tải mới đang tạm dừng. Dọn bớt file hoặc đổi thư mục.', 'New downloads are paused. Free some space or change the folder.'],
  folder_missing: ['Không thấy thư mục lưu nhạc', 'The music folder is unavailable.', 'Ổ đĩa có thể đã bị rút. Thư viện vẫn còn, cắm lại là nghe được.', 'The drive may be unplugged. Your library is kept. Reconnect it to listen again.'],
  genre_missing: ['Thư mục này không còn nữa', 'This folder no longer exists.', 'Tải lại trang rồi chọn thư mục khác.', 'Reload the page and choose another folder.'],
  missing_ffmpeg: ['Máy chủ thiếu ffmpeg', 'ffmpeg not found', 'Chưa đổi được sang MP3 cho tới khi cài xong ffmpeg.', 'MP3 is unavailable until ffmpeg is installed.'],
  missing_ytdlp: ['Máy chủ thiếu yt-dlp', 'yt-dlp not found', 'Chưa tải được bài mới cho tới khi có yt-dlp.', 'New downloads need yt-dlp.'],
};
const localized = pair => pair[document.documentElement.lang === 'vi' ? 0 : 1];

function downloadMessage(result) {
  const code = result.code || result.errorCode;
  const message = DOWNLOAD_MESSAGES[code];
  return message ? localized(message) : code ? t('music.link_error') : result.error;
}

function downloadDetail(code) {
  const message = DOWNLOAD_MESSAGES[code];
  return message ? localized(message.slice(2)) : '';
}

async function fetchSingleInfo(url) {
  const res = await api('POST', '/api/info', { url }, AbortSignal.timeout(65000));
  if (res.error || res.isLive) { showLinkError(res.error ? res : { code: 'live' }); return; }
  pendingMeta = res;
  showPreview(res);
}

async function fetchPlaylist(url) {
  const res = await api('POST', '/api/playlist', { url }, AbortSignal.timeout(65000));
  if (res.error) { showLinkError(res); return; }
  playlistItems = res;
  openPlaylistModal(res);
}

function setFetchLoading(on) {
  btnFetch.disabled = on;
  urlInput.readOnly = on;
  linkLoading.hidden = !on;
}

function showPreview(meta) {
  const owned = !!meta.alreadyExists;
  previewThumb.hidden = !meta.thumbnailUrl;
  previewThumb.src = meta.thumbnailUrl || '';
  previewTitle.textContent = meta.title || meta.webpageUrl || '';
  document.getElementById('preview-channel').textContent = owned ? t('link.owned') : meta.channel || '';
  document.getElementById('preview-owned').hidden = !owned;
  document.getElementById('fq-chips').hidden = btnDownload.hidden = owned;
  renderFQChips('fq-chips', fqSelections['fq-chips']);
  renderFolderChoice();
  if (owned) document.getElementById('folder-line').hidden = true;
  preview.hidden = false;
}
previewThumb.addEventListener('error', () => { previewThumb.hidden = true; });

for (const [id, name] of [['btn-play-owned', 'ytu:play-video'], ['btn-version-owned', 'ytu:edit-video']]) {
  document.getElementById(id).addEventListener('click', () => {
    const video = pendingMeta.id;
    clearLibraryInput();
    document.dispatchEvent(new CustomEvent(name, { detail: video }));
  });
}

btnCancelPrev.addEventListener('click', clearLibraryInput);

// ============================================================
// Download single
// ============================================================
btnDownload.addEventListener('click', async () => {
  if (!pendingMeta) return;
  btnDownload.disabled = true;
  const fq = getFQ('fq-chips');
  const res = await api('POST', '/api/download', {
    url:          pendingMeta.webpageUrl || downloadURL(urlInput.value),
    format:       fq.format,
    quality:      fq.quality,
    folder:       chosenFolder(),
    title:        pendingMeta.title,
    artist:       pendingMeta.channel,
    seconds:      pendingMeta.duration,
    thumbnailUrl: pendingMeta.thumbnailUrl,
  }).catch(() => ({ error: t('music.link_error') }));
  btnDownload.disabled = false;
  if (res.error) { showLinkError(res); return; }
  clearLibraryInput();
  showToast(t('link.queued'), 'success', { detail: res.title || '', action: t('nav.history'), invoke: toast => { toast.remove(); switchTab('history'); } });
  jobs.unshift(res);
  renderJobs();
  connectWS(res.id);
});

// ============================================================
// Playlist modal
// ============================================================
function openPlaylistModal(items) {
  renderFQChips('fq-chips-playlist', fqSelections['fq-chips-playlist']);
  renderFolderChoice('-playlist');
  playlistItems$.replaceChildren(...items.map((item, index) => {
    const row = document.createElement('div');
    const choice = document.createElement('label');
    const input = document.createElement('input');
    const box = uiTick(input);
    const words = document.createElement('div');
    const title = document.createElement('b');
    const problem = item.errorCode ? downloadMessage(item) : item.alreadyExists ? t('link.owned') : '';
    row.className = 'br';
    input.className = 'pl-chk';
    input.dataset.index = index;
    input.disabled = !!problem;
    input.checked = !problem;
    input.addEventListener('change', updatePlaylistChoice);
    title.textContent = item.title || item.id;
    words.append(title);
    if (problem) {
      const reason = document.createElement('span');
      reason.className = item.errorCode ? 'mu bad-t' : 'mu';
      reason.textContent = problem;
      words.append(reason);
    }
    choice.append(box);
    if (item.thumbnail) {
      const image = document.createElement('img');
      image.className = 'old';
      image.alt = '';
      image.loading = 'lazy';
      image.addEventListener('error', () => image.remove());
      image.src = item.thumbnail;
      choice.append(image);
    }
    choice.append(words);
    row.append(choice);
    return row;
  }));
  const big = items.length > 50;
  playlistWarn.hidden = !big;
  if (big) playlistWarn.textContent = t('playlist.warning', { n: items.length });
  updatePlaylistChoice();
  if (!playlistModal.open) playlistModal.showModal();
}

function updatePlaylistChoice() {
  const choices = [...document.querySelectorAll('.pl-chk:not(:disabled)')];
  const count = choices.filter(input => input.checked).length;
  chkSelectAll.checked = count > 0 && count === choices.length;
  chkSelectAll.indeterminate = count > 0 && count < choices.length;
  playlistCount.textContent = t('playlist.selected', { n: count, total: playlistItems.length });
  btnDlPlaylist.disabled = !count;
}

// Clicking beside any dialog closes it.
document.addEventListener('click', event => {
  if (event.target.matches('dialog[open]')) event.target.close();
});
btnClosePl.addEventListener('click', () => playlistModal.close());
playlistModal.addEventListener('close', () => urlInput.focus({ preventScroll: true }));
chkSelectAll.addEventListener('change', () => {
  document.querySelectorAll('.pl-chk:not(:disabled)').forEach(c => { c.checked = chkSelectAll.checked; });
  updatePlaylistChoice();
});

btnDlPlaylist.addEventListener('click', async () => {
  const checked = [...document.querySelectorAll('.pl-chk:checked')].map(c => parseInt(c.dataset.index));
  btnDlPlaylist.disabled = true;
  const fq = getFQ('fq-chips-playlist');
  const failed = [];
  for (const idx of checked) {
    const item = playlistItems[idx];
    const res = await api('POST', '/api/download', {
      url: item.url, format: fq.format, quality: fq.quality, folder: chosenFolder('-playlist'),
      title: item.title, thumbnailUrl: item.thumbnail,
    }).catch(() => ({ error: t('music.link_error') }));
    if (res.error) failed.push(`${item.title || item.url}: ${res.error}`);
    else { jobs.unshift(res); connectWS(res.id); }
  }
  btnDlPlaylist.disabled = false;
  playlistModal.close();
  clearLibraryInput();
  if (failed.length) showError(t('link.some_failed', { n: failed.length }), failed.join('\n'));
  renderJobs();
});

// ============================================================
// WebSocket per job
// ============================================================
const wsMap = {};

function connectWS(jobId) {
  if (wsMap[jobId]) return;
  const ws = new WebSocket(`/ws/${jobId}`);
  wsMap[jobId] = ws;
  ws.onmessage = (e) => {
    const msg = JSON.parse(e.data);
    const job = jobs.find(j => j.id === jobId);
    if (!job) return;
    if (msg.type === 'progress') {
      job.progress = msg.percent; job.speed = msg.speed;
      job.eta = msg.eta; job.status = 'running'; job.phase = msg.phase || 'downloading';
    } else if (msg.type === 'done') {
      job.status = 'done'; job.phase = 'done'; job.progress = 100;
      job.outputPath = msg.outputPath; job.fileSize = msg.fileSize || 0;
      document.dispatchEvent(new Event('ytu:download-complete'));
      ws.close();
    } else if (msg.type === 'error') {
      job.status = 'error'; job.phase = msg.phase || 'failed';
      job.error = msg.message; job.errorCode = msg.errorCode || msg.code; job.errorDetail = msg.errorDetail; job.retryable = msg.retryable; ws.close();
    } else if (msg.type === 'state' || msg.type === 'status') {
      job.status = msg.status; job.phase = msg.phase;
      if (msg.type === 'state') {
        job.progress = msg.percent; job.speed = msg.speed; job.eta = msg.eta;
        job.error = msg.error; job.errorCode = msg.errorCode; job.errorDetail = msg.errorDetail; job.retryable = msg.retryable;
        job.outputPath = msg.outputPath; job.fileSize = msg.fileSize;
        if (job.status === 'done') document.dispatchEvent(new Event('ytu:download-complete'));
      }
      if (!['pending', 'running'].includes(job.status)) ws.close();
    }
    updateJobCard(job);
  };
  ws.onclose = () => {
    delete wsMap[jobId];
    const state = jobs.find(job => job.id === jobId);
    if (state && ['pending', 'running'].includes(state.status)) setTimeout(refreshJobs, 2000);
  };
}

// ============================================================
// Render Jobs
// ============================================================
function renderJobs() {
  jobList.innerHTML = jobs.map(jobCardHTML).join('');
  attachJobButtons();
}

function updateJobCard(job) {
  const card = document.getElementById('card-' + job.id);
  if (!card) { renderJobs(); return; }
  card.outerHTML = jobCardHTML(job);
  attachJobButtons();
}

function attachJobButtons() {
  const wire = (name, run) => document.querySelectorAll('.btn-' + name + '-job').forEach(button => {
    button.onclick = async () => {
      button.disabled = true;
      try { await run(button); }
      catch { showToast(t('design.save_error'), 'error'); }
      button.disabled = false;
    };
  });
  const call = async (method, url) => {
    const result = await api(method, url);
    if (result.error) throw Error(result.error);
    return result;
  };
  wire('delete', async button => {
    await call('DELETE', '/api/history/' + encodeURIComponent(button.dataset.jobid));
    await refreshJobs();
  });
  wire('retry', async button => {
    const res = await api('POST', `/api/jobs/${button.dataset.jobid}/retry`);
    if (res.error) { showToast(downloadMessage(res), 'error', { detail: downloadDetail(res.code) }); return; }
    const index = jobs.findIndex(job => job.id === res.id);
    if (index >= 0) jobs[index] = res;
    updateJobCard(res);
    connectWS(res.id);
  });
  wire('copy', async button => {
    try { await navigator.clipboard.writeText(button.dataset.url); showToast(t('job.copied')); }
    catch { showToast(t('job.copy_link'), 'error', { detail: button.dataset.url }); }
  });
  wire('cancel', async button => {
    await call('DELETE', '/api/jobs/' + button.dataset.jobid);
    const job = jobs.find(item => item.id === button.dataset.jobid);
    if (job) { job.status = 'cancelled'; updateJobCard(job); }
  });
}

function versionLabel(item) {
  const option = FORMAT_OPTIONS.find(o => o.format === item.format && o.quality === item.quality);
  return option ? t(option.i18n).replace(' · ', ' ') : [(item.format || '').toUpperCase(), item.quality].filter(Boolean).join(' ');
}

function rowHTML(item, id, status, tone, bar, actions) {
  return `
  <div class="row job ${escHtml(item.status || 'done')}" ${id ? `id="card-${escHtml(id)}"` : ''}>
    <div class="th art">${iconHTML('disc', 20)}${item.thumbnailUrl ? `<img src="${escHtml(item.thumbnailUrl)}" alt="" loading="lazy" onerror="this.remove()"/>` : ''}</div>
    <div class="nm">
      <b title="${escHtml(item.title || item.url)}">${escHtml(item.title || item.url)}</b>
      <span class="${tone}">${escHtml(status)}</span>
      ${item.status === 'error' && item.errorDetail ? `<details class="raw"><summary>${t('link.raw_error')}</summary><pre>${escHtml(item.errorDetail)}</pre></details>` : ''}
      ${bar === undefined ? '' : `<div class="bar8"><i style="width:${bar}%"></i></div>`}
    </div>
    ${actions}
  </div>`;
}

const iconHTML = (name, size) => `<svg class="icon" width="${size}" height="${size}" aria-hidden="true"><use href="#i-${name}"/></svg>`;

function jobCardHTML(job) {
  const busy = job.status === 'pending' || job.status === 'running';
  const percent = Math.round(job.progress || 0);
  const version = versionLabel(job);
  const status = {
    pending: () => t('status.pending') + ', ' + version,
    running: () => job.phase === 'converting' ? t('design.converting') : [t('job.downloading', { n: percent }), version, job.speed, job.eta && 'ETA ' + job.eta].filter(Boolean).join(', '),
    done: () => [t('status.done'), version, formatBytes(job.fileSize), formatDate(job.completedAt)].filter(Boolean).join(', '),
    error: () => downloadMessage(job) || t('status.error'),
    cancelled: () => t('status.cancelled'),
  }[job.status]?.() ?? job.status;
  const button = (name, label) => `<button type="button" class="gh sm btn-${name}-job" data-jobid="${escHtml(job.id)}" aria-label="${escHtml(label + ' ' + (job.title || job.url))}">${label}</button>`;
  const action = busy ? button('cancel', t('add.cancel'))
    : job.status === 'cancelled' ? button('retry', t('job.redownload'))
      : job.status === 'error' ? job.retryable === false ? button('delete', t('design.remove_job')) : button('retry', t('job.retry')) : '';
  return rowHTML(job, job.id, status, job.status === 'error' ? 'bad-t' : 'mu', busy ? percent : undefined, copyButton(job) + action);
}

function copyButton(item) {
  return `<button type="button" class="ib btn-copy-job" data-url="${escHtml(item.url)}" title="${t('job.copy_link')}" aria-label="${escHtml(t('job.copy_link') + ' ' + (item.title || ''))}">${iconHTML('paste', 18)}</button>`;
}

// ============================================================
// History
// ============================================================
async function loadHistory() {
  const res = await api('GET', '/api/history');
  if (Array.isArray(res)) { historyItems = res.filter(item => !jobs.some(job => job.id === item.id)); renderHistory(); }
}

function renderHistory() {
  btnClearHist.hidden = ![...jobs, ...historyItems].some(job => ['done', 'error', 'cancelled'].includes(job.status) || !job.status);
  if (!historyItems.length) {
    historyList.innerHTML = jobs.length ? '' : `<div class="none"><p class="mu">${t('history.empty')}</p>
      <button type="button" class="go">${iconHTML('paste', 18)}${t('design.paste')}</button></div>`;
    historyList.querySelector('button')?.addEventListener('click', () => {
      switchTab('library');
      pasteFromClipboard();
    });
    return;
  }
  historyList.innerHTML = historyItems.map(item =>
    jobCardHTML({ ...item, status: item.status || 'done', retryable: false })).join('');
  attachJobButtons();
}

// Two-click confirm instead of native confirm(): first click arms, second clears.
btnClearHist.addEventListener('click', async () => {
  if (!btnClearHist.dataset.armed) {
    btnClearHist.dataset.armed = '1';
    btnClearHist.lastElementChild.textContent = t('history.confirm_clear');
    setTimeout(() => { delete btnClearHist.dataset.armed; btnClearHist.lastElementChild.textContent = t('history.clear'); }, 3000);
    return;
  }
  delete btnClearHist.dataset.armed;
  btnClearHist.lastElementChild.textContent = t('history.clear');
  const result = await api('DELETE', '/api/history');
  if (result.error) { showToast(t('design.save_error'), 'error'); return; }
  await refreshJobs();
  await loadHistory();
});

// ============================================================
// Settings
// ============================================================
const sConcurrency   = document.getElementById('s-concurrency');
const sEmbedThumb    = document.getElementById('s-embed-thumbnail');
const siPort         = document.getElementById('si-port');
const siYtdlp        = document.getElementById('si-ytdlp');
const siFfmpeg       = document.getElementById('si-ffmpeg');
const dirPathText    = document.getElementById('dir-path-text');
const logdirPathText = document.getElementById('logdir-path-text');
const sLanguage      = uiSelect(document.getElementById('s-language'), {
  icon: 'language', value: 'vi', options: [['vi', 'Tiếng Việt'], ['en', 'English']], change: changeLanguage,
});
const sLogRetention  = document.getElementById('s-log-retention');

const folderDialog = document.getElementById('folder-dialog');
const folderPath = document.getElementById('folder-path');
const folderChildren = document.getElementById('folder-children');
const folderMessage = document.getElementById('folder-message');
const folderUp = document.getElementById('folder-up');
const folderUse = document.getElementById('folder-use');
const folderMove = document.getElementById('folder-move');
let folderKind;
let folderResult;
let folderRequest = 0;
let folderTimer;

function folderSay(message, bad = false) {
  folderMessage.textContent = message;
  folderMessage.className = bad ? 'warn' : 'mu';
}

// The server may show a friendlier host path than the container path it uses.
function serverPath(shown) {
  if (!folderResult) return shown;
  const suffix = folderResult.relative === '.' ? '' : '/' + folderResult.relative;
  const root = folderResult.displayPath.slice(0, folderResult.displayPath.length - suffix.length);
  if (shown !== root && !shown.startsWith(root + '/')) return shown;
  return folderResult.path.slice(0, folderResult.path.length - suffix.length) + shown.slice(root.length);
}

async function checkFolder(request) {
  const probe = await api('POST', '/api/folders/check', { kind: folderKind, path: serverPath(folderPath.value.trim()) });
  if (request !== folderRequest || !folderDialog.open) return;
  folderUse.disabled = !probe.writable;
  if (probe.writable) folderSay(t('settings.folder_writable'));
  else folderSay(probe.code ? downloadMessage(probe) : probe.error || t('settings.folder_error'), true);
}

async function readFolders(relative) {
  const request = ++folderRequest;
  clearTimeout(folderTimer);
  const query = new URLSearchParams({ kind: folderKind, path: relative });
  folderUse.disabled = folderUp.disabled = true;
  folderSay(t('music.loading'));
  try {
    const result = await api('GET', '/api/folders?' + query);
    if (request !== folderRequest || !folderDialog.open) return;
    if (result.error) throw new Error(result.error);
    folderResult = result;
    folderPath.value = result.displayPath;
    folderUp.disabled = result.relative === '.';
    folderChildren.replaceChildren(...result.directories.map(directory => {
      const button = document.createElement('button');
      button.type = 'button';
      button.append(uiIcon('folder', 16), directory);
      button.addEventListener('click', () => readFolders(result.relative === '.' ? directory : result.relative + '/' + directory));
      return button;
    }));
    if (!result.directories.length) {
      const empty = document.createElement('p');
      empty.className = 'mu';
      empty.textContent = t('settings.folder_empty');
      folderChildren.append(empty);
    }
    await checkFolder(request);
  } catch {
    if (request !== folderRequest) return;
    folderResult = null;
    folderChildren.replaceChildren();
    folderSay(t('settings.folder_error'), true);
    folderUp.disabled = relative === '.';
  }
}

folderPath.addEventListener('input', () => {
  const request = ++folderRequest;
  folderUse.disabled = true;
  clearTimeout(folderTimer);
  folderTimer = setTimeout(() => checkFolder(request).catch(() => folderSay(t('settings.folder_error'), true)), 350);
});

function openFolders(kind) {
  folderKind = kind;
  folderMove.checked = false;
  document.getElementById('folder-dialog-title').textContent = t(kind === 'logs' ? 'settings.log_dir' : 'settings.music_dir');
  document.getElementById('folder-move-option').hidden = kind !== 'downloads';
  folderResult = null;
  folderPath.value = '';
  folderChildren.replaceChildren();
  folderDialog.showModal();
  readFolders('');
}

document.getElementById('btn-change-dir').addEventListener('click', () => openFolders('downloads'));
document.getElementById('btn-change-logdir').addEventListener('click', () => openFolders('logs'));
document.getElementById('folder-cancel').addEventListener('click', () => folderDialog.close());
folderUp.addEventListener('click', () => {
  const parent = folderResult?.relative.split('/').slice(0, -1).join('/');
  readFolders(parent || '.');
});

folderUse.addEventListener('click', async () => {
  const logs = folderKind === 'logs';
  const path = serverPath(folderPath.value.trim());
  const moveMusic = !logs && folderMove.checked;
  folderUse.disabled = true;
  try {
    const result = await api('POST', '/api/settings', logs ? { logDir: path } : { outputDir: path, ...(moveMusic && { moveMusic }) });
    if (result.error) { folderSay(result.error, true); return; }
    if (logs) logdirPathText.textContent = result.logDir;
    else {
      dirPathText.textContent = result.outputDisplayPath || result.outputDir;
      document.dispatchEvent(new Event('ytu:songs-changed'));
    }
    folderDialog.close();
    showToast(result.moveRetained ? t('settings.move_retained', { n: result.moveRetained }) : t(logs ? 'settings.log_dir_applied' : 'settings.dir_applied'));
  } catch {
    folderSay(t('settings.folder_error'), true);
  } finally {
    folderUse.disabled = false;
  }
});

function showTool(element, name, found) {
  element.className = 'val ' + (found ? 'on' : 'bad-t');
  element.replaceChildren(uiIcon(found ? 'check' : 'warning', found ? 18 : 16), found ? name : t('sys.missing', { name }));
}

async function loadSettings() {
  const res = await api('GET', '/api/settings');
  if (res.error) return;

  dirPathText.textContent     = res.outputDisplayPath || res.outputDir || '—';
  logdirPathText.textContent  = res.logDir || '—';
  sConcurrency.value          = sConcurrency.dataset.saved = res.maxConcurrent || 3;
  sLogRetention.value         = sLogRetention.dataset.saved = res.logRetentionDays || 15;

  const availableDefault = FORMAT_OPTIONS.find(o => o.format === res.defaultFormat && o.quality === res.defaultQuality && (converterAvailable || o.group === 'video'));
  const defId = availableDefault?.id || (converterAvailable ? 'mp3-128k' : 'mp4-best');
  fqSelections['fq-chips-default'] = defId;
  renderFQChips('fq-chips-default', defId);

  siPort.textContent = t('sys.port') + ' ' + (res.port || '—');
  showTool(siYtdlp, 'yt-dlp', res.hasYtdlp);
  showTool(siFfmpeg, 'ffmpeg', res.hasFFmpeg);
  sEmbedThumb.disabled = !res.hasFFmpeg;
  sEmbedThumb.checked = !!(res.hasFFmpeg && res.embedThumbnail);
}

// ---- Auto-save helpers ----
async function saveSetting(payload, toastMsg) {
  let res;
  try { res = await api('POST', '/api/settings', payload); }
  catch { showToast(t('design.save_error'), 'error'); return null; }
  if (res.error) { showToast(res.error, 'error'); return null; }
  if (toastMsg) showToast(toastMsg);
  return res;
}

document.querySelectorAll('[data-stepper]').forEach(button => {
  button.addEventListener('click', () => {
    const input = document.getElementById(button.dataset.stepper);
    const previous = input.value;
    input.stepUp(Number(button.dataset.step));
    if (input.value !== previous) input.dispatchEvent(new Event('change'));
  });
});

// Concurrent downloads → save on change
sConcurrency.addEventListener('change', async () => {
  const n = Math.max(1, Math.min(10, parseInt(sConcurrency.value) || 1));
  sConcurrency.value = n;
  const res = await saveSetting({ maxConcurrent: n }, t('settings.threads_updated', { n }));
  if (!res) sConcurrency.value = sConcurrency.dataset.saved;
  else sConcurrency.dataset.saved = res.maxConcurrent || n;
});

// Embed thumbnail → save on toggle
sEmbedThumb.addEventListener('change', async () => {
  const checked = sEmbedThumb.checked;
  if (!await saveSetting({ embedThumbnail: checked })) sEmbedThumb.checked = !checked;
});

const languageSwitch = document.getElementById('language-switch');
languageSwitch.addEventListener('click', () => changeLanguage(locale._lang === 'vi' ? 'en' : 'vi'));

async function changeLanguage(language) {
  sLanguage.disabled = languageSwitch.disabled = true;
  try {
    if (await saveSetting({ language })) {
      if (!await loadLocale(language)) throw new Error('Locale unavailable');
      renderJobs();
      renderHistory();
      if (currentTab() === 'settings') await loadSettings();
    }
  } catch {
    showToast(t('preferences.language_error'), 'error');
  } finally {
    sLanguage.value = locale._lang || 'en';
    sLanguage.disabled = languageSwitch.disabled = false;
  }
}

// Log retention → save on change
sLogRetention.addEventListener('change', async () => {
  const n = Math.max(1, Math.min(90, parseInt(sLogRetention.value) || 15));
  sLogRetention.value = n;
  if (!await saveSetting({ logRetentionDays: n }, t('settings.retention_updated', { n }))) sLogRetention.value = sLogRetention.dataset.saved;
  else sLogRetention.dataset.saved = n;
});

// ============================================================
// Init
// ============================================================
async function init() {
  // Load locale first (must happen before any renderFQChips call)
  let settingsRes;
  try { settingsRes = await api('GET', '/api/settings'); }
  catch { await loadLocale('vi'); watchServer(); return; }
  const lang = settingsRes.language || 'en';
  await loadLocale(lang);
  sLanguage.value = locale._lang || 'en';
  converterAvailable = !!settingsRes.hasFFmpeg;
  genres = settingsRes.genres || [];

  // Set default FQ chip from settings
  const defId = converterAvailable ? (FORMAT_OPTIONS.find(o => o.format === settingsRes.defaultFormat && o.quality === settingsRes.defaultQuality)?.id || 'mp3-128k') : 'mp4-best';
  fqSelections['fq-chips'] = defId;
  fqSelections['fq-chips-default'] = defId;
  fqSelections['fq-chips-playlist'] = defId;
  switchTab(currentTab(), false);

  await refreshJobs();
  watchServer();
}

async function refreshJobs() {
  let res;
  try { res = await api('GET', '/api/jobs'); } catch { return; }
  if (Array.isArray(res)) {
    jobs = res;
    renderJobs();
    renderHistory();
    jobs.forEach(j => { if (j.status === 'running' || j.status === 'pending') connectWS(j.id); });
  }
}

document.addEventListener('ytu:jobs-changed', refreshJobs);

let reconnectWait = 2000;
let disconnected = false;
const updateButton = document.getElementById('update-downloader');
const updateStatus = document.getElementById('downloader-update-status');
let serverWatchTimer;

function showDownloaderUpdate(state, error = '') {
  const phase = state?.phase;
  updateButton.disabled = phase === 'updating';
  updateStatus.textContent = error || (phase === 'updating' ? t('design.update_running')
    : phase === 'done' ? t('design.update_done', { version: state.version || '' }).trim()
    : phase === 'failed' ? t('design.update_failed') : '');
  updateStatus.hidden = !updateStatus.textContent;
  updateStatus.classList.toggle('bad-t', Boolean(error || phase === 'failed'));
}

updateButton.addEventListener('click', async () => {
  showDownloaderUpdate({ phase: 'updating' });
  try {
    const result = await api('POST', '/api/download-system/update', {});
    if (result.error || result.code) showDownloaderUpdate(null, downloadMessage(result));
    else {
      showDownloaderUpdate(result);
      clearTimeout(serverWatchTimer);
      watchServer();
    }
  } catch {
    showDownloaderUpdate(null, t('design.save_error'));
  }
});

// One bar per problem at the top of every page.
const barHost = document.getElementById('global-status');
let shownBars = '';
function showBars(codes, canUpdate) {
  const key = codes.join() + canUpdate + locale._lang;
  if (key === shownBars) return;
  shownBars = key;
  barHost.hidden = !codes.length;
  barHost.replaceChildren(...codes.map(code => {
    const bar = document.createElement('div');
    const words = document.createElement('div');
    const title = document.createElement('b');
    const detail = document.createElement('p');
    const action = document.createElement('button');
    bar.className = 'bar';
    bar.setAttribute('role', 'alert');
    title.textContent = code === 'offline' ? t('bar.offline') : downloadMessage({ code });
    detail.textContent = code === 'offline' ? t('bar.offline_detail') : downloadDetail(code);
    words.append(title, detail);
    action.type = 'button';
    action.className = 'gh sm';
    const change = code === 'disk_full', update = code === 'missing_ytdlp' && canUpdate;
    action.textContent = t(change ? 'bar.change_folder' : update ? 'design.update' : code === 'offline' ? 'bar.retry' : 'bar.check');
    action.addEventListener('click', () => {
      if (change) { switchTab('settings'); openFolders('downloads'); }
      else if (update) { switchTab('settings'); updateButton.click(); }
      else { shownBars = ''; clearTimeout(serverWatchTimer); watchServer(); }
    });
    bar.append(uiIcon('warning', 22), words, action);
    return bar;
  }));
}

async function watchServer() {
  try {
    const response = await fetch('/api/download-system', { signal: AbortSignal.timeout(5000) });
    if (!response.ok && response.status !== 404) throw Error('unavailable');
    const system = await response.json().catch(() => ({}));
    showBars([system.storageCode, system.hasFFmpeg === false && 'missing_ffmpeg', system.hasYtdlp === false && 'missing_ytdlp'].filter(Boolean), system.canUpdate);
    document.getElementById('downloader-row').hidden = !system.canUpdate;
    showDownloaderUpdate(system.update);
    if (system.hasFFmpeg !== undefined && system.hasFFmpeg !== converterAvailable) {
      converterAvailable = system.hasFFmpeg;
      if (currentTab() === 'settings') loadSettings();
    }
    if (disconnected) {
      disconnected = false;
      await refreshJobs();
      document.dispatchEvent(new Event('ytu:songs-changed'));
    }
    reconnectWait = 2000;
    serverWatchTimer = setTimeout(watchServer, updateButton.disabled ? 2000 : 15000);
  } catch {
    disconnected = true;
    showBars(['offline']);
    serverWatchTimer = setTimeout(watchServer, reconnectWait);
    reconnectWait = Math.min(30000, reconnectWait * 2);
  }
}

// ============================================================
// Helpers
// ============================================================
async function api(method, path, body, signal) {
  const opts = { method, signal, headers: { 'Content-Type': 'application/json' } };
  if (body) opts.body = JSON.stringify(body);
  const res = await fetch(path, opts);
  if (res.status === 204) return {};
  return res.json().catch(() => res.ok ? {} : { error: t('design.save_error') });
}

function escHtml(s) {
  return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;');
}

function formatDate(iso) {
  if (!iso) return '';
  try {
    const d = new Date(iso);
    const p = n => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${p(d.getMonth()+1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
  } catch { return iso; }
}

// Decimal units, like the drive sizes shown by the operating system.
function formatBytes(bytes) {
  if (!bytes) return bytes === 0 ? '0 MB' : '';
  const [size, unit] = bytes < 1e6 ? [bytes / 1e3, 'KB'] : bytes < 1e9 ? [bytes / 1e6, 'MB'] : [bytes / 1e9, 'GB'];
  return size.toLocaleString(document.documentElement.lang, { maximumFractionDigits: size < 100 ? 1 : 0 }) + ' ' + unit;
}

init();
