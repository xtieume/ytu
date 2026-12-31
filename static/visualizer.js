'use strict';

(() => {
  const audio = document.getElementById('library-audio');
  const wave = document.getElementById('waveform');
  const ring = document.getElementById('disc-visualizer');
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  let context, analyser, spectrum, frame, peaks, peakRequest, source;
  let waveWidth = 0, waveHeight = 0;

  function drawWave() {
    const width = wave.clientWidth;
    const height = wave.clientHeight;
    if (!width || !height) return;
    const scale = window.devicePixelRatio || 1;
    if (width !== waveWidth || height !== waveHeight) {
      wave.width = width * scale;
      wave.height = height * scale;
      waveWidth = width;
      waveHeight = height;
    }
    const draw = wave.getContext('2d');
    const light = document.body.classList.contains('light');
    const progress = audio.duration ? audio.currentTime / audio.duration : 0;
    const count = Math.max(1, Math.floor(width / 6));
    draw.setTransform(scale, 0, 0, scale, 0, 0);
    draw.clearRect(0, 0, width, height);
    draw.lineWidth = 3;
    draw.lineCap = 'round';
    for (let index = 0; index < count; index++) {
      const x = 3 + index * 6;
      // A neutral idle wave remains visible until actual peaks are loaded.
      const idle = .2 + .8 * Math.abs(Math.sin(index * .37) * Math.cos(index * .113 + 1.7));
      const amplitude = peaks ? .2 + .8 * peaks[Math.floor(index / count * peaks.length)] : idle;
      const half = Math.min(1, amplitude) * (height - 12) / 2;
      draw.strokeStyle = index / count < progress ? light ? '#1C9A4C' : '#57E481' : light ? 'rgba(6,60,30,.17)' : 'rgba(255,255,255,.27)';
      draw.beginPath();
      draw.moveTo(x, height / 2 - half);
      draw.lineTo(x, height / 2 + half);
      draw.stroke();
    }
  }

  function drawRing() {
    frame = undefined;
    const draw = ring.getContext('2d');
    draw.clearRect(0, 0, ring.width, ring.height);
    if (audio.paused || document.hidden || reduced.matches || !analyser) return;
    analyser.getByteFrequencyData(spectrum);
    const center = ring.width / 2;
    draw.strokeStyle = document.body.classList.contains('light') ? '#8EDCA8' : '#3C8F58';
    draw.lineWidth = 5;
    draw.lineCap = 'round';
    for (let index = 0; index < 84; index++) {
      const angle = index / 84 * Math.PI * 2;
      const energy = spectrum[index] / 255;
      draw.beginPath();
      draw.moveTo(center + Math.cos(angle) * 272, center + Math.sin(angle) * 272);
      draw.lineTo(center + Math.cos(angle) * (275 + energy * 52), center + Math.sin(angle) * (275 + energy * 52));
      draw.stroke();
    }
    frame = requestAnimationFrame(drawRing);
  }

  function refreshRing() {
    if (frame !== undefined) cancelAnimationFrame(frame);
    drawRing();
  }

  audio.addEventListener('play', () => {
    if (!context && window.AudioContext) {
      context = new AudioContext();
      analyser = context.createAnalyser();
      context.createMediaElementSource(audio).connect(analyser).connect(context.destination);
      spectrum = new Uint8Array(analyser.frequencyBinCount);
    }
    context?.resume().catch(() => {});
    refreshRing();
    if (!context || source === audio.currentSrc || !audio.currentSrc) return;
    source = audio.currentSrc;
    peakRequest?.abort();
    peakRequest = new AbortController();
    const { signal } = peakRequest;
    peaks = undefined;
    drawWave();
    fetch(source, { method: 'HEAD', signal }).then(async response => {
      const size = Number(response.headers.get('content-length'));
      if (!response.ok || !size || size > 24 * 1024 * 1024) return;
      const file = await fetch(source, { signal });
      if (!file.ok) return;
      const decoded = await context.decodeAudioData(await file.arrayBuffer());
      if (signal.aborted) return;
      const samples = decoded.getChannelData(0);
      peaks = Array.from({ length: 320 }, (_, index) => {
        const start = Math.floor(index * samples.length / 320);
        const end = Math.floor((index + 1) * samples.length / 320);
        let peak = 0;
        for (let position = start; position < end; position += 4) peak = Math.max(peak, Math.abs(samples[position]));
        return peak;
      });
      drawWave();
    }).catch(() => {});
  });
  audio.addEventListener('emptied', () => {
    peakRequest?.abort();
    source = undefined;
    peaks = undefined;
    drawWave();
  });
  audio.addEventListener('timeupdate', drawWave);
  audio.addEventListener('pause', refreshRing);
  document.addEventListener('visibilitychange', refreshRing);
  reduced.addEventListener('change', refreshRing);
  new ResizeObserver(drawWave).observe(wave);
  new MutationObserver(drawWave).observe(document.body, { attributes: true, attributeFilter: ['class'] });
})();
