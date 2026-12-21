// The listening room: what is playing, a shelf of your books, a listening
// calendar, your weekly rhythm and the year so far.
(() => {
  const { el, svg, hours, bytes, plural, icon } = Home;
  const room = document.getElementById('room');
  const cover = id => `/covers/${encodeURIComponent(id)}`;
  // A small stable number from a string, so a spine keeps its size and colour.
  const hash = text => [...text].reduce((h, c) => Math.imul(h ^ c.codePointAt(0), 16777619) >>> 0, 2166136261);
  // Books open in whichever address the Audiobookshelf tile uses.
  const link = id => {
    const base = room.dataset.app;
    return base ? `${base.replace(/\/+$/, '').replace(/\/audiobookshelf$/, '')}/audiobookshelf/item/${encodeURIComponent(id)}` : undefined;
  };
  const dayKey = date => `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`;
  const daysAgo = n => { const d = new Date(); d.setDate(d.getDate() - n); return d; };

  // The most saturated-weighted average colour of a cover, to tint the room.
  const colours = new Map();
  function tint(id, node, property) {
    if (colours.has(id)) return node.style.setProperty(property, colours.get(id));
    const image = new Image();
    image.addEventListener('load', () => {
      const canvas = el('canvas', { width: 16, height: 16 }), pen = canvas.getContext('2d', { willReadFrequently: true });
      pen.drawImage(image, 0, 0, 16, 16);
      const data = pen.getImageData(0, 0, 16, 16).data;
      let r = 0, g = 0, b = 0, total = 0;
      for (let i = 0; i < data.length; i += 4) {
        const weight = (Math.max(data[i], data[i + 1], data[i + 2]) - Math.min(data[i], data[i + 1], data[i + 2])) ** 2 + 40;
        r += data[i] * weight; g += data[i + 1] * weight; b += data[i + 2] * weight; total += weight;
      }
      const colour = `rgb(${Math.round(r / total)} ${Math.round(g / total)} ${Math.round(b / total)})`;
      colours.set(id, colour);
      node.style.setProperty(property, colour);
    });
    image.src = cover(id);
  }

  const art = (book, cls) => Home.cover(book, cls);

  // Plays in the dashboard, with the Audiobookshelf page as a quiet second choice.
  function playButton(book, href) {
    const label = book.progress ? 'Resume' : 'Listen', problem = el('p', { class: 'problem', role: 'alert' });
    const button = el('button', { type: 'button', class: 'btn solid' }, icon('play'), label);
    button.addEventListener('click', async () => {
      button.disabled = true;
      problem.textContent = '';
      try { await Home.play(book); } catch (error) { problem.textContent = error.message; }
      button.disabled = false;
    });
    return el('div', { class: 'cta' }, button, href && el('a', { class: 'textual', href }, 'Book page'), problem);
  }

  function nowPlaying(data) {
    const started = data.books.filter(b => b.played && !b.finished && b.progress > 0).sort((a, b) => b.played - a.played);
    const book = started[0] || data.books[0];
    if (!book) return el('div', { class: 'stage empty' }, 'No books yet. Add one in Audiobookshelf.');
    const live = book.played && Date.now() - book.played < 5 * 60000;
    const left = Math.max(0, book.duration - book.current);
    // Pace: average over the days actually listened in the last two weeks.
    const recent = Array.from({ length: 14 }, (_, i) => data.days[dayKey(daysAgo(i))] || 0).filter(Boolean);
    const pace = recent.reduce((a, b) => a + b, 0) / (recent.length || 1);
    const sittings = pace > 600 ? Math.ceil(left / pace) : 0;
    const href = link(book.id);
    const percent = Math.round(book.progress * 100);
    const bar = el('div', { class: 'track', role: 'progressbar', 'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': percent, 'aria-label': 'Book progress' }, el('i'));
    bar.firstChild.style.width = `${book.progress * 100}%`;
    const stage = el('div', { class: `stage${live ? ' live' : ''}` },
      el('div', { class: 'sleeve' }, el('div', { class: 'vinyl', 'aria-hidden': 'true' }, art(book, 'label')), art(book, 'jacket')),
      el('div', { class: 'now' },
        el('h2', {}, book.title),
        el('p', { class: 'by' }, [book.author, book.narrator && `read by ${book.narrator.split(',')[0]}`].filter(Boolean).join(', ')),
        bar,
        el('p', { class: 'timing' }, `${hours(left)} left${sittings ? `, about ${plural(sittings, 'more day')} at your pace` : ''}`),
        data.player ? playButton(book, href) : href && el('a', { class: 'btn solid', href }, icon('play'), book.progress ? 'Resume' : 'Listen')));
    tint(book.id, stage, '--amb');
    return stage;
  }

  // A small library stands face out, so the covers can be seen. A big one turns
  // to spines: thickness follows length. A bookmark shows how far you are.
  function shelf(data) {
    const faceOut = data.books.length <= 8;
    const row = el('div', { class: `shelf${faceOut ? ' faces' : ''}` });
    for (const book of data.books) {
      const seed = hash(book.id), href = link(book.id);
      const state = book.finished ? 'finished' : book.progress ? `${Math.round(book.progress * 100)}% listened` : 'not started';
      const label = `${book.title}, ${book.author}, ${hours(book.duration)}, ${state}`;
      const tag = data.player ? 'button' : href ? 'a' : 'span';
      const open = data.player ? { type: 'button' } : { href, tabindex: href ? undefined : 0 };
      if (faceOut) {
        const volume = el(tag, { class: 'spine volume', ...open, 'aria-label': data.player ? `Play ${label}` : label },
          el('span', { class: 'solid', 'aria-hidden': 'true' }, art(book, 'front'),
            !book.finished && book.progress > 0 && el('span', { class: 'ribbon', style: `height:${22 + book.progress * 70}px` }),
            book.finished && el('span', { class: 'done' }, '★')),
          el('span', { class: 'plate', 'aria-hidden': 'true' }, el('b', {}, book.title), el('small', {}, book.finished || !book.progress ? hours(book.duration) : `${Math.round(book.progress * 100)}% of ${hours(book.duration)}`)));
        tint(book.id, volume, '--cloth');
        if (data.player) volume.addEventListener('click', event => (event.shiftKey || event.metaKey || event.ctrlKey) && href ? window.open(href, '_blank', 'noopener') : Home.play(book).catch(error => alert(error.message)));
        row.append(volume);
        continue;
      }
      const spine = el(tag, { class: `spine style${seed % 3}`, ...open, 'aria-label': data.player ? `Play ${label}` : label },
        el('span', { class: 'title', 'aria-hidden': 'true' }, book.title),
        book.finished && el('span', { class: 'done', 'aria-hidden': 'true' }, '★'),
        !book.finished && book.progress > 0 && el('span', { class: 'ribbon', 'aria-hidden': 'true', style: `height:${18 + book.progress * 60}px` }),
        el('span', { class: 'peek', 'aria-hidden': 'true' }, art(book, 'face'), el('b', {}, book.title), el('small', {}, book.finished || !book.progress ? hours(book.duration) : `${Math.round(book.progress * 100)}% of ${hours(book.duration)}`)));
      spine.style.width = `${Math.round(Math.min(76, 34 + book.duration / 3600 * 2.2))}px`;
      spine.style.height = `${150 + seed % 44}px`;
      spine.style.setProperty('--cloth', `hsl(${seed % 360} 42% 34%)`);
      tint(book.id, spine, '--cloth');
      if (data.player) spine.addEventListener('click', event => (event.shiftKey || event.metaKey || event.ctrlKey) && href ? window.open(href, '_blank', 'noopener') : Home.play(book).catch(error => alert(error.message)));
      row.append(spine);
    }
    return el('section', { class: `pane wide${faceOut ? ' faced' : ''}` },
      el('header', {}, el('h3', {}, 'Your shelf'), el('p', { class: 'caption' }, `${plural(data.count, 'book')} by ${plural(data.authors, 'author')}, ${hours(data.duration)}, ${bytes(data.size)}`)),
      el('div', { class: 'case' }, row));
  }

  function calendar(data) {
    const weeks = 22, today = new Date(), total = weeks * 7 - (6 - today.getDay());
    const peak = Math.max(3600, ...Object.values(data.days));
    const title = Object.keys(data.days).length < 7 ? 'Fills in as you listen' : matchMedia('(hover: none)').matches ? `The last ${weeks} weeks` : 'Point at a day to see it';
    const caption = el('p', { class: 'caption' }, title);
    const grid = el('div', { class: 'heat', role: 'img', 'aria-label': `Listening over the last ${weeks} weeks` });
    for (let i = total - 1; i >= 0; i--) {
      const date = daysAgo(i), seconds = data.days[dayKey(date)] || 0;
      const level = seconds ? Math.min(4, Math.ceil(seconds / peak * 4)) : 0;
      const cell = el('i', { class: `l${level}${i === 0 ? ' today' : ''}` });
      cell.addEventListener('pointerenter', () => { caption.textContent = `${date.toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'short' })}: ${seconds ? hours(seconds) : 'nothing'}`; });
      grid.append(cell);
    }
    grid.addEventListener('pointerleave', () => { caption.textContent = title; });

    // A streak survives until a whole day passes without listening.
    const heard = i => (data.days[dayKey(daysAgo(i))] || 0) >= 60;
    let streak = 0;
    for (let i = heard(0) ? 0 : 1; heard(i); i++) streak++;
    let best = 0, run = 0, previous;
    for (const key of Object.keys(data.days).filter(k => data.days[k] >= 60).sort()) {
      const at = Date.parse(key);
      run = previous && at - previous === 86400000 ? run + 1 : 1;
      previous = at;
      best = Math.max(best, run);
    }
    const week = Array.from({ length: 7 }, (_, i) => data.days[dayKey(daysAgo(i))] || 0).reduce((a, b) => a + b, 0);
    const figure = (label, value) => el('div', { class: 'tile' }, el('dt', {}, label), el('dd', {}, value));
    return el('section', { class: 'pane' },
      el('header', {}, el('h3', {}, 'Listening calendar'), caption),
      grid,
      el('dl', { class: 'tiles' },
        figure('Today', hours(data.today)), figure('Last 7 days', hours(week)), figure('All time', hours(data.total)),
        figure('Streak', plural(streak, 'day')), figure('Best streak', plural(best, 'day'))));
  }

  // Which weekdays you listen on, as petals around a clock face.
  function rhythm(data) {
    const sums = [0, 0, 0, 0, 0, 0, 0], names = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
    for (const [key, seconds] of Object.entries(data.days)) sums[new Date(`${key}T12:00`).getDay()] += seconds;
    const peak = Math.max(...sums), favourite = sums.indexOf(peak);
    const rest = peak ? `${names[favourite]} is your day` : 'Nothing heard yet';
    const caption = el('p', { class: 'caption' }, rest);
    const point = (angle, radius) => `${(Math.cos(angle) * radius).toFixed(1)},${(Math.sin(angle) * radius).toFixed(1)}`;
    const wheel = svg('svg', { class: 'rhythm', viewBox: '-110 -110 220 220', role: 'group', 'aria-label': 'Listening by weekday' },
      ...[40, 62, 84].map(r => svg('circle', { class: 'ringline', r })));
    sums.forEach((seconds, day) => {
      const mid = -Math.PI / 2 + day * Math.PI * 2 / 7, half = Math.PI / 7 - .045;
      const radius = 22 + (peak ? seconds / peak : 0) * 62;
      const petal = svg('path', {
        class: `petal${day === favourite && peak ? ' top' : ''}`, tabindex: 0, role: 'img', 'aria-label': `${names[day]}: ${hours(seconds)}`,
        d: `M${point(mid - half, 18)} L${point(mid - half, radius)} A${radius} ${radius} 0 0 1 ${point(mid + half, radius)} L${point(mid + half, 18)} A18 18 0 0 0 ${point(mid - half, 18)}Z`,
      });
      for (const on of ['pointerenter', 'focus']) petal.addEventListener(on, () => { caption.textContent = `${names[day]}: ${hours(seconds)}`; });
      for (const off of ['pointerleave', 'blur']) petal.addEventListener(off, () => { caption.textContent = rest; });
      const [x, y] = point(mid, 100).split(',');
      wheel.append(petal, svg('text', { x, y: Number(y) + 4 }, names[day]));
    });
    return el('section', { class: 'pane' }, el('header', {}, el('h3', {}, 'Weekly rhythm'), caption), wheel);
  }

  // The year so far, as story slides you tap through.
  function wrapped(data, memory) {
    const y = data.year;
    const slides = [];
    const slide = (title, big, small) => slides.push({ title, big, small });
    if (y) {
      slide(`Your ${y.year} so far`, hours(y.seconds), `${plural(y.sessions, 'session')}, ${plural(y.books, 'book')} opened, ${y.finished} finished`);
      if (y.author) slide('Most heard author', y.author, y.genre ? `Mostly ${y.genre}` : 'Your favourite voice on the page');
      if (y.narrator) slide('Your narrator', y.narrator, 'The voice you spent the most time with');
      if (y.month >= 0) slide('Peak month', new Date(2000, y.month, 1).toLocaleDateString([], { month: 'long' }), 'When you listened the most');
    }
    const days = data.duration / 86400;
    slide('Non-stop', `${days < 10 ? days.toFixed(1) : Math.round(days)} days`, 'How long your library would play without a pause');
    const longest = [...data.books].sort((a, b) => b.duration - a.duration)[0];
    if (longest) slide('Your longest listen', longest.title, `${hours(longest.duration)}${longest.author ? `, by ${longest.author}` : ''}`);

    const card = el('button', { type: 'button', class: 'wrapped' });
    const show = () => {
      const i = memory.slide = (memory.slide || 0) % slides.length, s = slides[i];
      card.className = `wrapped tone${i % 4}`;
      card.replaceChildren(
        el('span', { class: 'steps', 'aria-hidden': 'true' }, ...slides.map((_, n) => el('i', { class: n <= i ? 'seen' : '' }))),
        el('span', { class: 'title' }, s.title),
        el('strong', { class: s.big.length > 14 ? 'long' : '' }, s.big),
        el('span', { class: 'small' }, s.small),
        el('span', { class: 'fan', 'aria-hidden': 'true' }, ...data.books.slice(0, 4).map(b => art(b, 'card-art'))),
        el('span', { class: 'sr' }, `${i + 1} of ${slides.length}, press for the next`));
    };
    card.addEventListener('click', () => { memory.slide++; show(); });
    show();
    return card;
  }

  // The record spins while the dock plays.
  Home.onPlaying = playing => {
    for (const stage of document.querySelectorAll('.stage')) stage.classList.toggle('live', playing);
  };

  // Open with the book the home tile showed, so the tile can turn into it.
  try {
    const book = JSON.parse(Home.store.get('tile:audiobookshelf')).d.books[0];
    if (book?.id) room.replaceChildren(nowPlaying({ books: [book], days: {}, player: false }));
  } catch { /* nothing kept yet */ }

  const memory = {};
  Home.poll('/widgets/audiobookshelf', 60,
    data => room.replaceChildren(nowPlaying(data), wrapped(data, memory), shelf(data), calendar(data), rhythm(data)),
    () => { if (!room.querySelector('.stage')) room.replaceChildren(el('p', { class: 'note' }, 'Audiobookshelf did not answer. Trying again in a minute; the server log has the reason.')); });
})();
