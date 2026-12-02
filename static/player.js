// The player dock: plays a book through the dashboard and reports progress to
// Audiobookshelf. Starts from the listening room, the shelf or the palette.
(() => {
  const { el, svg, store } = Home;
  const SPEEDS = [1, 1.25, 1.5, 1.75, 2, 0.75];
  const SLEEPS = [{ label: 'Off' }, { label: '15 min', minutes: 15 }, { label: '30 min', minutes: 30 }, { label: '60 min', minutes: 60 }, { label: 'End of chapter', chapter: true }];
  const clock = seconds => {
    const s = Math.max(0, Math.floor(seconds)), h = Math.floor(s / 3600);
    return `${h ? `${h}:` : ''}${String(Math.floor(s % 3600 / 60)).padStart(h ? 2 : 1, '0')}:${String(s % 60).padStart(2, '0')}`;
  };
  const icon = name => svg('svg', { class: 'icon', 'aria-hidden': 'true' }, svg('use', { href: `#i-${name}` }));
  const post = (path, body) => fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal: AbortSignal.timeout(15000) });

  let box = null;   // the open dock: { ui, audio, book, info, index, listened, ... }
  let busy = false;

  Home.player = { playing: () => !!box && !box.audio.paused, id: () => box?.book.id };

  const position = b => b.info.tracks[b.index].offset + b.audio.currentTime;
  const chapterAt = (b, t) => b.info.chapters.findLast(c => c.start <= t + .01) || null;

  // Reports where we are and how long we have really listened since the last report.
  async function sync(b, closing) {
    const body = { currentTime: Math.round(position(b) * 10) / 10, timeListened: Math.round(b.listened * 10) / 10, duration: b.info.duration };
    const path = `/player/${closing ? 'close' : 'sync'}/${b.info.session}`;
    if (closing) {
      // A page that is unloading can only use a beacon.
      navigator.sendBeacon(path, new Blob([JSON.stringify(body)], { type: 'application/json' }));
      return;
    }
    if (b.listened <= 0 && b.synced === body.currentTime) return;
    const sent = b.listened;
    try {
      if ((await post(path, body)).ok) { b.listened -= sent; b.synced = body.currentTime; }
    } catch { /* kept, and sent with the next report */ }
  }

  async function end() {
    const b = box;
    if (!b) return;
    box = null;
    clearInterval(b.timer);
    b.audio.pause();
    b.audio.removeAttribute('src');
    b.audio.load();
    sync(b, true);
    b.ui.remove();
    document.body.classList.remove('has-dock');
    if ('mediaSession' in navigator) navigator.mediaSession.metadata = null;
    Home.emit('playing', { id: b.book.id, playing: false });
  }

  function load(b, index, at, play) {
    b.index = index;
    b.audio.src = `/player/stream/${b.info.session}/${index}`;
    b.audio.defaultPlaybackRate = b.audio.playbackRate = b.rate;
    b.audio.addEventListener('loadedmetadata', () => {
      b.audio.currentTime = at;
      if (play) b.audio.play().catch(() => refresh(b));
    }, { once: true });
  }

  function seek(b, time, play = !b.audio.paused) {
    const t = Math.min(b.info.duration - .5, Math.max(0, time));
    const index = b.info.tracks.findLastIndex(x => x.offset <= t);
    if (index === b.index) b.audio.currentTime = t - b.info.tracks[index].offset;
    else load(b, index, t - b.info.tracks[index].offset, play);
    refresh(b);
  }

  function refresh(b) {
    const t = position(b), chapter = chapterAt(b, t), paused = b.audio.paused;
    b.ui.querySelector('.elapsed').textContent = clock(t);
    b.ui.querySelector('.remaining').textContent = `-${clock((b.info.duration - t) / b.rate)}`;
    const slider = b.ui.querySelector('input[type="range"]');
    if (!b.dragging) { slider.value = t; slider.setAttribute('aria-valuetext', `${clock(t)} of ${clock(b.info.duration)}`); }
    slider.style.setProperty('--fill', `${t / b.info.duration * 100}%`);
    b.ui.querySelector('.chapter').textContent = chapter?.title || b.info.author;
    const play = b.ui.querySelector('.play');
    play.setAttribute('aria-label', paused ? 'Play' : 'Pause');
    play.replaceChildren(icon(paused ? 'play' : 'pause'));
    b.ui.classList.toggle('playing', !paused);
    for (const item of b.ui.querySelectorAll('.chapters button')) item.toggleAttribute('aria-current', chapter && item.dataset.start === String(chapter.start));
    if ('mediaSession' in navigator && b.info.duration && isFinite(b.audio.duration)) {
      try { navigator.mediaSession.setPositionState({ duration: b.info.duration, position: Math.min(t, b.info.duration), playbackRate: b.rate }); } catch {}
    }
  }

  function build(book, info) {
    const art = el('img', { class: 'art', src: `/covers/${encodeURIComponent(book.id)}`, alt: '' });
    const button = (cls, label, ...children) => el('button', { type: 'button', class: cls, 'aria-label': label }, ...children);
    const slider = el('input', { type: 'range', min: 0, max: Math.floor(info.duration), step: 1, value: 0, 'aria-label': 'Position in the book' });
    const chapters = el('ul', { class: 'chapters', hidden: '', 'aria-label': 'Chapters' });
    for (const c of info.chapters) chapters.append(el('li', {}, el('button', { type: 'button', 'data-start': c.start }, el('span', {}, c.title), el('time', {}, clock(c.start)))));
    const ui = el('section', { class: 'dock', 'aria-label': 'Audiobook player' },
      art,
      el('div', { class: 'info' }, el('b', {}, info.title || book.title), el('small', { class: 'chapter' })),
      el('div', { class: 'transport' }, button('skip back', 'Back 30 seconds', icon('skip-back'), el('span', {}, '30')), button('play', 'Play', icon('play')), button('skip fwd', 'Forward 30 seconds', icon('skip-fwd'), el('span', {}, '30'))),
      el('div', { class: 'seek' }, el('time', { class: 'elapsed' }), slider, el('time', { class: 'remaining' })),
      el('div', { class: 'extras' },
        el('button', { type: 'button', class: 'btn speed', 'aria-label': 'Playback speed' }),
        el('button', { type: 'button', class: 'btn sleep', 'aria-label': 'Sleep timer' }),
        el('button', { type: 'button', class: 'btn chapters-toggle', 'aria-expanded': 'false' }, 'Chapters'),
        button('btn close', 'Close player', '✕')),
      el('p', { class: 'problem', role: 'alert' }), chapters);
    art.addEventListener('error', () => art.remove());
    return ui;
  }

  Home.play = async book => {
    if (box?.book.id === book.id) { box.audio.paused ? box.audio.play() : box.audio.pause(); return; }
    await end();
    const res = await post('/player/open', { id: book.id }).catch(() => null);
    if (!res) throw new Error('No answer from the dashboard.');
    if (!res.ok) throw new Error((await res.text()).trim() || 'Could not start the book.');
    const info = await res.json();
    const audio = new Audio();
    audio.preload = 'metadata';
    const b = box = { book, info, audio, ui: build(book, info), index: 0, listened: 0, synced: -1, dragging: false, rate: Number(store.get('player-rate')) || 1, sleep: 0, sleepAt: 0, sleepChapterEnd: null };
    document.body.append(b.ui);
    document.body.classList.add('has-dock');
    const $ = selector => b.ui.querySelector(selector);

    const problem = text => { $('.problem').textContent = text; };
    audio.addEventListener('error', () => problem('This browser cannot play that audio format. Open the book in Audiobookshelf instead.'));
    audio.addEventListener('playing', () => { problem(''); Home.emit('playing', { id: book.id, playing: true }); refresh(b); });
    audio.addEventListener('pause', () => { if (box !== b) return; Home.emit('playing', { id: book.id, playing: false }); sync(b); refresh(b); });
    audio.addEventListener('timeupdate', () => refresh(b));
    audio.addEventListener('ended', () => {
      if (b.index < info.tracks.length - 1) return load(b, b.index + 1, 0, true);
      sync(b).then(() => end());
    });
    // Counts real time while sound is playing, and reports every 15 seconds.
    let ticks = 0;
    b.timer = setInterval(() => {
      if (!audio.paused && !audio.seeking && audio.readyState > 2) { b.listened += 1; ticks++; }
      if (ticks >= 15) { ticks = 0; sync(b); }
      if (b.sleep && !audio.paused) {
        const over = b.sleepChapterEnd !== null ? position(b) >= b.sleepChapterEnd : Date.now() >= b.sleepAt;
        if (over) { audio.pause(); setSleep(0); }
        else if (b.sleepChapterEnd === null) $('.sleep').textContent = `Sleep ${Math.ceil((b.sleepAt - Date.now()) / 60000)}m`;
      }
    }, 1000);

    $('.play').addEventListener('click', () => audio.paused ? audio.play().catch(() => problem('The browser blocked playback. Press play again.')) : audio.pause());
    $('.skip.back').addEventListener('click', () => seek(b, position(b) - 30));
    $('.skip.fwd').addEventListener('click', () => seek(b, position(b) + 30));
    $('.close').addEventListener('click', () => end());

    const slider = $('input[type="range"]');
    slider.addEventListener('input', () => { b.dragging = true; $('.elapsed').textContent = clock(slider.value); slider.style.setProperty('--fill', `${slider.value / info.duration * 100}%`); });
    slider.addEventListener('change', () => { b.dragging = false; seek(b, Number(slider.value)); });

    const setRate = rate => {
      b.rate = audio.defaultPlaybackRate = audio.playbackRate = rate;
      store.set('player-rate', String(rate));
      $('.speed').textContent = `${rate}×`;
      refresh(b);
    };
    $('.speed').addEventListener('click', () => setRate(SPEEDS[(SPEEDS.indexOf(b.rate) + 1) % SPEEDS.length]));
    setRate(b.rate);

    function setSleep(i) {
      b.sleep = i;
      const option = SLEEPS[i];
      b.sleepAt = option.minutes ? Date.now() + option.minutes * 60000 : 0;
      b.sleepChapterEnd = option.chapter ? (chapterAt(b, position(b))?.end ?? info.duration) : null;
      $('.sleep').textContent = i ? (option.chapter ? 'Sleep at chapter end' : `Sleep ${option.minutes}m`) : 'Sleep timer';
    }
    $('.sleep').addEventListener('click', () => setSleep((b.sleep + 1) % SLEEPS.length));
    setSleep(0);

    const list = $('.chapters'), toggle = $('.chapters-toggle');
    toggle.disabled = !info.chapters.length;
    toggle.addEventListener('click', () => {
      list.hidden = !list.hidden;
      toggle.setAttribute('aria-expanded', String(!list.hidden));
      if (!list.hidden) list.querySelector('[aria-current]')?.scrollIntoView({ block: 'center' });
    });
    list.addEventListener('click', event => {
      const target = event.target.closest('button');
      if (!target) return;
      seek(b, Number(target.dataset.start), true);
      audio.play().catch(() => {});
      list.hidden = true;
      toggle.setAttribute('aria-expanded', 'false');
    });
    b.ui.addEventListener('keydown', event => {
      if (event.key === 'Escape' && !list.hidden) { list.hidden = true; toggle.setAttribute('aria-expanded', 'false'); toggle.focus(); event.stopPropagation(); }
    });

    if ('mediaSession' in navigator) {
      navigator.mediaSession.metadata = new MediaMetadata({ title: info.title || book.title, artist: info.author, album: 'Audiobookshelf', artwork: [{ src: `/covers/${encodeURIComponent(book.id)}`, sizes: '400x400' }] });
      const handlers = {
        play: () => audio.play(), pause: () => audio.pause(),
        seekbackward: () => seek(b, position(b) - 30), seekforward: () => seek(b, position(b) + 30),
        seekto: d => seek(b, d.seekTime),
        previoustrack: () => seek(b, (chapterAt(b, position(b) - 3)?.start ?? 0)),
        nexttrack: () => { const next = info.chapters.find(c => c.start > position(b) + .01); if (next) seek(b, next.start); },
      };
      for (const [action, run] of Object.entries(handlers)) try { navigator.mediaSession.setActionHandler(action, run); } catch {}
    }
    load(b, info.tracks.findLastIndex(t => t.offset <= info.start), info.start - info.tracks[info.tracks.findLastIndex(t => t.offset <= info.start)].offset, true);
    refresh(b);
  };

  // Space plays and pauses when nothing else has focus.
  document.addEventListener('keydown', event => {
    if (event.key === ' ' && box && document.activeElement === document.body) {
      event.preventDefault();
      box.audio.paused ? box.audio.play() : box.audio.pause();
    }
  });
  // Leaving the page ends the session on the server, so it is not left open.
  addEventListener('pagehide', () => { if (box) { box.audio.pause(); sync(box, true); } });
})();
