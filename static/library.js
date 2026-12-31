'use strict';

(() => {
  const get = id => document.getElementById(id);
  const audio = get('library-audio');
  const trackList = get('track-list');
  const search = get('url-input');
  const status = get('track-status');
  const statusText = get('track-status-text');
  const clearSearch = get('track-clear-search');
  const playAll = get('play-library');
  const refresh = get('track-refresh');
  const play = get('player-play');
  const previous = get('player-prev');
  const next = get('player-next');
  const shuffle = get('player-shuffle');
  const repeat = get('player-repeat');
  const seek = get('player-seek');
  const volume = get('player-volume');
  const queuePanel = get('play-queue');
  const queueList = get('play-queue-list');
  const queueToggle = get('queue-toggle');
  const latestTrack = get('latest-track');

  let tracks = [];
  let visibleTracks = [];
  let queue = [];
  let cursor = -1;
  let view = 'library';
  let loadState = 'loading';
  let loading = false;
  let shuffled = false;
  let restored = false;
  let priorityCount = 0;
  let saveSecond = -1;
  let favorites = new Set();
  const sortOptions = () => [['recent', t('music.recent')], ['title', t('music.title_sort')]];
  // The first folder of a track is its genre.
  const genreOf = track => track.file.includes('/') ? track.file.split('/')[0] : '';
  const genre = uiSelect(get('track-genre'), { value: '*', change: renderTracks });
  const sort = uiSelect(get('track-sort'), { value: 'recent', change: renderTracks });

  try {
    const saved = JSON.parse(localStorage.getItem('ytu.favorites') || '[]');
    if (Array.isArray(saved)) favorites = new Set(saved);
    shuffled = localStorage.getItem('ytu.shuffle') === 'true';
    audio.loop = localStorage.getItem('ytu.repeat') === 'true';
    const savedVolume = localStorage.getItem('ytu.volume');
    if (savedVolume !== null && Number(savedVolume) >= 0 && Number(savedVolume) <= 1) {
      audio.volume = Number(savedVolume);
    }
  } catch {}
  volume.value = audio.volume;
  press(shuffle, shuffled);
  press(repeat, audio.loop);

  function press(button, on) {
    button.setAttribute('aria-pressed', String(on));
    button.classList.toggle('on', on);
  }

  function setCover(container, track, lazy = false) {
    const url = track?.coverUrl || (track ? '/api/artwork?' + new URLSearchParams({ file: track.file, v: track.addedAt }) : '');
    if ((container.dataset.cover || '') === url) return;
    container.dataset.cover = url;
    container.querySelector('img')?.remove();
    if (!url) return;

    const image = document.createElement('img');
    image.alt = '';
    image.decoding = 'async';
    image.loading = lazy ? 'lazy' : 'eager';
    image.addEventListener('error', () => image.remove(), { once: true });
    image.src = url;
    container.append(image);
  }

  function control(name, label, action, size = 22) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'ib';
    button.setAttribute('aria-label', label);
    button.title = label;
    button.append(uiIcon(name, size));
    button.addEventListener('click', action);
    return button;
  }

  function normalize(text) {
    return text.normalize('NFD').replace(/\p{M}/gu, '').toLocaleLowerCase().replace(/đ/g, 'd');
  }

  const isLiked = track => track.id ? !!track.liked : favorites.has(track.file);

  function renderTracks() {
    const query = downloadURL(search.value) ? '' : normalize(search.value.trim());
    const genres = [...new Set(tracks.map(genreOf))].filter(Boolean).sort((a, b) => a.localeCompare(b));
    if (genre.value && genre.value !== '*' && !genres.includes(genre.value)) genre.value = '*';
    genre.update({ label: t('music.genre'), options: [['*', t('music.all_genres')], ...genres.map(name => [name, name]), ['', t('music.unsorted')]] });
    const filtered = view === 'library' && genres.length && genre.value !== '*';
    const matches = tracks.filter(track => (!filtered || genreOf(track) === genre.value) && normalize(track.title + ' ' + (track.artist || '')).includes(query));
    if (sort.value === 'title') matches.sort((a, b) => a.title.localeCompare(b.title, undefined, { numeric: true }));
    const ready = loadState === 'ready';
    const favoritesView = view === 'favorites';
    const liked = tracks.filter(isLiked);
    // An empty favorites page offers the library so there is something to like.
    const suggesting = favoritesView && ready && !liked.length;
    visibleTracks = favoritesView && !suggesting ? matches.filter(isLiked) : matches;
    const empty = ready && !tracks.length;
    get('library-empty').hidden = !empty || favoritesView;
    get('library-layout').hidden = empty && !favoritesView;
    get('track-heading').textContent = t(favoritesView ? 'music.favorites' : 'music.library');
    get('track-genre').hidden = favoritesView || !ready || !genres.length;
    get('arrange').hidden = favoritesView || !tracks.some(item => item.id);
    get('track-sort').hidden = refresh.hidden = favoritesView || !ready && loadState !== 'error';
    get('bulk-cover').hidden = favoritesView || !tracks.some(item => item.id);
    const count = suggesting ? 0 : visibleTracks.length;
    get('track-count').textContent = ready ? t(count === 1 ? 'music.count_one' : 'music.count', { count }) : '';
    playAll.disabled = !visibleTracks.length;
    play.disabled = cursor < 0 && !visibleTracks.length && !queue.length;
    clearSearch.hidden = !(ready && query && !visibleTracks.length);
    status.hidden = ready && visibleTracks.length > 0 && !suggesting;
    statusText.textContent = !ready ? t('music.' + loadState) : !visibleTracks.length && query ? t('music.no_results', { query: search.value.trim() })
      : filtered ? t('music.no_genre_tracks') : t(tracks.length ? 'music.no_favorites' : 'empty.detail');

    trackList.replaceChildren(...visibleTracks.map(trackRow));
    markCurrentTrack();
  }

  function trackRow(track, index) {
    const row = document.createElement('li');
    row.className = 'track-row row' + (track.fileMissing ? ' row-missing' : '');
    const start = () => startQueue(visibleTracks, index);
    const artwork = document.createElement('button');
    artwork.type = 'button';
    artwork.className = 'track-art th art';
    artwork.setAttribute('aria-label', t('music.play') + ' ' + track.title);
    artwork.append(uiIcon('disc', 20));
    artwork.addEventListener('click', start);
    setCover(artwork, track, true);
    const playTrack = document.createElement('button');
    playTrack.type = 'button';
    playTrack.className = 'track-main nm';
    const title = document.createElement('b');
    title.className = 'track-name';
    title.textContent = track.title;
    const artist = document.createElement('span');
    artist.className = 'track-artist ' + (track.fileMissing ? 'bad-t' : 'mu');
    artist.textContent = track.fileMissing ? t('design.missing') : track.artist || '';
    playTrack.append(title, artist);
    playTrack.addEventListener('click', start);

    const format = document.createElement('button');
    const version = (track.format || '').toUpperCase() + (track.current?.quality ? ' ' + track.current.quality.replace(/k$/, '') : '');
    format.type = 'button';
    format.className = 'track-format kind' + (track.fileMissing ? ' bad' : '');
    format.textContent = track.fileMissing ? t('job.redownload') : version;
    format.setAttribute('aria-label', t('design.redownload', { title: track.title, version }));
    format.disabled = !track.id;
    format.addEventListener('click', () => songActions.open(track, 'version'));
    const favorite = control('heart', t('music.favorite') + ' ' + track.title, async () => {
      const next = !isLiked(track);
      if (track.id) {
        favorite.disabled = true;
        try {
          const result = await api('PATCH', '/api/songs/' + encodeURIComponent(track.id), { liked: next });
          if (result.error) throw Error(result.error);
          track.liked = next;
        } catch { showToast(t('design.save_error'), 'error'); }
        finally { favorite.disabled = false; }
      } else {
        if (next) favorites.add(track.file);
        else favorites.delete(track.file);
        try { localStorage.setItem('ytu.favorites', JSON.stringify([...favorites])); } catch {}
      }
      showLiked();
      if (view === 'favorites') {
        renderTracks();
        (trackList.children[Math.min(index, visibleTracks.length - 1)]?.querySelector('.track-main') || search).focus();
      }
    });
    function showLiked() {
      press(favorite, isLiked(track));
      favorite.classList.toggle('liked', isLiked(track));
    }
    showLiked();
    const add = control('add', t('music.add_queue') + ' ' + track.title, () => {
      queueNext(track);
      const image = artwork.querySelector('img');
      if (image && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
        const from = artwork.getBoundingClientRect();
        const to = queueToggle.getBoundingClientRect();
        const flight = image.cloneNode();
        Object.assign(flight.style, { position: 'fixed', zIndex: 60, pointerEvents: 'none',
          top: from.top + 'px', left: from.left + 'px', width: from.width + 'px', height: from.height + 'px', borderRadius: '7px' });
        document.body.append(flight);
        flight.animate([{transform: 'none'}, {transform: 'translate(' + (to.left - from.left) + 'px,' + (to.top - from.top) + 'px) scale(.3)', opacity: 0}], {duration: 460}).finished.finally(() => flight.remove());
      }
    });
    add.classList.add('addq');
    const more = control('ellipsis', t('design.edit') + ' ' + track.title, () => songActions.open(track, 'cover'), 20);
    more.hidden = !track.id;
    row.dataset.track = track.file;
    const again = control('refresh', t('music.redownload', { title: track.title }), () => songActions.refresh(track, again), 18);
    again.hidden = !track.id;
    row.append(artwork, playTrack, format, again, favorite, add, more);
    return row;
  }

  function queueNext(track) {
    if (track.fileMissing) { showToast(t('design.missing'), 'error'); return; }
    queue.splice(cursor + 1 + priorityCount, 0, track);
    priorityCount++;
    renderPlayer();
    showToast(t('music.queued'), 'success', { detail: track.title });
  }

  async function loadLibrary() {
    if (loading) return;
    loading = true;
    refresh.disabled = true;
    try {
      const result = await api('GET', '/api/library');
      if (!Array.isArray(result)) throw new Error('Library unavailable');
      tracks = result.map(track => {
        const parts = track.artist ? null : /^(.+?)\s*[|｜]\s*([^|｜]+)$/.exec(track.title);
        if (!parts) return track;
        return { ...track, title: parts[1].trim(), artist: parts[2].trim() };
      });
      loadState = 'ready';
      // A song keeps its ID when its folder changes, so the queue follows it.
      const known = new Map(tracks.filter(track => track.id).map(track => [track.id, track]));
      queue = queue.map(track => known.get(track.id) || track);
      document.dispatchEvent(new CustomEvent('ytu:library', { detail: tracks }));
      if (!restored) {
        restored = true;
        try {
          const position = JSON.parse(localStorage.getItem('ytu.position') || 'null');
          const index = tracks.findIndex(track => (track.id || track.file) === position?.track && !track.fileMissing);
          if (index >= 0) {
            queue = tracks.slice();
            playAt(index, false);
            audio.addEventListener('loadedmetadata', () => {
              if (Number.isFinite(position.seconds)) audio.currentTime = Math.min(position.seconds, audio.duration);
            }, { once: true });
          }
        } catch {}
      }
      renderPlayer();
    } catch {
      loadState = 'error';
    } finally {
      loading = false;
      refresh.disabled = false;
      renderTracks();
    }
  }

  function markCurrentTrack() {
    for (const row of trackList.children) {
      const current = row.dataset.track === queue[cursor]?.file;
      row.classList.toggle('cur', current);
      row.querySelector('.track-name').classList.toggle('on', current);
      row.querySelector('.eq')?.remove();
      if (current) {
        const bars = document.createElement('span');
        bars.className = 'eq';
        bars.setAttribute('aria-hidden', 'true');
        bars.append(...Array.from({ length: 4 }, () => document.createElement('i')));
        row.querySelector('.track-art').append(bars);
      }
      if (current) row.setAttribute('aria-current', 'true');
      else row.removeAttribute('aria-current');
    }
  }

  function renderPlayer() {
    document.body.classList.toggle('still', audio.paused);
    const track = queue[cursor];
    const title = get('player-title');
    const format = get('player-format');
    setCover(get('player-art'), track);
    const stageTrack = track || tracks[0];
    latestTrack.hidden = !stageTrack;
    get('stage-cover').hidden = !stageTrack?.id;
    setCover(get('latest-art'), stageTrack);
    setCover(get('vinyl-disc'), stageTrack);
    get('vinyl-disc').classList.toggle('is-playing', !audio.paused);
    get('latest-title').textContent = stageTrack?.title || '';
    get('latest-format').textContent = stageTrack?.artist || '';
    document.querySelector('.arm').classList.toggle('down', !audio.paused);
    title.removeAttribute('data-i18n');
    title.textContent = track?.title || t('music.no_track');
    format.textContent = track?.artist || track?.format.toUpperCase() || '';
    format.hidden = !track;
    play.disabled = !track && !visibleTracks.length && !queue.length;
    play.setAttribute('aria-label', t(audio.paused ? 'music.play' : 'music.pause'));
    play.replaceChildren(uiIcon(audio.paused ? 'play' : 'pause', audio.paused ? 24 : 26));
    previous.disabled = !track;
    next.disabled = cursor + 1 >= queue.length;
    markCurrentTrack();
    renderQueue();
  }

  function renderQueue() {
    const upcoming = queue.slice(cursor + 1);
    get('queue-badge').textContent = priorityCount;
    get('queue-badge').hidden = !priorityCount;
    if (queuePanel.hidden) return;
    get('play-queue-empty').hidden = upcoming.length > 0;
    queueList.replaceChildren(...upcoming.map((track, offset) => {
      const index = cursor + 1 + offset;
      const item = document.createElement('li');
      item.className = 'who';
      const jump = document.createElement('button');
      jump.className = 'queue-track who';
      jump.type = 'button';
      const art = document.createElement('span');
      art.className = 'art player-art';
      art.append(uiIcon('disc', 20));
      setCover(art, track, true);
      const name = document.createElement('span');
      name.textContent = track.title;
      jump.append(art, name);
      jump.addEventListener('click', () => {
        if (playAt(index)) priorityCount = Math.max(0, priorityCount - offset - 1);
        renderQueue();
        queueList.querySelector('button')?.focus();
        if (!queueList.children.length) get('queue-close').focus();
      });
      const remove = control('close', t('music.remove_queue') + ' ' + track.title, () => {
        queue.splice(index, 1);
        if (offset < priorityCount) priorityCount--;
        renderPlayer();
        const remaining = queueList.children[Math.min(offset, queueList.children.length - 1)];
        (remaining?.lastElementChild || get('queue-close')).focus();
      }, 18);
      item.append(jump, remove);
      return item;
    }));
  }

  function startQueue(list, index = 0) {
    if (!list.length) return;
    queue = list.slice();
    priorityCount = 0;
    playAt(index);
  }

  function playAt(index, autoplay = true) {
    if (!queue[index]) return false;
    const track = queue[index];
    if (track.fileMissing) {
      showToast(t('design.cannot_play', { title: track.title }), 'error', { detail: t('design.missing'),
        ...(track.id && { action: t('job.redownload'), invoke: toast => { toast.remove(); songActions.open(track, 'version'); } }) });
      return false;
    }
    cursor = index;
    saveSecond = -1;
    const query = new URLSearchParams({ file: track.file, ...(track.id && { id: track.id }) });
    audio.src = '/api/audio?' + query;
    renderPlayer();
    if (autoplay) resume();
    return true;
  }

  function resume() {
    audio.play().catch(error => {
      if (!['AbortError', 'NotAllowedError'].includes(error.name) && !audio.error) showToast(t('music.play_error'), 'error');
    });
  }

  function advance() {
    let following = cursor + 1;
    while (queue[following]?.fileMissing) {
      following++;
      priorityCount = Math.max(0, priorityCount - 1);
    }
    if (following >= queue.length) return;
    if (priorityCount > 0) priorityCount--;
    else if (shuffled) {
      const available = queue.flatMap((track, index) => index >= following && !track.fileMissing ? [index] : []);
      const random = available[Math.floor(Math.random() * available.length)];
      [queue[following], queue[random]] = [queue[random], queue[following]];
    }
    playAt(following);
  }

  function formatTime(seconds) {
    const total = Math.floor(seconds || 0);
    return Math.floor(total / 60) + ':' + String(total % 60).padStart(2, '0');
  }

  function renderTime() {
    const duration = Number.isFinite(audio.duration) ? audio.duration : 0;
    seek.disabled = duration <= 0;
    seek.max = duration;
    seek.value = audio.currentTime;
    get('player-elapsed').textContent = formatTime(audio.currentTime);
    get('player-duration').textContent = formatTime(duration);
    const integer = Math.floor(audio.currentTime);
    const track = queue[cursor];
    if (duration && track && integer !== saveSecond) {
      saveSecond = integer;
      try { localStorage.setItem('ytu.position', JSON.stringify({ track: track.id || track.file, seconds: integer })); } catch {}
    }
  }

  function setQueueOpen(open) {
    queuePanel.hidden = !open;
    queueToggle.setAttribute('aria-expanded', open);
    renderQueue();
    (open ? get('queue-close') : queueToggle).focus();
  }

  document.addEventListener('ytu:tab', event => {
    const tab = event.detail;
    if (tab !== 'library' && tab !== 'favorites') return;
    view = tab;
    (tab === 'library' ? get('library-layout') : get('tab-favorites')).append(get('library-panel'));
    renderTracks();
    loadLibrary();
  });
  document.addEventListener('ytu:locale', () => {
    sort.update({ label: t('music.sort'), options: sortOptions() });
    renderTracks();
    renderPlayer();
  });
  document.addEventListener('ytu:download-complete', loadLibrary);

  clearSearch.addEventListener('click', clearLibraryInput);
  search.addEventListener('input', renderTracks);
  refresh.addEventListener('click', loadLibrary);
  document.addEventListener('ytu:queue', event => queueNext(event.detail));
  document.addEventListener('ytu:play-video', event => {
    const index = tracks.findIndex(track => track.videoId === event.detail);
    startQueue(tracks, Math.max(0, index));
  });
  document.addEventListener('ytu:edit-video', event => songActions.open(tracks.find(track => track.videoId === event.detail), 'version'));
  document.addEventListener('ytu:songs-changed', loadLibrary);
  document.addEventListener('ytu:song-removed', event => {
    if (queue[cursor]?.id !== event.detail) return;
    audio.pause();
    audio.removeAttribute('src');
    cursor = -1;
    audio.load();
    renderPlayer();
  });
  get('stage-cover').addEventListener('click', () => songActions.open(queue[cursor] || tracks[0], 'cover'));
  get('bulk-cover').addEventListener('click', () => songActions.bulk(tracks.filter(track => track.id && !track.fileMissing)));
  get('arrange').addEventListener('click', () => songActions.arrange());
  const disc = get('vinyl-disc');
  let angle;
  const pointerAngle = event => {
    const box = disc.getBoundingClientRect();
    return Math.atan2(event.clientY - box.top - box.height / 2, event.clientX - box.left - box.width / 2);
  };
  disc.addEventListener('pointerdown', event => {
    if (!audio.duration) return;
    disc.setPointerCapture(event.pointerId);
    angle = pointerAngle(event);
  });
  disc.addEventListener('pointermove', event => {
    if (!disc.hasPointerCapture(event.pointerId)) return;
    const current = pointerAngle(event);
    const change = Math.atan2(Math.sin(current - angle), Math.cos(current - angle));
    audio.currentTime = Math.max(0, Math.min(audio.duration, audio.currentTime + change * 8 / (Math.PI * 2)));
    angle = current;
  });
  playAll.addEventListener('click', () => {
    if (!shuffled) startQueue(visibleTracks);
    else {
      queue = visibleTracks.slice();
      cursor = -1;
      advance();
    }
  });
  play.addEventListener('click', () => {
    if (cursor < 0) {
      if (queue.length) advance();
      else startQueue(visibleTracks);
    } else if (audio.paused) resume();
    else audio.pause();
  });
  previous.addEventListener('click', () => {
    if (cursor > 0 && audio.currentTime <= 4) playAt(cursor - 1);
    else audio.currentTime = 0;
  });
  next.addEventListener('click', advance);
  shuffle.addEventListener('click', () => {
    shuffled = !shuffled;
    press(shuffle, shuffled);
    try { localStorage.setItem('ytu.shuffle', String(shuffled)); } catch {}
  });
  repeat.addEventListener('click', () => {
    audio.loop = !audio.loop;
    press(repeat, audio.loop);
    try { localStorage.setItem('ytu.repeat', String(audio.loop)); } catch {}
  });
  seek.addEventListener('input', () => { audio.currentTime = Number(seek.value); });
  volume.addEventListener('input', () => {
    audio.volume = Number(volume.value);
    try { localStorage.setItem('ytu.volume', volume.value); } catch {}
  });
  queueToggle.addEventListener('click', () => setQueueOpen(queuePanel.hidden));
  get('queue-close').addEventListener('click', () => setQueueOpen(false));
  document.addEventListener('keydown', event => {
    if (event.key === 'Escape' && !queuePanel.hidden) setQueueOpen(false);
  });

  for (const event of ['timeupdate', 'durationchange', 'emptied']) audio.addEventListener(event, renderTime);
  for (const event of ['play', 'pause', 'ended']) audio.addEventListener(event, renderPlayer);
  audio.addEventListener('ended', advance);
  audio.addEventListener('error', () => {
    if (!audio.getAttribute('src')) return;
    showToast(t('music.play_error'), 'error');
    if (queue[cursor + 1] && !audio.loop) advance();
  });
})();
