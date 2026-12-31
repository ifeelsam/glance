// The front page: what is broken, the apps, and the server.
(() => {
  const { el, icon, store, span, bytes, hours, plural, percent, bar, poll } = Home;
  const $ = id => document.getElementById(id);
  const page = document.body.dataset, local = page.local === 'true';
  const apps = [...document.querySelectorAll('.app[data-name]')];
  const list = names => names.length < 3 ? names.join(' and ') : `${names[0]}, ${names[1]} and ${names.length - 2} more`;

  // ---------- Status: healthy apps say nothing, broken ones stand out ----------
  // Away from home a dead public link is as good as a dead app.
  const broken = s => !s.up || (!local && s.public === 'down');

  let starting = null; // { name, until } while a restarted app comes back

  function showStatus(statuses) {
    Home.status = statuses;
    if (starting && (Date.now() > starting.until || statuses.find(s => s.name === starting.name)?.up)) follow(null);
    const byName = new Map(statuses.map(s => [s.name, s]));
    for (const app of apps) {
      const s = byName.get(app.dataset.name), shut = app.classList.contains('shut');
      const down = !!s && !shut && broken(s);
      const note = app.querySelector('.open small');
      const back = down && starting?.name === app.dataset.name;
      if (down) { note.dataset.was ??= note.textContent; note.textContent = back ? 'Starting' : s.up ? 'Link down' : (age => age < 60 ? 'Just went down' : `Down ${span(age)}`)(Date.now() / 1000 - s.since); }
      else if (note.dataset.was !== undefined) { note.textContent = note.dataset.was; delete note.dataset.was; }
      app.classList.toggle('down', down && !back);
      app.classList.toggle('starting', back);
      draw(app);
    }
    Home.onStatus?.();
    if (!statuses.length) return;

    const shown = name => apps.some(a => a.dataset.name === name && !a.classList.contains('shut'));
    const bad = statuses.filter(s => broken(s) && shown(s.name)).map(s => s.name);
    const only = bad.length === 1 && starting?.name === bad[0];
    $('say').textContent = only ? `${bad[0]} is starting.` : !bad.length ? 'Everything is up.' : `${list(bad)} ${bad.length > 1 ? 'are' : 'is'} down.`;

    const fix = $('fix'), app = bad.length === 1 && apps.find(a => a.dataset.name === bad[0]);
    fix.hidden = !app || only;
    if (app) {
      const restart = page.controls === 'true' && !!app.dataset.container && !byName.get(bad[0]).up;
      fix.textContent = restart ? 'Restart' : 'Details';
      fix.onclick = () => Home.details(bad[0], restart);
    }

    const notes = [];
    const unreachable = local ? statuses.filter(s => s.up && s.public === 'down').map(s => s.name) : [];
    const reachable = statuses.filter(s => s.up && (s.public === 'up' || s.public === 'down')).length;
    if (unreachable.length > 1 && unreachable.length === reachable) notes.push('None of your public links work right now. Check the tunnel.');
    else if (unreachable.length) notes.push(`${list(unreachable)} won’t open away from home: the public link is down.`);
    const shut = apps.filter(a => a.classList.contains('shut')).length;
    if (shut) notes.push(shut === 1 ? 'The dimmed app only opens at home.' : `The ${shut} dimmed apps only open at home.`);
    $('notes').replaceChildren(...notes.map(text => el('p', {}, text)));
  }

  // ---------- Live tiles ----------
  const data = new Map(); // app element -> its latest widget data
  const photos = new Map(); // app element -> today's photo, if there is one

  // Tiles open with what they showed last time, so nothing pops in. Anything
  // older than a day is left out.
  const today = new Date().toDateString();
  const recall = key => { try { const kept = JSON.parse(store.get(key)); return Date.now() - kept.at < 864e5 ? kept : null; } catch { return null; } };
  const keep = (key, d) => store.set(key, d === null ? null : JSON.stringify({ at: Date.now(), day: today, d }));
  const current = books => books.filter(b => b.played && !b.finished && b.progress > 0).sort((a, b) => b.played - a.played)[0] || books[0];
  const value = (stats, label) => stats.find(s => s.label === label)?.value;

  const tiles = {
    immich: stats => [value(stats, 'Photos'), 'photos', `and ${value(stats, 'Videos')} videos, ${value(stats, 'Storage used').replace('.0 ', ' ').replace('iB', 'B')}`],
    jellyfin: stats => {
      const playing = value(stats, 'Playing now'), library = `${value(stats, 'Movies')} movies and ${value(stats, 'Series')} series`;
      const title = value(stats, 'Title');
      const art = value(stats, 'Art') && `/art/jellyfin/${encodeURIComponent(value(stats, 'Art'))}`;
      if (title) return [title, '', value(stats, 'Part') || (playing === '1' ? 'Playing now' : `${playing} playing`), value(stats, 'Progress'), art];
      const latest = value(stats, 'Latest');
      if (latest) return [latest, '', 'Just added', undefined, art];
      return playing !== '0' ? [`${playing} playing`, '', library] : [value(stats, 'Movies'), 'movies', `and ${value(stats, 'Series')} series`];
    },
    // Requests: what waits for a decision, else what is on the way, else the total.
    jellyseerr: stats => {
      const waiting = Number(value(stats, 'Waiting')), moving = Number(value(stats, 'On the way')), title = value(stats, 'Title');
      const art = value(stats, 'Art') && `/tmdb/w780/${encodeURIComponent(value(stats, 'Art'))}`;
      const more = n => title && n > 1 ? `${title} and ${n - 1} more` : title;
      if (waiting) return [`${waiting} waiting`, '', more(waiting) || 'for your approval', undefined, art];
      if (moving) return [`${moving} on the way`, '', more(moving) || 'being fetched', undefined, art];
      return [value(stats, 'Requests'), 'requests', `${value(stats, 'Movies')} movies, ${value(stats, 'Shows')} shows`, undefined, art];
    },
  };

  // A broken app drops back to a plain tile: stale numbers would only mislead.
  function draw(app) {
    const kind = app.dataset.live, d = data.get(app);
    if (!kind) return;
    const open = app.querySelector('.open'), words = app.querySelector('.words');
    const photo = photos.get(app), off = app.classList.contains('down') || !(d || photo);
    const key = off ? '' : JSON.stringify([d, photo]);
    if (open.dataset.key === key) return;
    open.dataset.key = key;
    for (const old of open.querySelectorAll('.big, .book, .photo, .backdrop, .open > .bar, .when')) old.remove();
    words.hidden = false;
    app.classList.toggle('pictured', !!key && !!photo);
    app.classList.remove('art');
    if (app.dataset.href !== undefined) open.href = app.dataset.href;
    if (!key) return;
    if (photo) {
      // Opens on the photo itself; the app is one step back from there.
      app.dataset.href ??= open.href;
      open.href = `${app.dataset.href.replace(/\/+$/, '')}/photos/${photo.id}`;
      words.hidden = true;
      const ago = new Date().getFullYear() - photo.year;
      const image = el('img', { class: 'photo', src: `/photos/${photo.id}`, alt: '' });
      image.addEventListener('error', () => { photos.delete(app); draw(app); });
      open.prepend(image, el('span', { class: 'when' }, `${plural(ago, 'year')} ago today`));
      return;
    }
    if (kind === 'audiobookshelf') {
      const b = d.books[0];
      if (!b) return;
      words.hidden = true;
      // The cover, blurred, fills the tile behind the sharp one.
      const glow = el('img', { class: 'backdrop', src: `/covers/${encodeURIComponent(b.id)}`, alt: '' });
      glow.addEventListener('load', () => app.classList.add('art'));
      glow.addEventListener('error', () => glow.remove());
      open.prepend(glow);
      open.append(el('span', { class: 'book' }, Home.cover(b), el('span', { class: 'facts' }, el('b', {}, b.title),
        el('span', { class: 'line' }, el('span', {}, b.author), el('span', {}, b.progress ? `${hours(b.duration - b.current)} left` : hours(b.duration))), bar(b.progress * 100))));
      return;
    }
    const [big, unit, small, progress, art] = tiles[kind](d);
    open.prepend(el('span', { class: `big${big.length > 12 ? ' long' : ''}` }, big));
    if (art) {
      const image = el('img', { class: 'backdrop sharp', src: art, alt: '' });
      image.addEventListener('load', () => app.classList.add('art'));
      image.addEventListener('error', () => image.remove());
      open.prepend(image);
    }
    if (progress !== undefined) open.append(bar(progress));
    words.querySelector('small').textContent = [unit, small].filter(Boolean).join(' ');
  }
  for (const app of apps) {
    const kind = app.dataset.live;
    if (!kind) continue;
    const known = recall(`tile:${kind}`);
    if (known) data.set(app, known.d);
    poll(`/widgets/${kind}`, kind === 'audiobookshelf' ? 120 : 60, d => {
      // Only the book on the tile matters here, not the whole shelf.
      if (kind === 'audiobookshelf') d = { books: [current(d.books)].filter(Boolean) };
      data.set(app, d);
      keep(`tile:${kind}`, d);
      draw(app);
    }, answered => { if (answered) { data.delete(app); draw(app); } });

    if (kind !== 'immich' || page.photos !== 'true') continue;
    const photo = recall('tile:photo');
    if (photo?.day === today) photos.set(app, photo.d);
    poll('/widgets/photos', 1800, list => {
      // A different one each time the page opens, and the same one while it is open.
      const pick = list[Math.floor(Math.random() * list.length)];
      if (pick) photos.set(app, pick); else photos.delete(app);
      keep('tile:photo', pick || null);
      draw(app);
    });
  }

  // Losing the server must not look like good news. A sign-in that ran out looks
  // the same from here, and a reload fixes that too.
  let heard = Date.now(), misses = 0;
  function lost() {
    if (++misses < 2) return; // one hiccup is nothing
    $('say').textContent = 'Can’t reach the server.';
    $('notes').replaceChildren(el('p', {}, `The tiles are from ${new Date(heard).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}. Still trying.`));
    const fix = $('fix');
    fix.hidden = false;
    fix.textContent = 'Reload';
    fix.onclick = () => location.reload();
  }
  let stopStatus;
  const watchStatus = every => {
    stopStatus?.();
    stopStatus = poll('/status', every, s => showStatus(s), lost, () => {
      heard = Date.now();
      misses = 0;
      if (starting && heard > starting.until) showStatus(Home.status);
    });
  };
  function follow(name) {
    starting = name && { name, until: Date.now() + 60000 };
    watchStatus(name ? 2 : 30);
  }
  // Called by the details panel once Docker has started something.
  Home.started = name => {
    if (Home.status.find(s => s.name === name)?.up !== false) return;
    follow(name);
    showStatus(Home.status);
  };
  showStatus(JSON.parse($('known').textContent) || []);
  watchStatus(30);

  // An open page keeps its links when you walk out of the door, so ask again
  // whenever it is looked at.
  async function moved() {
    if (document.hidden) return;
    try {
      const res = await fetch('/net', { signal: AbortSignal.timeout(8000) });
      if (res.ok && (await res.json()).local !== local) location.reload();
    } catch { /* offline; the next look tries again */ }
  }
  document.addEventListener('visibilitychange', moved);
  addEventListener('pageshow', event => { if (event.persisted) moved(); });

  // ---------- Find ----------
  // Letters in order are enough: "jf" finds Jellyfin. Tighter matches rank first.
  function score(query, text) {
    const t = text.toLowerCase(), whole = t.indexOf(query);
    if (whole >= 0) return whole;
    let from = 0, first = -1;
    for (const letter of query.replaceAll(' ', '')) {
      const found = t.indexOf(letter, from);
      if (found < 0) return Infinity;
      if (first < 0) first = found;
      from = found + 1;
    }
    return 100 + from - first;
  }
  const find = $('find');
  function search() {
    const query = find.value.trim().toLowerCase();
    let best = null, low = Infinity;
    for (const app of apps) {
      const group = app.dataset.group.toLowerCase().startsWith(query) ? 500 : Infinity;
      const s = query ? Math.min(score(query, app.dataset.name), group) : 0;
      app.classList.toggle('miss', s === Infinity);
      app.classList.remove('first');
      if (query && s < low && app.querySelector('a[href]')) { low = s; best = app; }
    }
    best?.classList.add('first');
    return best;
  }
  find.addEventListener('input', search);
  find.addEventListener('keydown', event => {
    if (event.key === 'Enter') { event.preventDefault(); search()?.querySelector('a[href]').click(); }
    if (event.key === 'Escape') { find.value = ''; search(); find.blur(); }
  });
  document.addEventListener('keydown', event => {
    if ($('drawer').open || event.target.matches('input, textarea')) return;
    if ((event.key.toLowerCase() === 'k' && (event.metaKey || event.ctrlKey)) || event.key === '/') { event.preventDefault(); find.focus(); find.select(); }
  });
  addEventListener('pageshow', () => { find.value = ''; search(); });

  // ---------- A tile that is down opens its panel, not a page that cannot load ----------
  // Modifier clicks still follow the link, for the odd time it is wanted.
  document.querySelector('.apps').addEventListener('click', event => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const app = event.target.closest('.app[data-name]');
    if (!app || !event.target.closest('a.open') || !(app.classList.contains('down') || app.classList.contains('starting'))) return;
    event.preventDefault();
    Home.details(app.dataset.name);
  });

  // ---------- Details: the dots, or hold a tile on a touch screen ----------
  for (const app of apps) {
    const open = () => Home.details(app.dataset.name);
    app.querySelector('.more').addEventListener('click', open);
    let timer, held = false, at;
    app.addEventListener('pointerdown', event => {
      held = false;
      if (event.pointerType !== 'touch') return;
      at = [event.clientX, event.clientY];
      timer = setTimeout(() => { held = true; navigator.vibrate?.(14); store.set('hint-hold', '1'); open(); }, 450);
    });
    const stop = () => clearTimeout(timer);
    app.addEventListener('pointermove', event => { if (at && Math.hypot(event.clientX - at[0], event.clientY - at[1]) > 10) stop(); });
    for (const name of ['pointerup', 'pointercancel', 'pointerleave']) app.addEventListener(name, stop);
    app.addEventListener('contextmenu', event => { if (event.pointerType === 'touch' || held) event.preventDefault(); });
    app.addEventListener('click', event => { if (held) { event.preventDefault(); held = false; } }, true);
  }

  // ---------- A touch screen has no dots to find, so say once that a tile can be held ----------
  if (matchMedia('(hover: none)').matches && !store.get('hint-hold') && apps.length) {
    const hint = el('p', { class: 'hint', role: 'status' }, 'Hold an app for details and restart');
    document.body.append(hint);
    const gone = () => { hint.remove(); store.set('hint-hold', '1'); };
    setTimeout(gone, 7000);
    document.addEventListener('pointerdown', gone, { once: true });
  }

  // ---------- Server: fills what is left of the last row ----------
  const grid = document.querySelector('.apps'), serverTile = grid.querySelector('.server');
  function fit() {
    if (!serverTile) return;
    serverTile.style.gridColumn = '';
    const cols = getComputedStyle(grid).gridTemplateColumns.split(' ').filter(Boolean).length;
    const gap = parseFloat(getComputedStyle(grid).columnGap) || 0, cell = (grid.clientWidth - gap * (cols - 1)) / cols;
    const others = [...grid.querySelectorAll('.app:not(.server)')];
    if (!others.length || cols < 2) return;
    const last = Math.max(...others.map(a => a.offsetTop));
    let used = 0;
    for (const a of others) if (a.offsetTop <= last && a.offsetTop + a.offsetHeight > last) used += Math.round((a.offsetWidth + gap) / (cell + gap));
    const free = cols - (used % cols);
    serverTile.style.gridColumn = `span ${free === 0 || free === cols ? cols : free}`;
  }
  fit();
  let fitting = 0;
  addEventListener('resize', () => { cancelAnimationFrame(fitting); fitting = requestAnimationFrame(fit); });

  // ---------- Server: a way into the control center, with three numbers ----------
  const figures = $('figures'), fleet = $('fleet');
  if (store.get('stats-off')) figures.hidden = true;
  else poll('/widgets/system', 20, v => {
    const worst = Math.max(0, ...v.disks.map(d => d.used / (d.total || 1) * 100));
    const rows = [['CPU', v.cpu, percent(v.cpu)], ['Memory', v.memUsed / v.memTotal * 100], ['Disk', worst]];
    // The sensor closest to its own limit, so a hot drive is not hidden by a cool CPU.
    const hot = (v.temps || []).map(s => ({ ...s, ratio: s.c / (s.limit || 85) })).sort((a, b) => b.ratio - a.ratio)[0];
    if (hot) rows.push(['Temp', hot.ratio * 100, `${Math.round(hot.c)}°`, hot.ratio >= .85]);
    figures.replaceChildren(...rows.map(([name, p, text, high]) =>
      el('span', { class: `figure${(high ?? p >= 90) ? ' high' : ''}` }, el('span', {}, name), el('b', {}, text || percent(p)), bar(p))));
    figures.dataset.n = rows.length;
  }, answered => { if (answered) figures.replaceChildren(el('span', { class: 'note' }, 'No stats, see the log')); });
  if (page.docker === 'true') poll('/api/control/summary', 30, s => {
    // Numbers with icons, so a narrow tile can drop the words and keep the meaning.
    const word = (n, one, many) => el('span', { class: 'w' }, n === 1 ? ` ${one}` : ` ${many}`);
    fleet.replaceChildren(
      el('b', { class: 'run', title: `${s.running} running` }, icon('play'), el('span', {}, String(s.running)), word(s.running, 'running', 'running')),
      s.updates ? el('span', { class: 'badge', title: plural(s.updates, 'update') }, icon('update'), el('span', {}, String(s.updates)), word(s.updates, 'update', 'updates')) : '');
  }, () => { fleet.replaceChildren(el('b', {}, 'Server')); });

  // ---------- Setup check: shown only when there is something to fix ----------
  // "Don't show this again" is kept by the server, so it holds on every device. It
  // is for helpers and workers that are not apps, such as Nextcloud AIO's containers.
  let setup = null, showHidden = false;
  const copy = text => {
    const button = el('button', { type: 'button', class: 'btn' }, 'Copy config');
    button.addEventListener('click', async () => {
      // The clipboard needs HTTPS; over plain LAN HTTP, show the text instead.
      try { await navigator.clipboard.writeText(text); button.textContent = 'Copied'; } catch { button.replaceWith(el('code', {}, text)); }
    });
    return button;
  };
  async function ignore(found, on, button) {
    button.disabled = true;
    const res = await fetch('/api/setup/ignore', { method: 'POST', body: new URLSearchParams({ name: found.container, ignore: on ? '1' : '0' }) }).catch(() => null);
    if (res?.ok) { found.ignored = on; drawSetup(); return; }
    button.disabled = false;
    button.textContent = 'Could not save';
  }
  // "Add to page" asks the server to put the container on the page. It works out the
  // address itself, and needs a paired device because everyone sees the new tile.
  async function add(found, button) {
    button.disabled = true;
    const res = await Devices.call('POST', `/api/setup/add?container=${encodeURIComponent(found.container)}`);
    if (res?.ok) { location.reload(); return; }
    button.disabled = false;
    if (res) Devices.toast(await Devices.reason(res, 'Could not add that.'), 'bad');
  }
  const addButton = f => {
    const b = el('button', { type: 'button', class: 'btn solid' }, 'Add to page');
    b.addEventListener('click', () => add(f, b));
    return b;
  };
  function drawSetup() {
    const box = $('setup');
    const shown = setup.found.filter(f => !f.ignored || showHidden), away = setup.found.filter(f => f.ignored).length;
    box.hidden = !setup.mismatches.length && !shown.length;
    box.replaceChildren(el('ul', { class: 'fixes' },
      ...setup.mismatches.map(m => el('li', {},
        el('span', {}, el('b', {}, `${m.service} may have the wrong port`), el('small', {}, `The config says ${m.configured}, but the container publishes ${m.suggested.join(' or ')}`)),
        copy(m.suggested[0]))),
      ...shown.map(f => {
        const button = el('button', { type: 'button', class: 'textual quiet' }, f.ignored ? 'Show again' : 'Don’t show again');
        button.addEventListener('click', () => ignore(f, !f.ignored, button));
        return el('li', { class: f.ignored ? 'muted' : '' },
          el('span', {}, el('b', {}, `${f.container} isn’t on this page`), el('small', {}, f.ignored ? 'You chose not to be told about this one.' : `It’s running with port ${f.port} open. Add it to the page, or choose Don’t show again for helpers that are not apps.`)),
          el('span', { class: 'acts' }, button, f.ignored ? null : copy(f.snippet), f.ignored ? null : addButton(f)));
      })),
      ...(away && !showHidden ? [el('button', { type: 'button', class: 'textual quiet more-hidden' }, `Show ${away} hidden`)] : []));
    box.querySelector(':scope > .more-hidden')?.addEventListener('click', () => { showHidden = true; drawSetup(); });
  }
  if (local && page.memory === 'true') poll('/widgets/setup', 300, data => { setup = data; drawSetup(); });
})();
