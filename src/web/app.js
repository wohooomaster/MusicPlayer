'use strict';

const $ = (id) => document.getElementById(id);
const audio = $('audio');

const STATE = {
  cfg: { musicDir: '', lyricsDir: '', volume: 0.8, mode: 'order', lastTrack: '', lastPos: 0 },
  tracks: [],
  view: [],
  queue: [],
  current: null,
  scanning: false,
  pollTimer: null,
  pendingSeek: 0,
  lines: [],
  lineEls: [],
  activeLine: -1,
  seeking: false,
};

const MODE_LABEL = { order: '顺序', single: '单曲', shuffle: '随机' };
const MODE_TITLE = { order: '顺序播放', single: '单曲循环', shuffle: '随机播放' };

let lyricToken = 0;
let lastPct = -1;
let toastTimer = null;

document.addEventListener('DOMContentLoaded', init);

async function init() {
  bindEvents();
  setMode(STATE.cfg.mode);
  try {
    const data = await api('/api/state');
    applyState(data, true);
  } catch (err) {
    toast('无法连接本地服务，请重新启动播放器');
  }
  requestAnimationFrame(tick);
  setInterval(saveProgress, 8000);
  window.addEventListener('beforeunload', saveProgress);
}

async function api(url, body) {
  const opt = { cache: 'no-store' };
  if (body !== undefined) {
    opt.method = 'POST';
    opt.headers = { 'Content-Type': 'application/json' };
    opt.body = JSON.stringify(body);
  }
  const res = await fetch(url, opt);
  if (!res.ok) throw new Error('HTTP ' + res.status);
  return res.json();
}

/* ---------------- 状态同步 ---------------- */

function applyState(data, initial) {
  if (data.config) Object.assign(STATE.cfg, data.config);
  STATE.tracks = Array.isArray(data.tracks) ? data.tracks : [];
  STATE.scanning = !!data.scanning;
  renderFolders();
  $('trackCount').textContent = STATE.tracks.length;
  renderLibrary();
  if (initial) {
    applyVolume(STATE.cfg.volume);
    setMode(STATE.cfg.mode);
    restoreLast();
  }
  if (STATE.scanning) startPolling();
}

function renderFolders() {
  const music = $('musicDirText');
  const lyrics = $('lyricsDirText');
  music.textContent = (STATE.cfg.musicDir || '未设置') + (STATE.scanning ? '（扫描中…）' : '');
  music.title = STATE.cfg.musicDir || '';
  lyrics.textContent = STATE.cfg.lyricsDir || '未设置';
  lyrics.title = STATE.cfg.lyricsDir || '';
}

function startPolling() {
  if (STATE.pollTimer) return;
  STATE.pollTimer = setInterval(pollOnce, 1000);
}

async function pollOnce() {
  try {
    const data = await api('/api/state');
    const wasScanning = STATE.scanning;
    if (data.config) Object.assign(STATE.cfg, data.config);
    STATE.tracks = Array.isArray(data.tracks) ? data.tracks : [];
    STATE.scanning = !!data.scanning;
    if (STATE.current) {
      const again = STATE.tracks.find((t) => t.id === STATE.current.id);
      if (again) STATE.current = again;
    }
    renderFolders();
    $('trackCount').textContent = STATE.tracks.length;
    renderLibrary();
    if (!STATE.scanning) {
      clearInterval(STATE.pollTimer);
      STATE.pollTimer = null;
      if (!STATE.current && STATE.cfg.lastTrack) restoreLast();
      if (wasScanning) toast('音乐库已更新，共 ' + STATE.tracks.length + ' 首');
    }
  } catch (err) {
    /* 下一轮再试 */
  }
}

/* ---------------- 音乐库 ---------------- */

function trackById(id) {
  return STATE.tracks.find((t) => t.id === id) || null;
}

function renderLibrary() {
  const keyword = ($('search').value || '').trim().toLowerCase();
  STATE.view = STATE.tracks.filter((t) => {
    if (!keyword) return true;
    const text = [t.title, t.artist, t.album, t.file].join(' ').toLowerCase();
    return text.includes(keyword);
  });
  const list = $('libraryList');
  list.textContent = '';
  $('libraryEmpty').style.display = STATE.tracks.length ? 'none' : 'flex';
  const frag = document.createDocumentFragment();
  STATE.view.forEach((t, i) => {
    const row = document.createElement('div');
    const isCurrent = STATE.current && STATE.current.id === t.id;
    row.className = 'track' + (isCurrent ? ' playing' : '');
    row.dataset.id = t.id;

    const idx = document.createElement('span');
    idx.className = 'idx';
    idx.dataset.i = String(i + 1);
    idx.textContent = isCurrent ? '♪' : String(i + 1);

    const meta = document.createElement('span');
    meta.className = 'meta';
    const title = document.createElement('span');
    title.className = 't';
    title.textContent = t.title;
    const sub = document.createElement('span');
    sub.className = 'a';
    sub.textContent = t.artist + ' · ' + t.album;
    meta.appendChild(title);
    meta.appendChild(sub);

    row.appendChild(idx);
    row.appendChild(meta);

    if (t.hasLyric) {
      const badge = document.createElement('span');
      badge.className = 'badge';
      badge.textContent = '词';
      row.appendChild(badge);
    }

    const dur = document.createElement('span');
    dur.className = 'dur';
    dur.textContent = fmtDuration(t.duration);
    row.appendChild(dur);

    row.addEventListener('click', () => {
      STATE.queue = STATE.view.map((x) => x.id);
      renderQueue();
      playQueueAt(i);
    });
    frag.appendChild(row);
  });
  list.appendChild(frag);
}

function updateLibraryHighlight() {
  document.querySelectorAll('#libraryList .track').forEach((row) => {
    const on = STATE.current && row.dataset.id === STATE.current.id;
    row.classList.toggle('playing', !!on);
    const idx = row.querySelector('.idx');
    if (idx) idx.textContent = on ? '♪' : idx.dataset.i || '';
  });
}

/* ---------------- 播放列表 ---------------- */

function renderQueue() {
  const list = $('queueList');
  list.textContent = '';
  $('queueCount').textContent = STATE.queue.length;
  $('queueEmpty').style.display = STATE.queue.length ? 'none' : 'flex';
  const frag = document.createDocumentFragment();
  STATE.queue.forEach((id, i) => {
    const t = trackById(id);
    if (!t) return;
    const isCurrent = STATE.current && STATE.current.id === id;
    const row = document.createElement('div');
    row.className = 'track' + (isCurrent ? ' playing' : '');
    row.dataset.id = id;

    const idx = document.createElement('span');
    idx.className = 'idx';
    idx.dataset.i = String(i + 1);
    idx.textContent = isCurrent ? '♪' : String(i + 1);

    const meta = document.createElement('span');
    meta.className = 'meta';
    const title = document.createElement('span');
    title.className = 't';
    title.textContent = t.title;
    const sub = document.createElement('span');
    sub.className = 'a';
    sub.textContent = t.artist;
    meta.appendChild(title);
    meta.appendChild(sub);

    const dur = document.createElement('span');
    dur.className = 'dur';
    dur.textContent = fmtDuration(t.duration);

    row.appendChild(idx);
    row.appendChild(meta);
    row.appendChild(dur);
    row.addEventListener('click', () => playQueueAt(i));
    frag.appendChild(row);
  });
  list.appendChild(frag);
}

/* ---------------- 播放控制 ---------------- */

function currentIndex() {
  if (!STATE.current) return -1;
  return STATE.queue.indexOf(STATE.current.id);
}

function nextIndex(dir) {
  const n = STATE.queue.length;
  if (!n) return -1;
  const i = currentIndex();
  if (STATE.cfg.mode === 'shuffle') {
    if (n === 1) return 0;
    let r = i;
    while (r === i) r = Math.floor(Math.random() * n);
    return r;
  }
  if (i < 0) return 0;
  return (i + dir + n) % n;
}

function playQueueAt(i) {
  if (i < 0 || i >= STATE.queue.length) return;
  const t = trackById(STATE.queue[i]);
  if (!t) return;
  loadTrack(t, true, 0);
  renderQueue();
}

function loadTrack(t, autoplay, position) {
  STATE.current = t;
  STATE.pendingSeek = position || 0;
  STATE.lines = [];
  STATE.lineEls = [];
  STATE.activeLine = -1;
  lastPct = -1;
  audio.src = '/media?path=' + encodeURIComponent(t.id);
  audio.load();
  updateNowPlaying(t);
  loadLyric(t);
  updateMediaSession(t);
  updateLibraryHighlight();
  if (autoplay) play();
}

function updateNowPlaying(t) {
  $('nowTitle').textContent = t.title;
  $('nowArtist').textContent = t.artist;
  $('nowAlbum').textContent = t.album + (t.duration > 0 ? ' · ' + fmtDuration(t.duration) : '');
  $('miniTitle').textContent = t.title;
  $('miniArtist').textContent = t.artist;
  const img = $('cover');
  const fallback = $('coverFallback');
  if (t.hasCover) {
    img.style.display = 'block';
    fallback.style.display = 'none';
    img.src = '/cover?path=' + encodeURIComponent(t.id);
  } else {
    img.removeAttribute('src');
    img.style.display = 'none';
    fallback.style.display = 'grid';
  }
  setSeekUI(0, t.duration || 0);
}

function togglePlay() {
  if (!STATE.current) {
    const list = STATE.view.length ? STATE.view : STATE.tracks;
    if (!list.length) {
      toast('音乐库为空，请先选择音乐文件夹');
      return;
    }
    STATE.queue = list.map((t) => t.id);
    renderQueue();
    playQueueAt(0);
    return;
  }
  if (audio.paused) play();
  else audio.pause();
}

function play() {
  audio.play().catch(() => {
    toast('浏览器阻止了自动播放，请再点一次播放按钮');
  });
}

function playPrev() {
  if (STATE.current && audio.currentTime > 3) {
    audio.currentTime = 0;
    return;
  }
  if (!STATE.queue.length) return;
  playQueueAt(nextIndex(-1));
}

function playNext() {
  if (!STATE.queue.length) return;
  playQueueAt(nextIndex(1));
}

function onEnded() {
  if (STATE.cfg.mode === 'single' && STATE.current) {
    audio.currentTime = 0;
    play();
    return;
  }
  const i = nextIndex(1);
  if (i >= 0) playQueueAt(i);
}

function setMode(mode) {
  if (!MODE_LABEL[mode]) mode = 'order';
  STATE.cfg.mode = mode;
  $('btnMode').textContent = MODE_LABEL[mode];
  $('btnMode').title = '播放模式：' + MODE_TITLE[mode];
}

function cycleMode() {
  const order = ['order', 'single', 'shuffle'];
  const i = order.indexOf(STATE.cfg.mode);
  setMode(order[(i + 1) % order.length]);
  toast('播放模式：' + MODE_TITLE[STATE.cfg.mode]);
  api('/api/settings', { mode: STATE.cfg.mode }).catch(() => {});
}

/* ---------------- 音量 / 进度 ---------------- */

function setRangeFill(el, percent) {
  el.style.setProperty('--p', Math.min(Math.max(percent, 0), 100) + '%');
}

function applyVolume(v) {
  v = Math.min(Math.max(Number(v) || 0, 0), 1);
  audio.volume = v;
  if (v > 0) audio.muted = false;
  STATE.cfg.volume = v;
  const el = $('volume');
  el.value = String(Math.round(v * 100));
  setRangeFill(el, v * 100);
  updateMuteIcon();
}

function updateMuteIcon() {
  const muted = audio.muted || audio.volume === 0;
  $('btnMute').classList.toggle('muted', muted);
}

function toggleMute() {
  audio.muted = !audio.muted;
  updateMuteIcon();
  toast(audio.muted ? '已静音' : '取消静音');
}

function setSeekUI(t, d) {
  const pct = d > 0 ? Math.min(t / d, 1) * 1000 : 0;
  const el = $('seek');
  el.value = String(Math.round(pct));
  setRangeFill(el, pct / 10);
  $('curTime').textContent = fmtTime(t);
  $('durTime').textContent = d > 0 ? fmtTime(d) : '--:--';
}

function tick() {
  if (STATE.current && !STATE.seeking) {
    const d = isFinite(audio.duration) && audio.duration > 0 ? audio.duration : STATE.current.duration || 0;
    const t = audio.currentTime || 0;
    const pct = d > 0 ? (t / d) * 1000 : 0;
    if (Math.abs(pct - lastPct) > 0.8) {
      lastPct = pct;
      setSeekUI(t, d);
      updateLyricAt(t);
    }
  }
  requestAnimationFrame(tick);
}

/* ---------------- 歌词 ---------------- */

async function loadLyric(track) {
  const token = ++lyricToken;
  STATE.lines = [];
  STATE.lineEls = [];
  STATE.activeLine = -1;
  $('lyricInner').innerHTML = '<div class="lyric-empty">歌词加载中…</div>';
  try {
    const data = await api('/lyric?path=' + encodeURIComponent(track.id));
    if (token !== lyricToken) return;
    if (!data.found) {
      renderLyric([], '暂无歌词\n把同名 .lrc 放到歌曲目录，或放到歌词文件夹');
      return;
    }
    const lines = parseLrc(data.text || '');
    if (lines.length) {
      renderLyric(lines);
    } else {
      const plain = (data.text || '')
        .split(/\r?\n/)
        .map((s) => s.trim())
        .filter(Boolean)
        .map((s) => ({ t: -1, text: s }));
      renderLyric(plain, '暂无歌词');
    }
  } catch (err) {
    if (token !== lyricToken) return;
    renderLyric([], '歌词加载失败');
  }
}

function parseLrc(text) {
  const lines = String(text).split(/\r?\n/);
  let offset = 0;
  const off = text.match(/\[offset:\s*([+-]?\d+)\s*\]/i);
  if (off) offset = parseInt(off[1], 10) / 1000;
  const stamp = /\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]/g;
  const out = [];
  for (const raw of lines) {
    const times = [];
    let m;
    stamp.lastIndex = 0;
    while ((m = stamp.exec(raw)) !== null) {
      const min = parseInt(m[1], 10);
      const sec = parseInt(m[2], 10);
      let frac = 0;
      if (m[3] !== undefined) frac = parseInt((m[3] + '00').slice(0, 3), 10) / 1000;
      times.push(min * 60 + sec + frac);
    }
    if (!times.length) continue;
    const content = raw.replace(/\[[^\]]*\]/g, '').trim();
    for (const t of times) {
      out.push({ t: Math.max(0, t - offset), text: content || '♪' });
    }
  }
  out.sort((a, b) => a.t - b.t);
  return out;
}

function renderLyric(lines, emptyText) {
  STATE.lines = lines || [];
  STATE.lineEls = [];
  STATE.activeLine = -1;
  const box = $('lyricInner');
  box.textContent = '';
  if (!STATE.lines.length) {
    const div = document.createElement('div');
    div.className = 'lyric-empty';
    div.textContent = emptyText || '暂无歌词';
    box.appendChild(div);
    $('lyrics').scrollTop = 0;
    return;
  }
  const frag = document.createDocumentFragment();
  STATE.lines.forEach((ln) => {
    const el = document.createElement('div');
    el.className = 'line';
    el.textContent = ln.text;
    if (ln.t >= 0) {
      el.addEventListener('click', () => {
        try {
          audio.currentTime = ln.t;
        } catch (err) {
          /* 忽略 */
        }
        if (audio.paused) play();
      });
    }
    STATE.lineEls.push(el);
    frag.appendChild(el);
  });
  box.appendChild(frag);
  $('lyrics').scrollTop = 0;
}

function updateLyricAt(t) {
  if (!STATE.lines.length) return;
  let lo = 0;
  let hi = STATE.lines.length - 1;
  let act = -1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (STATE.lines[mid].t <= t) {
      act = mid;
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }
  if (act === STATE.activeLine) return;
  if (STATE.activeLine >= 0 && STATE.lineEls[STATE.activeLine]) {
    STATE.lineEls[STATE.activeLine].classList.remove('active');
  }
  STATE.activeLine = act;
  if (act < 0) return;
  const el = STATE.lineEls[act];
  if (!el) return;
  el.classList.add('active');
  const box = $('lyrics');
  const target = el.offsetTop - box.clientHeight / 2 + el.offsetHeight / 2;
  box.scrollTo({ top: Math.max(target, 0), behavior: 'smooth' });
}

/* ---------------- 媒体键 / 会话 ---------------- */

function updateMediaSession(t) {
  if (!('mediaSession' in navigator)) return;
  try {
    navigator.mediaSession.metadata = new MediaMetadata({
      title: t.title,
      artist: t.artist,
      album: t.album,
      artwork: t.hasCover ? [{ src: '/cover?path=' + encodeURIComponent(t.id), sizes: '512x512' }] : [],
    });
  } catch (err) {
    /* 忽略 */
  }
}

function setupMediaSession() {
  if (!('mediaSession' in navigator)) return;
  try {
    navigator.mediaSession.setActionHandler('play', () => play());
    navigator.mediaSession.setActionHandler('pause', () => audio.pause());
    navigator.mediaSession.setActionHandler('previoustrack', playPrev);
    navigator.mediaSession.setActionHandler('nexttrack', playNext);
    navigator.mediaSession.setActionHandler('seekto', (d) => {
      if (d && d.seekTime != null) audio.currentTime = d.seekTime;
    });
  } catch (err) {
    /* 忽略 */
  }
}

/* ---------------- 配置持久化 ---------------- */

async function saveProgress() {
  if (!STATE.current) return;
  try {
    await api('/api/settings', {
      lastTrack: STATE.current.id,
      lastPos: audio.currentTime || 0,
      volume: audio.volume,
      mode: STATE.cfg.mode,
    });
  } catch (err) {
    /* 忽略 */
  }
}

function restoreLast() {
  renderQueue();
  if (!STATE.cfg.lastTrack) return;
  const t = trackById(STATE.cfg.lastTrack);
  if (!t) return;
  STATE.queue = STATE.tracks.map((x) => x.id);
  loadTrack(t, false, STATE.cfg.lastPos || 0);
  renderQueue();
  toast('已恢复上次播放：' + t.title);
}

/* ---------------- 工具 ---------------- */

function fmtTime(sec) {
  sec = Number(sec) || 0;
  if (!isFinite(sec) || sec < 0) sec = 0;
  const m = Math.floor(sec / 60);
  const s = Math.floor(sec % 60);
  return String(m).padStart(2, '0') + ':' + String(s).padStart(2, '0');
}

function fmtDuration(sec) {
  if (!sec || !isFinite(sec) || sec <= 0) return '--:--';
  return fmtTime(sec);
}

function toast(msg) {
  const el = $('toast');
  el.textContent = msg;
  el.classList.add('show');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.remove('show'), 2600);
}

/* ---------------- 事件绑定 ---------------- */

function bindEvents() {
  $('btnPlay').addEventListener('click', togglePlay);
  $('btnPrev').addEventListener('click', playPrev);
  $('btnNext').addEventListener('click', playNext);
  $('btnMode').addEventListener('click', cycleMode);
  $('btnMute').addEventListener('click', toggleMute);
  $('search').addEventListener('input', renderLibrary);

  $('volume').addEventListener('input', () => {
    const v = Number($('volume').value) / 100;
    audio.muted = false;
    applyVolume(v);
  });
  $('volume').addEventListener('change', () => {
    api('/api/settings', { volume: audio.volume }).catch(() => {});
  });

  const seek = $('seek');
  seek.addEventListener('pointerdown', () => {
    STATE.seeking = true;
  });
  seek.addEventListener('input', () => {
    const d = audio.duration || (STATE.current ? STATE.current.duration : 0) || 0;
    const t = (Number(seek.value) / 1000) * d;
    setRangeFill(seek, Number(seek.value) / 10);
    $('curTime').textContent = fmtTime(t);
  });
  seek.addEventListener('change', () => {
    const d = audio.duration || (STATE.current ? STATE.current.duration : 0) || 0;
    if (d > 0) {
      try {
        audio.currentTime = (Number(seek.value) / 1000) * d;
      } catch (err) {
        /* 忽略 */
      }
    }
    STATE.seeking = false;
    lastPct = -1;
  });

  $('btnClearQueue').addEventListener('click', () => {
    STATE.queue = [];
    renderQueue();
    toast('播放列表已清空');
  });

  $('btnPickMusic').addEventListener('click', async () => {
    const btn = $('btnPickMusic');
    btn.disabled = true;
    btn.textContent = '选择中…';
    try {
      const r = await api('/api/pick-folder?kind=music');
      if (r.path) {
        await api('/api/settings', { musicDir: r.path });
        toast('已切换音乐文件夹');
        const data = await api('/api/state');
        applyState(data, false);
        startPolling();
      }
    } catch (err) {
      toast('选择音乐文件夹失败');
    } finally {
      btn.disabled = false;
      btn.textContent = '选择音乐文件夹';
    }
  });

  $('btnPickLyrics').addEventListener('click', async () => {
    const btn = $('btnPickLyrics');
    btn.disabled = true;
    btn.textContent = '选择中…';
    try {
      const r = await api('/api/pick-folder?kind=lyrics');
      if (r.path) {
        await api('/api/settings', { lyricsDir: r.path });
        toast('已设置歌词文件夹');
        const data = await api('/api/state');
        applyState(data, false);
        startPolling();
      }
    } catch (err) {
      toast('选择歌词文件夹失败');
    } finally {
      btn.disabled = false;
      btn.textContent = '选择歌词文件夹';
    }
  });

  $('btnRescan').addEventListener('click', async () => {
    try {
      const data = await api('/api/rescan');
      applyState(data, false);
      startPolling();
      toast('正在重新扫描音乐');
    } catch (err) {
      toast('刷新失败');
    }
  });

  $('btnRevealLyric').addEventListener('click', () => {
    api('/api/reveal?kind=lyrics').catch(() => toast('打开文件夹失败'));
  });

  $('btnQuit').addEventListener('click', async () => {
    if (!window.confirm('确定要退出播放器吗？')) return;
    try {
      await api('/api/quit');
    } catch (err) {
      /* 忽略 */
    }
    document.body.innerHTML =
      '<div style="height:100vh;display:grid;place-items:center;background:#0b0d12;color:#9aa3b5;font-size:14px">播放器已退出，可以直接关闭此窗口</div>';
  });

  audio.addEventListener('loadedmetadata', () => {
    if (STATE.pendingSeek > 0) {
      const d = isFinite(audio.duration) ? audio.duration : 0;
      const t = Math.min(STATE.pendingSeek, Math.max(d - 0.3, 0));
      try {
        audio.currentTime = t;
      } catch (err) {
        /* 忽略 */
      }
      STATE.pendingSeek = 0;
    }
    if (STATE.current && isFinite(audio.duration) && audio.duration > 0) {
      STATE.current.duration = audio.duration;
      $('durTime').textContent = fmtTime(audio.duration);
    }
    lastPct = -1;
  });

  audio.addEventListener('play', () => {
    $('btnPlay').classList.add('playing');
  });
  audio.addEventListener('pause', () => {
    $('btnPlay').classList.remove('playing');
    saveProgress();
  });
  audio.addEventListener('ended', onEnded);
  audio.addEventListener('error', () => {
    if (!STATE.current) return;
    toast('无法播放：' + STATE.current.file);
  });
  audio.addEventListener('seeked', () => {
    lastPct = -1;
    if (STATE.current) updateLyricAt(audio.currentTime || 0);
  });

  $('cover').addEventListener('error', () => {
    $('cover').style.display = 'none';
    $('coverFallback').style.display = 'grid';
  });

  document.addEventListener('keydown', (e) => {
    if (e.target && e.target.matches('input, textarea')) return;
    if (e.code === 'Space') {
      e.preventDefault();
      togglePlay();
    } else if (e.code === 'ArrowRight') {
      e.preventDefault();
      const d = audio.duration || 0;
      if (d > 0) audio.currentTime = Math.min(audio.currentTime + 5, d);
    } else if (e.code === 'ArrowLeft') {
      e.preventDefault();
      audio.currentTime = Math.max(audio.currentTime - 5, 0);
    } else if (e.code === 'ArrowUp') {
      e.preventDefault();
      applyVolume(audio.volume + 0.05);
    } else if (e.code === 'ArrowDown') {
      e.preventDefault();
      applyVolume(audio.volume - 0.05);
    }
  });

  setupMediaSession();
}
