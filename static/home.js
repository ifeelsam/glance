// The front page: what is broken, the apps, and the server.
(() => {
  const { el, store, span, bytes, hours, plural, percent, bar, poll } = Home;
  const $ = id => document.getElementById(id);
  const page = document.body.dataset, local = page.local === 'true';
  const apps = [...document.querySelectorAll('.app[data-name]')];
  const list = names => names.length < 3 ? names.join(' and ') : `${names[0]}, ${names[1]} and ${names.length - 2} more`;

  // ---------- Status: healthy apps say nothing, broken ones stand out ----------
  // Away from home a dead public link is as good as a dead app.
  const broken = s => !s.up || (!local && s.public === 'down');

  function showStatus(statuses) {
    Home.status = statuses;
    const byName = new Map(statuses.map(s => [s.name, s]));
    for (const app of apps) {
      const s = byName.get(app.dataset.name), shut = app.classList.contains('shut');
      const down = !!s && !shut && broken(s);
      const note = app.querySelector('.open small');
      if (down) { note.dataset.was ??= note.textContent; note.textContent = s.up ? 'Link down' : (age => age < 60 ? 'Just went down' : `Down ${span(age)}`)(Date.now() / 1000 - s.since); }
      else if (note.dataset.was !== undefined) { note.textContent = note.dataset.was; delete note.dataset.was; }
      app.classList.toggle('down', down);
      draw(app);
    }
    if (!statuses.length) return;

    const shown = name => apps.some(a => a.dataset.name === name && !a.classList.contains('shut'));
    const bad = statuses.filter(s => broken(s) && shown(s.name)).map(s => s.name);
    $('say').textContent = !bad.length ? 'Everything is up.' : `${list(bad)} ${bad.length > 1 ? 'are' : 'is'} down.`;

    const fix = $('fix'), app = bad.length === 1 && apps.find(a => a.dataset.name === bad[0]);
    fix.hidden = !app;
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
  const value = (stats, label) => stats.find(s => s.label === label)?.value;

  const tiles = {
    immich: stats => [value(stats, 'Photos'), 'photos', `and ${value(stats, 'Videos')} videos, ${value(stats, 'Storage used').replace('.0 ', ' ').replace('iB', 'B')}`],
    jellyfin: stats => {
      const playing = value(stats, 'Playing now'), library = `${value(stats, 'Movies')} movies and ${value(stats, 'Series')} series`;
      return playing !== '0' ? [`${playing} playing`, '', library] : [value(stats, 'Movies'), 'movies', `and ${value(stats, 'Series')} series`];
    },
  };

  // A broken app drops back to a plain tile: stale numbers would only mislead.
  function draw(app) {
    const kind = app.dataset.live, d = data.get(app);
    if (!kind) return;
    const open = app.querySelector('.open'), words = app.querySelector('.words');
    const key = app.classList.contains('down') || !d ? '' : JSON.stringify(d);
    if (open.dataset.key === key) return;
    open.dataset.key = key;
    open.querySelector('.big, .book')?.remove();
    words.hidden = false;
    if (!key) return;
    if (kind === 'audiobookshelf') {
      const b = d.books.filter(x => x.played && !x.finished && x.progress > 0).sort((x, y) => y.played - x.played)[0] || d.books[0];
      if (!b) return;
      words.hidden = true;
      open.prepend(el('span', { class: 'book' }, Home.cover(b), el('span', { class: 'facts' }, el('b', {}, b.title),
        el('span', { class: 'line' }, el('span', {}, b.author), el('span', {}, b.progress ? `${hours(b.duration - b.current)} left` : hours(b.duration))), bar(b.progress * 100))));
      return;
    }
    const [big, unit, small] = tiles[kind](d);
    open.prepend(el('span', { class: 'big' }, big));
    words.querySelector('small').textContent = [unit, small].filter(Boolean).join(' ');
  }
  for (const app of apps) {
    if (!app.dataset.live) continue;
    poll(`/widgets/${app.dataset.live}`, app.dataset.live === 'audiobookshelf' ? 120 : 60,
      d => { data.set(app, d); draw(app); }, () => { data.delete(app); draw(app); });
  }

  showStatus(JSON.parse($('known').textContent) || []);
  poll('/status', 30, showStatus);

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

  // ---------- Details: the dots, or hold a tile on a touch screen ----------
  for (const app of apps) {
    const open = () => Home.details(app.dataset.name);
    app.querySelector('.more').addEventListener('click', open);
    let timer, held = false, at;
    app.addEventListener('pointerdown', event => {
      held = false;
      if (event.pointerType !== 'touch') return;
      at = [event.clientX, event.clientY];
      timer = setTimeout(() => { held = true; open(); }, 500);
    });
    const stop = () => clearTimeout(timer);
    app.addEventListener('pointermove', event => { if (at && Math.hypot(event.clientX - at[0], event.clientY - at[1]) > 10) stop(); });
    for (const name of ['pointerup', 'pointercancel', 'pointerleave']) app.addEventListener(name, stop);
    app.addEventListener('contextmenu', event => { if (event.pointerType === 'touch' || held) event.preventDefault(); });
    app.addEventListener('click', event => { if (held) { event.preventDefault(); held = false; } }, true);
  }

  // ---------- Server: three numbers, more when opened, nothing when off ----------
  const server = $('server'), panel = $('panel'), figures = server.querySelector('.figures');
  let stops = [], vitals = null, memory = null;
  const hot = p => p >= 90;

  function drawServer() {
    const v = vitals, open = !panel.hidden;
    if (store.get('stats-off')) return figures.replaceChildren(el('span', {}, 'Stats are off'));
    if (!v) return;
    const disks = v.disks.map(d => ({ ...d, p: d.used / (d.total || 1) * 100 })), worst = Math.max(0, ...disks.map(d => d.p));
    const ram = v.memUsed / v.memTotal * 100;
    figures.replaceChildren(...[['CPU', v.cpu], ['Memory', ram], ['Disk', worst]].map(([name, p]) =>
      el('span', {}, name, el('b', { class: hot(p) ? 'high' : undefined }, percent(p)))));
    if (!open) return;

    const stat = (name, big, note, p, limit = 90) => el('div', { class: `stat${p >= limit ? ' hot' : ''}` },
      el('div', { class: 'line' }, el('span', {}, name), el('span', {}, note)), el('b', {}, big), bar(p));
    const controls = page.controls === 'true' && el('a', { class: 'textual', href: '/containers' }, 'Manage containers');
    const off = el('button', { type: 'button', class: 'textual' }, 'Turn off stats');
    off.addEventListener('click', () => { store.set('stats-off', '1'); toggle(false); });
    const focused = panel.contains(document.activeElement) && document.activeElement.textContent;
    panel.replaceChildren(
      el('div', { class: 'stats' },
        stat('CPU', percent(v.cpu), plural(v.cores.length, 'core'), v.cpu),
        stat('Memory', bytes(v.memUsed), `of ${bytes(v.memTotal)}`, ram),
        ...disks.map(d => stat(d.path === '/' ? 'Disk' : d.path, `${bytes(d.total - d.used)} free`, `of ${bytes(d.total)}`, d.p)),
        v.temp ? stat('Hottest sensor', `${Math.round(v.temp)}°`, 'alert at 85°', v.temp, 85) : null),
      memory?.length ? el('ul', { class: 'memory', 'aria-label': 'Memory by container' }, ...memory.slice(0, 7).map(c =>
        el('li', {}, el('span', {}, c.name), bar(c.bytes / memory[0].bytes * 100), el('span', {}, bytes(c.bytes))))) : '',
      el('footer', {},
        el('p', {}, `On for ${span(v.uptime)}. Network: ${bytes(v.rx)}/s in, ${bytes(v.tx)}/s out.`,
          matchMedia('(hover: none)').matches ? ' Hold an app for its uptime, logs and controls.' : ''), controls, off));
    if (focused) [...panel.querySelectorAll('a, button')].find(x => x.textContent === focused)?.focus();
  }

  // Closed, it looks every 20 seconds. Open, every 5, and asks Docker too.
  function watch() {
    for (const stop of stops) stop();
    stops = [];
    drawServer();
    if (store.get('stats-off')) return;
    stops.push(poll('/widgets/system', panel.hidden ? 20 : 5, v => { vitals = v; drawServer(); },
      () => { vitals = null; figures.replaceChildren(el('span', {}, 'No stats, see the log')); }));
    if (!panel.hidden && page.memory === 'true') stops.push(poll('/widgets/memory', 20, m => { memory = m.filter(c => c.bytes > 0); drawServer(); }));
  }
  function toggle(open) {
    panel.hidden = !open;
    server.setAttribute('aria-expanded', String(open));
    watch();
    if (open) panel.scrollIntoView({ block: 'nearest' });
  }
  server.addEventListener('click', () => {
    if (store.get('stats-off')) { store.set('stats-off', null); return toggle(false); }
    toggle(panel.hidden);
  });
  watch();

  // ---------- Setup check: shown only when there is something to fix ----------
  if (local && page.memory === 'true') poll('/widgets/setup', 300, setup => {
    const box = $('setup');
    box.hidden = !setup.mismatches.length && !setup.found.length;
    const copy = text => {
      const button = el('button', { type: 'button', class: 'btn' }, 'Copy config');
      button.addEventListener('click', async () => {
        // The clipboard needs HTTPS; over plain LAN HTTP, show the text instead.
        try { await navigator.clipboard.writeText(text); button.textContent = 'Copied'; } catch { button.replaceWith(el('code', {}, text)); }
      });
      return button;
    };
    box.replaceChildren(el('ul', { class: 'fixes' },
      ...setup.mismatches.map(m => el('li', {},
        el('span', {}, el('b', {}, `${m.service} may have the wrong port`), el('small', {}, `The config says ${m.configured}, but the container publishes ${m.suggested.join(' or ')}`)),
        copy(m.suggested[0]))),
      ...setup.found.map(f => el('li', {},
        el('span', {}, el('b', {}, `${f.container} isn’t on this page`), el('small', {}, `It’s running with port ${f.port} open. Add it to "services" in the config.`)),
        copy(f.snippet)))));
  });
})();
