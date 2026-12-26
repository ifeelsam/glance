// The control center: the server's vitals and every container, with start, stop,
// restart, logs and updates. It is built to fit a whole server on one screen: a
// row says only what is unusual, and the rest is one press away. Rows are patched
// in place, so nothing jumps while you look at it.
(() => {
  const { el, icon, bytes, span, plural, store, poll } = Home;
  const $ = id => document.getElementById(id);
  const page = document.body.dataset;

  let boxes = []; // every container, as the server last said

  // ---------- The server ----------
  let cpuNow = 0, history = [], memoryUsed = 0, hostMemory = 0;
  const EVERY = 5; // seconds between readings in the history
  function spark() {
    const n = history.length;
    if (n < 2) return;
    const top = Math.max(20, ...history) * 1.12; // a quiet server still shows its shape
    const xy = history.map((v, i) => `${(i / (n - 1) * 100).toFixed(2)},${(40 - v / top * 38).toFixed(2)}`);
    $('spark').querySelector('.line').setAttribute('d', `M${xy.join('L')}`);
    $('spark').querySelector('.area').setAttribute('d', `M0,40L${xy.join('L')}L100,40Z`);
  }
  // Point at the graph to read any moment of it.
  let reading = null;
  function readCPU() {
    const at = reading === null ? -1 : Math.round(reading * (history.length - 1)), on = at >= 0 && history.length > 1;
    $('v-cpu').textContent = `${Math.round(on ? history[at] : cpuNow)}%`;
    const back = (history.length - 1 - at) * EVERY;
    $('v-cpu-note').textContent = on ? (back < 10 ? 'now' : back < 60 ? `${back} seconds ago` : `${plural(Math.round(back / 60), 'minute')} ago`) : busiest();
    const hair = $('spark').querySelector('.hair');
    hair.style.opacity = on ? 1 : 0;
    if (on) for (const x of ['x1', 'x2']) hair.setAttribute(x, at / (history.length - 1) * 100);
  }
  $('c-cpu').addEventListener('pointermove', event => {
    const box = $('spark').getBoundingClientRect();
    reading = Math.max(0, Math.min(1, (event.clientX - box.left) / box.width));
    readCPU();
  });
  $('c-cpu').addEventListener('pointerleave', () => { reading = null; readCPU(); });
  // busiest names the container behind the load, when one stands out.
  function busiest() {
    const top = boxes.filter(b => b.cpu >= 10).sort((a, b) => b.cpu - a.cpu)[0];
    return top ? `mostly ${top.title}` : '';
  }

  poll('/widgets/system', 3, v => {
    cpuNow = v.cpu;
    history = v.history?.length > 1 ? v.history : [...history, v.cpu].slice(-120);
    [hostMemory, memoryUsed] = [v.memTotal, v.memUsed];
    $('c-cpu').title = `${plural(v.cores.length, 'core')}, load ${v.load.join(', ')}`;
    spark();
    readCPU();
    const [used, total] = [bytes(v.memUsed), bytes(v.memTotal)], unit = total.split(' ')[1];
    $('v-mem').textContent = used.endsWith(unit) ? used.split(' ')[0] : used;
    $('v-mem-note').textContent = `of ${total}`;
    $('v-mem-bar').style.width = `${v.memUsed / v.memTotal * 100}%`;
    $('c-mem').classList.toggle('hot', v.memUsed / v.memTotal >= .9);
    const worst = v.disks.reduce((a, d) => (d.used / d.total > a.used / a.total ? d : a), v.disks[0] || { used: 0, total: 1 });
    $('v-disk').textContent = `${bytes(worst.total - worst.used)} free`;
    $('c-disk').title = v.disks.map(d => `${d.path}: ${bytes(d.total - d.used)} free of ${bytes(d.total)}`).join('\n');
    ring($('v-disk-ring'), worst.used / worst.total, worst.used / worst.total >= .9 ? 'hot' : '');
    $('v-up').textContent = span(v.uptime);
    $('v-rx').textContent = `${bytes(v.rx)}/s`;
    $('v-tx').textContent = `${bytes(v.tx)}/s`;
    drawTemps(v.temps || []);
    drawShares();
  });
  const ring = (node, part, state) => { node.className = `ring ${state}`; node.style.setProperty('--p', Math.min(100, part * 100).toFixed(1)); };

  // ---------- Temperatures: a ring per chip, full at what the chip says is too hot ----------
  const heats = new Map();
  const FALLBACK = { CPU: 95, NVMe: 75, Drive: 55, GPU: 90 }; // for chips that give no limit
  function drawTemps(list) {
    const wanted = new Set(list.map(s => s.label));
    for (const [label, h] of heats) if (!wanted.has(label)) { h.node.remove(); heats.delete(label); }
    for (const s of list) {
      let h = heats.get(s.label);
      if (!h) {
        h = { deg: el('span'), ring: el('i', { class: 'ring' }) };
        h.node = el('div', {}, el('dt', {}, s.label === 'CPU' ? 'CPU temp' : s.label), el('dd', {}, h.ring, h.deg));
        heats.set(s.label, h);
        $('facts').append(h.node);
      }
      const limit = s.limit || FALLBACK[s.label.split(' ')[0]] || 85, ratio = s.c / limit;
      const state = ratio >= .85 ? 'hot' : ratio >= .7 ? 'warm' : 'cool';
      ring(h.ring, ratio, state);
      h.deg.textContent = `${Math.round(s.c)}°${state === 'cool' ? '' : ` ${state}`}`; // a word as well as a colour
      h.node.title = `${s.label} is ${state}. Its limit is ${Math.round(limit)}°.`;
    }
  }

  const statsOff = $('stats-off');
  const label = () => { statsOff.textContent = store.get('stats-off') ? 'Show server stats on the home page' : 'Hide server stats on the home page'; };
  statsOff.addEventListener('click', () => { store.set('stats-off', store.get('stats-off') ? null : '1'); label(); });
  label();

  document.getElementById('pair-here')?.addEventListener('click', async () => { if (await Devices.pair()) location.reload(); });
  if (page.docker !== 'true' || page.look !== 'true') return;

  // ---------- This device ----------
  // devices.js pairs the device and asks for the passkey when the server wants it.
  const { call, ensurePaired, reason, toast } = Devices;
  const send = path => call('POST', path);

  // ---------- Containers ----------
  let show = 'all', sort = 'stack', info = {};
  const trail = new Map();      // name -> { cpu, memory } readings since the page opened
  const jobWas = new Map();     // name -> whether an update was running, to tell when it ends
  const rows = new Map();
  const groups = new Map();
  const pending = new Map(); // name -> what we asked for, until Docker shows it
  const queue = [];          // names waiting for "Update all"
  const folded = new Set((store.get('folded-stacks') || '').split('\n').filter(Boolean));
  const ALONE = '', FLAT = '\u0000'; // groups that are not a stack

  const tidy = s => s.replace(/^Exited \(\d+\) Less than a second ago/, 'Stopped just now').replace(/^Exited \(\d+\) /, 'Stopped ').replace(/^Up Less than a second/, 'Just started').replace(/ \(healthy\)$/, '')
    .replace(/ \(health: starting\)$/, ', starting').replace(/^Created$/, 'Never started');
  // brief fits a status in a row: "Stopped 2 days ago" is "Stopped 2d".
  const brief = s => tidy(s).replace(/About an? /, '1 ').replace(/ ago$/, '').replace(/(\d+) (second|minute|hour|day|week|month|year)s?/, (_, n, unit) => n + (unit === 'month' ? 'mo' : unit[0]));
  const shortImage = i => i.replace(/^(docker\.io|lscr\.io|ghcr\.io|registry\.hub\.docker\.com)\//, '').replace(/^library\//, '');
  const percent = n => n < .05 ? '0%' : `${n < 10 ? n.toFixed(1) : Math.round(n)}%`;
  const kind = b => b.state === 'running' ? 'running' : ['restarting', 'paused'].includes(b.state) ? b.state : 'stopped';
  const working = b => !!(b.job && !b.job.done);

  // unusual is what a running container's row should say besides its numbers.
  function unusual(b) {
    if (/unhealthy/.test(b.status)) return 'Unhealthy';
    if (/health: starting/.test(b.status)) return 'Starting';
    if (b.state === 'restarting') return 'Restarting';
    if (b.state === 'paused') return 'Paused';
    return b.state === 'running' && /second|minute/.test(b.status) ? brief(b.status) : '';
  }

  // Under its stack's heading, "nextcloud-aio-redis" only needs to say "redis".
  function nameIn(b, key) {
    if (key === ALONE || key === FLAT || b.title !== b.name || !b.name.startsWith(key)) return b.title;
    const rest = b.name.slice(key.length);
    if (!/^[-_]./.test(rest)) return b.title;
    return rest.slice(1).replace(/-1$/, '').replace(/[-_]/g, ' ');
  }

  function button(cls, name, text, handler) {
    const b = el('button', { type: 'button', class: `act ${cls}`, 'aria-label': `${text} ${name}`, title: text }, icon(cls), el('span', {}, text));
    b.addEventListener('click', () => handler(b));
    return b;
  }
  // A switch shows whether something runs and changes it. Switching off asks
  // "Stop?" in place first.
  function toggle(name, handler) {
    const b = el('button', { type: 'button', class: 'act switch', role: 'switch', 'aria-label': name, 'aria-checked': 'false' }, el('i', { class: 'track' }), el('span'));
    b.addEventListener('click', () => handler(b));
    return b;
  }
  function turn(btn, on, busy, title) {
    btn.setAttribute('aria-checked', String(on));
    btn.classList.toggle('busy', busy);
    btn.disabled = busy;
    if (!btn.classList.contains('confirm')) btn.title = title;
  }
  function logoOf(b, size) {
    const slugOf = (b.icon.match(/icons\/([a-z0-9-]+)\./) || [])[1] || '';
    const logo = el('span', { class: `logo ${slugOf}`, style: `--size: ${size}px` }, b.icon ? el('img', { src: b.icon, alt: '', width: size, height: size }) : el('b', { 'aria-hidden': 'true' }, b.initial));
    if (!b.icon) logo.firstChild.style.background = b.brand;
    return logo;
  }
  const can = b => page.control === 'true' && !b.locked;
  const lock = () => el('span', { class: 'locked', title: 'Glance uses this to reach Docker, so it has no controls here' }, icon('lock'));

  function row(b) {
    const li = el('li', { class: 'box', 'data-name': b.name },
      logoOf(b, 24),
      el('button', { type: 'button', class: 'title', 'aria-expanded': 'false', 'aria-controls': 'card' }),
      el('span', { class: 'flag' }),
      el('span', { class: 'pulse', 'aria-hidden': 'true' }),
      el('span', { class: 'new' }, can(b) ? button('update', b.name, 'Update', () => startUpdate(b.name)) : null),
      el('span', { class: 'cpu' }), el('span', { class: 'mem' }),
      b.locked ? null : el('span', { class: 'quick' }, can(b) ? button('restart', b.name, 'Restart', () => act(b.name, 'restart')) : null, button('logs', b.name, 'Logs', () => logs(b.name))),
      el('span', { class: 'acts' }, can(b) ? toggle(b.title, btn => power(b.name, btn)) : b.locked ? lock() : null),
      el('span', { class: 'job', 'aria-live': 'polite' }, el('span', { class: 'job-text' }), el('span', { class: 'job-bar' }, el('i'))));
    // Pressing anywhere on the row opens its card.
    li.addEventListener('click', event => {
      if (event.target.closest('button:not(.title), a')) return;
      current === b.name ? closeCard() : openCard(b.name, event.detail === 0); // 0: the keyboard did it
    });
    return li;
  }

  // graph draws readings as a line over a soft fill, scaled to at least floor.
  function graph(values, floor, w = 100, h = 32) {
    const box = Home.svg('svg', { class: 'graph', viewBox: `0 0 ${w} ${h}`, preserveAspectRatio: 'none', 'aria-hidden': 'true' });
    if (values.length < 2) return box;
    const top = Math.max(floor, ...values) * 1.1, n = values.length;
    const xy = values.map((v, i) => `${(i / (n - 1) * w).toFixed(1)},${(h - 1 - v / top * (h - 2)).toFixed(1)}`).join('L');
    box.append(Home.svg('path', { class: 'area', d: `M0,${h}L${xy}L${w},${h}Z` }), Home.svg('path', { class: 'line', d: `M${xy}` }));
    return box;
  }

  const ago = at => { const s = Date.now() / 1000 - at; return s < 45 ? 'just now' : `${span(s)} ago`; };

  // ---------- The card: everything about one container, beside its row ----------
  let current = null, tail = null, parts = null;
  const card = $('card');
  const narrow = matchMedia('(max-width: 44rem)');

  function openCard(name, focus) {
    const b = boxes.find(x => x.name === name);
    if (!b) return;
    const moving = current !== null;
    current = name;
    const chip = (text, href, cls = '') => el('a', { class: `chip ${cls}`, href }, text);
    const close = button('close', '', 'Close', () => closeCard(true));
    close.setAttribute('aria-label', 'Close');
    parts = {
      status: el('p', { class: 'note' }),
      toggle: can(b) ? toggle(b.title, btn => power(b.name, btn)) : null,
      update: can(b) ? button('update', b.name, 'Update', () => startUpdate(b.name)) : null,
      restart: can(b) ? button('restart', b.name, 'Restart', () => act(b.name, 'restart')) : null,
      cpu: el('div', { class: 'dial' }), memory: el('div', { class: 'dial' }), image: el('dd'),
      log: el('pre', { tabindex: 0, 'aria-label': 'Latest log lines' }), ask: el('button', { type: 'button', class: 'chip' }, 'Show logs'),
    };
    parts.ask.addEventListener('click', async () => { const res = await call('GET', logPath(name)); if (res?.ok) follow(); else if (res) toast(await reason(res, 'Could not read the logs.'), 'bad'); });
    card.replaceChildren(
      el('header', {}, logoOf(b, 44), el('div', {}, el('h2', {}, b.title), parts.status), b.locked ? lock() : parts.toggle, close),
      el('div', { class: 'do' },
        b.open ? chip(/^open\b/i.test(b.title) ? b.title : `Open ${b.title}`, b.open, 'solid') : null, parts.update, parts.restart,
        ...(b.ports || []).map(port => chip(`Port ${port}`, `${location.protocol === 'https:' ? 'https' : 'http'}://${location.hostname}:${port}`))),
      el('div', { class: 'dials' }, parts.cpu, parts.memory),
      el('dl', {}, el('dt', {}, 'Name'), el('dd', {}, b.name), el('dt', {}, 'Image'), parts.image),
      ...(b.locked ? [el('p', { class: 'note' }, 'Glance uses this to reach Docker, so it has no controls here.')] : [
        el('div', { class: 'tail' }, el('div', {}, el('h3', {}, 'Logs'), button('open', b.name, 'Open full logs', () => logs(b.name))), parts.log, parts.ask)]));
    for (const li of rows.values()) mark(li);
    patchCard(b);
    card.hidden = false;
    $('scrim').hidden = !narrow.matches;
    placeCard();
    if (!moving && !still()) card.animate([{ opacity: 0, transform: narrow.matches ? 'translateY(40px)' : `translateX(${card.dataset.side === 'left' ? 14 : -14}px) scale(.98)` }, { opacity: 1, transform: 'none' }], { duration: 260, easing: SWIFT });
    if (focus) card.querySelector('a, button').focus();
    follow();
  }
  function mark(li) {
    const on = li.dataset.name === current;
    li.classList.toggle('open', on);
    li.querySelector('.title').setAttribute('aria-expanded', String(on));
  }
  function closeCard(back) {
    if (current === null) return;
    const li = rows.get(current);
    current = parts = null;
    clearInterval(tail);
    card.hidden = $('scrim').hidden = true;
    for (const other of rows.values()) mark(other);
    if (back) li?.querySelector('.title').focus();
  }
  // placeCard puts the card beside the row's column, on whichever side has room.
  function placeCard() {
    card.style.cssText = '';
    const li = rows.get(current);
    if (narrow.matches || !li?.offsetParent) return;
    const r = li.getBoundingClientRect(), column = li.closest('.stack').getBoundingClientRect(), w = card.offsetWidth, h = card.offsetHeight, wide = document.documentElement.clientWidth;
    const right = column.right + 10 + w <= wide - 10, left = !right && column.left - 10 - w >= 10;
    card.dataset.side = left ? 'left' : 'right';
    card.style.left = `${scrollX + (right ? column.right + 10 : left ? column.left - 10 - w : wide - w - 16)}px`;
    card.style.top = `${scrollY + Math.max(10, Math.min(r.top - 14, innerHeight - h - 10))}px`;
  }
  function patchCard(b) {
    if (!parts) return;
    const asked = pending.get(b.name), t = trail.get(b.name) || { cpu: [], memory: [] }, on = b.state === 'running';
    const code = (b.status.match(/^Exited \((\d+)\)/) || [])[1];
    parts.status.textContent = asked?.text || tidy(b.status) + (code && !['0', '137', '143'].includes(code) ? `, with error ${code}` : '');
    if (parts.toggle) turn(parts.toggle, (asked?.kind || kind(b)) !== 'stopped', !!asked, on ? 'Stop' : 'Start');
    if (parts.restart) parts.restart.disabled = !on || !!asked;
    if (parts.update) parts.update.hidden = b.update !== 'ready' || working(b);
    const figure = (node, name, value, note, values, floor) => node.replaceChildren(el('span', { class: 'what' }, name), el('b', {}, value), el('small', {}, note), graph(values, floor));
    figure(parts.cpu, 'CPU', on && b.cpu >= 0 ? percent(b.cpu) : '–', on ? 'of one core' : '', t.cpu, 5);
    figure(parts.memory, 'Memory', on ? bytes(b.memory) : '–', on && hostMemory ? `${percent(b.memory / hostMemory * 100)} of all` : '', t.memory, 1);
    parts.image.textContent = `${shortImage(b.image)}${{ ready: ', update ready', current: ', up to date', local: ', built here or pinned', failed: ', the registry did not answer' }[b.update] || ''}`;
  }

  const logPath = name => `/api/containers/${encodeURIComponent(name)}/logs`;
  // follow keeps the end of the log in the card. Logs need a paired device; the
  // card doesn't ask for that by itself, it offers a button.
  function follow() {
    clearInterval(tail);
    const name = current;
    if (!parts?.log.isConnected) return;
    const load = async () => {
      if (document.hidden) return;
      const res = await fetch(logPath(name)).catch(() => null);
      if (current !== name) return;
      const locked = res?.status === 401 || res?.status === 403;
      parts.ask.hidden = !locked;
      parts.log.hidden = locked;
      if (locked) clearInterval(tail);
      else paint(parts.log, res?.ok ? await res.text() : 'Could not read the logs.', '', 60);
    };
    parts.ask.hidden = Devices.me.paired;
    parts.log.hidden = !Devices.me.paired;
    if (!Devices.me.paired) return;
    load();
    tail = setInterval(load, 3000);
  }
  // paint fills a log, marks errors and warnings, and stays at the end unless
  // someone scrolled up to read.
  function paint(pre, text, find = '', last = 1000) {
    const key = `${find}\n${text}`;
    if (pre.painted === key) return;
    const atEnd = pre.painted === undefined || pre.scrollHeight - pre.scrollTop - pre.clientHeight < 40;
    pre.painted = key;
    const lines = text.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, '').replace(/\n$/, '').split('\n').filter(l => l.toLowerCase().includes(find)).slice(-last);
    pre.replaceChildren(...(lines.join('') ? lines.map(l => el('span', { class: /\b(error|err|fatal|panic|exception|failed)\b/i.test(l) ? 'bad' : /\bwarn(ing)?\b/i.test(l) ? 'warn' : '' }, `${l}\n`)) : [el('span', { class: 'note' }, find ? 'No lines with that.' : 'Nothing printed yet.')]));
    if (atEnd) pre.scrollTop = pre.scrollHeight;
  }

  document.addEventListener('pointerdown', event => { if (current && !event.target.closest('.card, .box, dialog, .toasts')) closeCard(); });
  document.addEventListener('keydown', event => {
    if (document.querySelector('dialog[open]')) return;
    if (event.key === 'Escape' && current) return closeCard(true);
    // Arrows walk through the containers, and the open card follows.
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key], from = event.target.closest('.box') || (event.target.closest('.card') && rows.get(current));
    if (!step || !from || event.target.closest('pre')) return;
    event.preventDefault();
    const list = [...document.querySelectorAll('.box')].filter(li => li.offsetParent), to = list[list.indexOf(from) + step];
    if (!to) return;
    to.querySelector('.title').focus();
    if (current) openCard(to.dataset.name);
  });
  addEventListener('resize', () => { if (current) placeCard(); });

  // ---------- What is using the memory ----------
  // One segment per stack, or per container that stands alone, in the colour of
  // its app. The rows below hold the same numbers as text.
  let shareOrder = '';
  const shares = new Map();
  function drawShares() {
    if (!boxes.length || !memoryUsed) return;
    const sizes = new Map();
    for (const b of boxes) sizes.set(b.project, (sizes.get(b.project) || 0) + 1);
    const use = new Map();
    for (const b of boxes) {
      if (b.state !== 'running') continue;
      const stack = b.project && sizes.get(b.project) > 1, key = stack ? b.project : `\u0001${b.name}`;
      const u = use.get(key) || { key, stack, title: stack ? b.project : b.title, name: b.name, bytes: 0, face: stack ? null : b };
      u.bytes += b.memory;
      // A stack wears the logo of the app it is named after. One that is a mix
      // of apps, such as arr-stack, shows its name.
      if (stack && !u.face && b.name.startsWith(b.project.split(/[-_]/)[0])) u.face = b;
      use.set(key, u);
    }
    let list = [...use.values()].sort((a, b) => b.bytes - a.bytes).filter((u, i) => i < 8 && u.bytes > memoryUsed * .012);
    // Sizes wobble; segments only trade places when the set of them changes.
    const members = list.map(u => u.key).sort().join('\n');
    if (members !== shareOrder.members) shareOrder = { members, keys: list.map(u => u.key) };
    list = shareOrder.keys.map(k => list.find(u => u.key === k));
    const rest = Math.max(0, memoryUsed - list.reduce((sum, u) => sum + u.bytes, 0));
    list.push({ key: '', title: 'Everything else', bytes: rest });
    const nodes = list.map(u => {
      let node = shares.get(u.key);
      if (!node) {
        node = el('button', { type: 'button', class: `piece${u.key ? '' : ' rest'}${u.face ? '' : ' named'}` }, u.face ? logoOf(u.face, 18) : null, el('span'));
        if (u.face) node.style.setProperty('--brand', u.face.brand);
        const point = on => {
          const v = node.use;
          $('v-mem').textContent = on ? bytes(v.bytes) : $('v-mem').dataset.all;
          $('v-mem-note').textContent = on ? v.title : $('v-mem-note').dataset.all;
          (v.stack ? groups.get(v.key) : rows.get(v.name))?.classList.toggle('lit', on);
        };
        node.addEventListener('pointerenter', () => { $('v-mem').dataset.all = $('v-mem').textContent; $('v-mem-note').dataset.all = $('v-mem-note').textContent; point(true); });
        node.addEventListener('pointerleave', () => point(false));
        node.addEventListener('click', () => {
          const v = node.use, there = v.stack ? groups.get(v.key) : rows.get(v.name);
          if (!there) return;
          if (!v.stack) return reveal(v.name);
          there.scrollIntoView({ block: 'nearest', behavior: still() ? 'auto' : 'smooth' });
        });
        shares.set(u.key, node);
      }
      node.use = u;
      node.style.flexGrow = u.bytes / memoryUsed * 100;
      node.lastChild.textContent = !u.key ? 'other' : u.face ? bytes(u.bytes) : u.title;
      node.setAttribute('aria-label', `${u.title}, ${bytes(u.bytes)}`);
      return node;
    });
    arrange($('shares'), nodes);
  }

  // ---------- Motion ----------
  const SWIFT = 'cubic-bezier(.2, .9, .25, 1)';
  const still = () => matchMedia('(prefers-reduced-motion: reduce)').matches;
  // glide lets rows travel to their new places after a sort, filter or fold.
  function glide(change) {
    if (still()) return change();
    const seen = () => new Map([...rows.values()].filter(li => li.offsetParent).map(li => [li, li.getBoundingClientRect()]));
    const was = seen();
    change();
    for (const [li, to] of seen()) {
      const from = was.get(li), x = from && from.left - to.left, y = from && from.top - to.top;
      if (!from) li.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 220 });
      else if (x || y) li.animate([{ transform: `translate(${x}px, ${y}px)` }, { transform: 'none' }], { duration: 380, easing: SWIFT });
    }
  }
  // The dark pill behind the chosen filter slides to the next one.
  function slide() {
    for (const g of document.querySelectorAll('.filters')) {
      const on = g.querySelector('[aria-pressed="true"]');
      g.style.setProperty('--x', `${on.offsetLeft}px`);
      g.style.setProperty('--w', `${on.offsetWidth}px`);
    }
  }

  // wanted says whether the filter and the search let a container through.
  function wanted(b) {
    const k = pending.get(b.name)?.kind || kind(b);
    return show === 'all' || (show === 'running' && k === 'running') || (show === 'stopped' && k !== 'running') || (show === 'ready' && (b.update === 'ready' || !!b.job));
  }

  function patch(li, b, key = li.dataset.key) {
    const asked = pending.get(b.name), k = asked?.kind || kind(b), job = b.job, samples = (trail.get(b.name)?.cpu || []).slice(-16);
    li.dataset.key = key;
    li.className = `box ${k}${asked ? ' asked' : ''}${/unhealthy/.test(b.status) ? ' unwell' : ''}${b.update === 'ready' ? ' ready' : ''}${working(b) ? ' working' : ''}${job?.done && job.error || li.failing ? ' failed' : ''}${job?.done && !job.error ? ' updated' : ''}${li.classList.contains('lit') ? ' lit' : ''}`;
    mark(li);
    li.hidden = !wanted(b);
    const title = li.querySelector('.title');
    title.textContent = nameIn(b, key);
    title.title = `${b.name}\n${tidy(b.status)}`;
    const running = b.state === 'running' && !asked;
    li.querySelector('.flag').textContent = asked?.text || unusual(b);
    // Only containers that are doing something get a graph.
    li.querySelector('.pulse').replaceChildren(...(running && samples.length > 3 && Math.max(...samples) >= 2 ? [graph(samples, 5, 48, 16)] : []));
    li.querySelector('.cpu').textContent = running && b.cpu >= 0 ? percent(b.cpu) : '';
    li.querySelector('.cpu').classList.toggle('idle', b.cpu < 1);
    li.querySelector('.mem').textContent = asked ? '' : running ? (b.memory ? bytes(b.memory) : '') : k === 'stopped' ? brief(b.status).replace('Stopped just now', 'just now').replace('Stopped', 'off') : '';
    if (b.name === current) patchCard(b);
    const power = li.querySelector('.switch');
    if (power) turn(power, k !== 'stopped', !!asked, k === 'stopped' ? 'Start' : 'Stop');
    const restart = li.querySelector('.restart');
    if (restart) restart.disabled = k !== 'running' || !!asked;
    const up = li.querySelector('.update');
    if (up) {
      up.hidden = b.update !== 'ready' || working(b);
      // Not disabled: a greyed-out button cannot say why. Pressing it explains.
      up.classList.toggle('off', !info.update);
      up.setAttribute('aria-disabled', String(!info.update));
      up.title = info.update ? 'Update: download the new image and restart' : 'Updating from here is off. Press to see how to turn it on';
    }
    if (li.failing) return; // a refusal is being shown
    const text = li.querySelector('.job-text'), bar = li.querySelector('.job-bar i');
    if (job) {
      text.textContent = job.error ? `Update failed: ${job.error}` : job.phase === 'Downloading' ? `Downloading ${Math.round(job.percent)}%` : job.phase;
      bar.style.width = `${job.done ? 100 : job.phase === 'Downloading' ? job.percent * .85 : job.phase === 'Restarting' ? 92 : 4}%`;
    } else {
      text.textContent = '';
    }
  }

  function group(key) {
    let g = groups.get(key);
    if (g) return g;
    const list = el('ul', { class: 'boxes' });
    if (key.startsWith(FLAT)) g = el('section', { class: 'stack flat' }, list);
    else {
      const fold = el('button', { type: 'button', class: 'fold' }, icon('down'), el('h2', {}, key || 'On their own'));
      fold.addEventListener('click', () => {
        folded.has(key) ? folded.delete(key) : folded.add(key);
        store.set('folded-stacks', [...folded].join('\n') || null);
        glide(() => draw(info));
      });
      g = el('section', { class: 'stack' }, el('header', {}, fold, el('small', { class: 'count' }), el('span', { class: 'all' })), list);
      if (key !== ALONE && page.control === 'true') {
        const restart = button('restart', `everything in ${key}`, 'Restart all', btn => twice(btn, 'Restart', () => actAll(key, 'restart')));
        const power = toggle(`Everything in ${key}`, btn => g.on ? twice(btn, 'Stop', () => actAll(key, 'stop')) : actAll(key, 'start'));
        g.querySelector('.all').append(restart, power);
      }
    }
    g.list = list;
    groups.set(key, g);
    return g;
  }

  // arrange puts nodes in order under parent, moving only what is out of place,
  // so focus and open details survive.
  function arrange(parent, nodes) {
    nodes.forEach((node, i) => { if (parent.children[i] !== node) parent.insertBefore(node, parent.children[i] || null); });
    while (parent.children.length > nodes.length) parent.lastElementChild.remove();
  }

  // While a pointer or the focus is in a list sorted by use, its order holds
  // still: a row must not slip away from under a press.
  const steady = () => {
    const stacks = $('stacks');
    return stacks.contains(document.activeElement) || current !== null || (matchMedia('(hover: hover)').matches && stacks.matches(':hover'));
  };
  let order = [], ordered = '';
  function ranked() {
    const sorted = [...boxes].sort((a, b) => sort === 'cpu' ? b.cpu - a.cpu || b.memory - a.memory : b.memory - a.memory);
    if (ordered !== sort || !steady()) { order = sorted.map(b => b.name); ordered = sort; }
    const place = b => { const i = order.indexOf(b.name); return i < 0 ? order.length : i; };
    return sorted.sort((a, b) => place(a) - place(b));
  }

  // plan says which containers go under which heading, and in which column.
  function plan() {
    const count = Math.max(1, Math.min(4, Math.floor(($('stacks').clientWidth + 10) / 372)));
    const columns = Array.from({ length: count }, () => ({ tall: 0, groups: [] }));
    if (sort !== 'stack') {
      const list = ranked(), visible = list.filter(wanted), each = Math.ceil(visible.length / count) || 1;
      columns.forEach((c, i) => c.groups.push({ key: FLAT + i, boxes: visible.slice(i * each, (i + 1) * each) }));
      columns[0].groups[0].boxes.push(...list.filter(b => !wanted(b)));
      return columns.map(c => c.groups.filter(g => g.boxes.length));
    }
    const stacks = new Map([[ALONE, []]]);
    for (const b of boxes) stacks.has(b.project) ? stacks.get(b.project).push(b) : stacks.set(b.project, [b]);
    // A stack of one doesn't need a heading: those share one.
    const single = [...stacks].filter(([key, list]) => key !== ALONE && list.length === 1);
    if (single.length + stacks.get(ALONE).length > 1) for (const [key, list] of single) { stacks.get(ALONE).push(...list); stacks.delete(key); }
    stacks.get(ALONE).sort((a, b) => a.title.localeCompare(b.title));
    // Each goes to the shortest column so far, which keeps them level.
    for (const [key, list] of stacks) {
      const visible = list.filter(wanted).length;
      if (!list.length) continue;
      const shortest = columns.reduce((a, c) => (c.tall < a.tall ? c : a));
      shortest.groups.push({ key, boxes: list });
      if (visible) shortest.tall += 1.6 + (isFolded(key) ? 0 : visible);
    }
    return columns.map(c => c.groups);
  }
  // Filtering looks inside folded stacks too.
  const isFolded = key => folded.has(key) && show === 'all';

  function draw(data) {
    if (!data.containers) return; // Docker has not answered yet
    info = data;
    boxes = data.containers;
    if (data !== draw.last) {
      draw.last = data;
      for (const b of boxes) {
        const t = trail.get(b.name) || { cpu: [], memory: [] };
        if (b.state !== 'running') t.cpu = t.memory = [];
        else if (b.cpu >= 0) { t.cpu = [...t.cpu, b.cpu].slice(-60); t.memory = [...t.memory, b.memory].slice(-60); }
        trail.set(b.name, t);
        // Say when an update ends.
        if (jobWas.get(b.name) && !working(b) && b.job) {
          b.job.error ? toast(`Could not update ${b.title}: ${b.job.error}`, 'bad') : toast(b.job.phase === 'Updated' ? `${b.title} updated` : `${b.title} was already up to date`);
        }
        jobWas.set(b.name, working(b));
        const want = pending.get(b.name);
        if (want && (Date.now() > want.until || (want.sent && kind(b) === want.kind))) pending.delete(b.name);
      }
    }
    const stacks = $('stacks');
    stacks.querySelector(':scope > .note')?.remove();
    for (const [name, li] of rows) if (!boxes.some(b => b.name === name)) { li.remove(); rows.delete(name); }
    const columns = plan();
    while (stacks.children.length < columns.length) stacks.append(el('div', { class: 'column' }));
    while (stacks.children.length > columns.length) stacks.lastElementChild.remove();
    columns.forEach((list, i) => {
      arrange(stacks.children[i], list.map(({ key, boxes: mine }) => {
        const g = group(key);
        arrange(g.list, mine.map(b => {
          let li = rows.get(b.name);
          if (!li) { li = row(b); rows.set(b.name, li); }
          patch(li, b, key.startsWith(FLAT) ? FLAT : key);
          return li;
        }));
        g.hidden = !mine.some(wanted);
        if (!key.startsWith(FLAT)) heading(g, key, mine);
        return g;
      }));
    });
    const none = !boxes.some(wanted);
    if (none) stacks.append(el('p', { class: 'note' }, boxes.length ? 'Nothing here right now.' : 'Docker has no containers yet.'));

    const count = f => boxes.filter(f).length;
    const counts = { all: boxes.length, running: count(b => kind(b) === 'running'), stopped: count(b => kind(b) !== 'running'), ready: count(b => b.update === 'ready') };
    for (const f of document.querySelectorAll('button[data-show]')) f.querySelector('span').textContent = counts[f.dataset.show];
    document.querySelector('[data-show="ready"]').hidden = !counts.ready && show !== 'ready';
    slide();
    drawUpdates(counts.ready);
    drawRecent();
    drawShares();
    if (reading === null) readCPU();
    if (current && !boxes.some(b => b.name === current)) closeCard();

    // Update all, one at a time.
    if (queue.length && !boxes.some(working)) startUpdate(queue.shift(), true);
  }

  function heading(g, key, mine) {
    const on = mine.filter(b => b.state === 'running'), shut = isFolded(key);
    g.on = on.length > 0;
    g.classList.toggle('shut', shut);
    g.querySelector('.fold').setAttribute('aria-expanded', String(!shut));
    const memory = on.reduce((sum, b) => sum + b.memory, 0);
    g.querySelector('.count').textContent = !on.length ? 'Off' : `${on.length < mine.length ? `${on.length} of ${mine.length} on` : `${on.length} on`}${memory ? `, ${bytes(memory)}` : ''}`;
    const all = g.querySelector('.all'), power = all.querySelector('.switch');
    all.hidden = mine.every(b => b.locked);
    if (!power) return;
    all.querySelector('.restart').hidden = !on.length;
    turn(power, on.length > 0, mine.some(b => pending.has(b.name)), on.length ? 'Stop all' : 'Start all');
  }

  function drawUpdates(ready) {
    const box = $('updates'), checked = info.checked ? `Checked ${span(Date.now() / 1000 - info.checked)} ago` : 'Not checked yet';
    // Only rebuilt when it says something new, so its buttons keep their focus.
    const key = [ready, info.checking, info.update, queue.length > 0, boxes.some(working), checked].join();
    if (box.dataset.key === key) return;
    box.dataset.key = key;
    const again = el('button', { type: 'button', class: 'act', title: `${checked}. Look again`, 'aria-label': 'Look for updates again' }, icon('restart'));
    again.addEventListener('click', () => { again.disabled = true; lookAgain(); });
    if (info.checking) box.replaceChildren(el('span', { class: 'checking note' }, 'Looking for updates'));
    else if (!ready) box.replaceChildren(el('span', { class: 'note', title: checked }, info.checked ? 'Up to date' : checked), again);
    else if (page.control !== 'true') box.replaceChildren(el('b', {}, `${plural(ready, 'update')} ready`), again);
    else {
      const all = el('button', { type: 'button', class: 'btn blue' }, icon('update'), queue.length ? `Updating, ${queue.length} to go` : boxes.some(working) ? 'Updating' : ready > 1 ? `Update all ${ready}` : `Update ${boxes.find(b => b.update === 'ready').title}`);
      all.disabled = info.update && (queue.length > 0 || boxes.some(working));
      all.addEventListener('click', updateAll);
      box.replaceChildren(all, again);
    }
  }

  async function lookAgain() {
    const res = await send('/api/control/check');
    if (res && !res.ok) toast(await reason(res), 'bad');
    refresh();
  }
  async function updateAll() {
    if (!info.update) return explainUpdates();
    if (!(await ensurePaired())) return;
    // One passkey check up front, rather than one per container.
    const me = Devices.me;
    if (me.passkeys && !me.checkedUntil && !(await Devices.confirmPasskey())) return;
    queue.push(...boxes.filter(b => b.update === 'ready' && !b.locked).map(b => b.name));
    refresh();
  }

  // The steps to turn updating on take room, so they show only when asked for.
  function explainUpdates() {
    const how = $('how'), close = el('button', { type: 'button', class: 'act', 'aria-label': 'Close' }, icon('close'));
    close.addEventListener('click', () => { how.hidden = true; });
    how.replaceChildren(close, el('b', {}, 'Updating from here is off'),
      el('p', {}, 'It needs a third Docker proxy, kept separate because it can create containers, which is root-level access. To turn it on, on the server:'),
      el('ol', {},
        el('li', {}, 'Start the proxies: ', el('code', {}, 'docker compose -f /usr/local/share/homelab-screen/docker-proxy.yml up -d')),
        el('li', {}, 'In ', el('code', {}, '/etc/homelab-screen/config.json'), ' add ', el('code', {}, '"update": "http://127.0.0.1:2377"'), ' inside ', el('code', {}, 'docker')),
        el('li', {}, 'Restart: ', el('code', {}, 'sudo systemctl restart homelab-screen'))),
      el('p', { class: 'note' }, 'Skip it if you would rather update from a terminal.'));
    how.hidden = false;
    how.scrollIntoView({ block: 'nearest' });
  }
  if (page.control !== 'true') { $('how').hidden = false; $('how').replaceChildren(el('p', { class: 'note' }, 'Starting and stopping is off. Set docker.control in your config to turn it on.')); }

  // act does one thing to one container. It returns whether it worked; quiet
  // leaves the good news to the caller.
  async function act(name, action, quiet) {
    const redraw = () => { const b = boxes.find(x => x.name === name); if (b) patch(rows.get(name), b); };
    const title = boxes.find(x => x.name === name)?.title || name;
    pending.set(name, { kind: action === 'stop' ? 'stopped' : 'running', text: { stop: 'Stopping', start: 'Starting', restart: 'Restarting' }[action], until: Date.now() + 60000 });
    redraw();
    const res = await send(`/api/containers/${encodeURIComponent(name)}/${action}`);
    if (!res?.ok) {
      pending.delete(name);
      redraw();
      if (!res) return false;
      const why = await reason(res, 'Docker refused.');
      flash(rows.get(name), why);
      toast(`Could not ${action} ${title}: ${why}`, 'bad');
      return false;
    }
    if (pending.has(name)) pending.get(name).sent = true;
    if (!quiet) toast({ stop: `${title} stopped`, start: `${title} started`, restart: `${title} restarted` }[action]);
    refresh();
    return true;
  }

  // actAll does the first container alone, so pairing or the passkey is asked
  // for once, and then the rest together.
  async function actAll(project, action) {
    const names = boxes.filter(b => b.project === project && !b.locked && (action === 'start' ? kind(b) !== 'running' : kind(b) === 'running')).map(b => b.name);
    if (!names.length || !(await act(names[0], action, true))) return;
    const worked = await Promise.all(names.slice(1).map(n => act(n, action, true)));
    if (worked.every(Boolean)) toast(`${project} ${{ stop: 'stopped', start: 'started', restart: 'restarted' }[action]}`);
  }

  // twice asks once more on the same button, so a stray press does nothing.
  function twice(btn, word, run) {
    const text = btn.lastElementChild;
    const done = () => { clearTimeout(btn.timer); btn.classList.remove('confirm'); text.textContent = btn.said; btn.setAttribute('aria-label', btn.named); };
    if (btn.classList.contains('confirm')) { done(); run(); return; }
    [btn.said, btn.named] = [text.textContent, btn.getAttribute('aria-label')];
    btn.classList.add('confirm');
    text.textContent = `${word}?`;
    btn.setAttribute('aria-label', `Press again to ${word.toLowerCase()} ${btn.named}`);
    clearTimeout(btn.timer);
    btn.timer = setTimeout(done, 3000);
  }

  function power(name, btn) {
    const b = boxes.find(x => x.name === name);
    if (!b) return;
    if (kind(b) !== 'running') act(name, 'start');
    else twice(btn, 'Stop', () => act(name, 'stop'));
  }

  async function startUpdate(name, queued) {
    if (!info.update) return explainUpdates();
    const res = await send(`/api/containers/${encodeURIComponent(name)}/update`);
    if (!res) { if (queued) queue.length = 0; return; }
    if (!res.ok) { const why = await reason(res); flash(rows.get(name), why); toast(why, 'bad'); if (queued) queue.length = 0; }
    refresh();
  }

  function flash(li, text) {
    if (!li) return;
    clearTimeout(li.failing);
    li.classList.add('failed');
    li.querySelector('.job-text').textContent = text;
    li.failing = setTimeout(() => { li.failing = 0; draw(info); }, 6000);
  }

  for (const f of document.querySelectorAll('[data-show]')) {
    f.addEventListener('click', () => {
      show = f.dataset.show;
      for (const o of document.querySelectorAll('[data-show]')) o.setAttribute('aria-pressed', String(o === f));
      closeCard();
      glide(() => draw(info));
    });
  }
  for (const f of document.querySelectorAll('[data-sort]')) {
    f.addEventListener('click', () => {
      sort = f.dataset.sort;
      for (const o of document.querySelectorAll('[data-sort]')) o.setAttribute('aria-pressed', String(o === f));
      closeCard();
      glide(() => draw(info));
    });
  }

  // ---------- Find or run ----------
  // reveal shows a container wherever it is hiding, and opens its card.
  function reveal(name) {
    const b = boxes.find(x => x.name === name);
    if (!b) return;
    if (!wanted(b)) document.querySelector('[data-show="all"]').click();
    if (!rows.get(name).offsetParent) rows.get(name).closest('.stack').querySelector('.fold').click();
    rows.get(name).scrollIntoView({ block: 'nearest' });
    openCard(name, true);
  }
  function commands(typed) {
    const words = typed.split(/\s+/).filter(Boolean), all = [];
    const add = (rank, text, also, more) => all.push({ rank, text, says: `${text} ${also}`.toLowerCase(), ...more });
    const ready = boxes.filter(b => b.update === 'ready').length;
    if (ready && info.update) add(0, ready > 1 ? `Update all ${ready}` : 'Update the one that is ready', 'upgrade', { mark: icon('update'), run: updateAll });
    for (const b of [...boxes].sort((x, y) => (y.state === 'running') - (x.state === 'running') || y.cpu - x.cpu || y.memory - x.memory)) {
      const on = kind(b) !== 'stopped', also = `${b.name} ${b.project}`, face = () => logoOf(b, 22);
      add(1, b.title, also, { mark: face(), hint: on ? (b.memory ? `${percent(Math.max(0, b.cpu))}, ${bytes(b.memory)}` : 'On') : brief(b.status), run: () => reveal(b.name) });
      if (b.open) add(2, `Open ${b.title.replace(/^open\s+/i, '')}`, `${also} go launch`, { mark: face(), run: () => { location.href = b.open; } });
      if (!b.locked) add(2, `Logs of ${b.title}`, also, { mark: face(), run: () => logs(b.name) });
      if (!can(b)) continue;
      if (on) {
        add(2, `Restart ${b.title}`, also, { mark: face(), run: () => act(b.name, 'restart') });
        add(2, `Stop ${b.title}`, `${also} off kill`, { mark: face(), sure: `Press again to stop ${b.title}`, run: () => act(b.name, 'stop') });
      } else add(2, `Start ${b.title}`, `${also} on run`, { mark: face(), run: () => act(b.name, 'start') });
      if (b.update === 'ready' && info.update) add(2, `Update ${b.title}`, `${also} upgrade`, { mark: face(), run: () => startUpdate(b.name) });
    }
    for (const [key, g] of groups) {
      if (key === ALONE || key.startsWith(FLAT) || !g.querySelector('.switch') || g.querySelector('.all').hidden) continue;
      if (g.on) {
        add(3, `Restart everything in ${key}`, 'stack all', { mark: icon('restart'), sure: `Press again to restart everything in ${key}`, run: () => actAll(key, 'restart') });
        add(3, `Stop everything in ${key}`, 'stack all', { mark: icon('stop'), sure: `Press again to stop everything in ${key}`, run: () => actAll(key, 'stop') });
      } else add(3, `Start everything in ${key}`, 'stack all', { mark: icon('play'), run: () => actAll(key, 'start') });
    }
    add(4, 'Look for updates', 'check upgrade', { mark: icon('update'), run: lookAgain });
    add(4, 'Go to the home page', 'back glance apps', { mark: icon('back'), run: () => { location.href = '/'; } });
    if (!words.length) return all.filter(c => c.rank < 2).slice(0, 9);
    // Every word has to be there. Words that begin one, and names before actions, come first.
    const score = c => words.reduce((sum, w) => {
      if (!c.says.includes(w)) return Infinity;
      return sum + (c.text.toLowerCase().startsWith(w) ? 0 : c.text.toLowerCase().includes(` ${w}`) ? 1 : c.says.includes(` ${w}`) ? 2 : 4);
    }, c.rank / 10);
    return all.map(c => [score(c), c]).filter(([n]) => n < Infinity).sort((a, b) => a[0] - b[0]).slice(0, 9).map(([, c]) => c);
  }
  const ask = Home.palette(commands, 'Find or run anything');
  $('ask').addEventListener('click', ask);
  $('ask-key').textContent = /Mac|iP/.test(navigator.platform) ? '⌘K' : 'Ctrl K';

  new ResizeObserver(() => { draw(info); if (current) placeCard(); }).observe($('stacks'));

  // ---------- Recent: what Glance saw and what was done here ----------
  document.addEventListener('click', event => { if (!event.target.closest('#recent-box')) $('recent-box').open = false; });
  $('recent-box').addEventListener('keydown', event => { if (event.key === 'Escape') { $('recent-box').open = false; $('recent-box').querySelector('summary').focus(); } });
  let seen = [];
  poll('/widgets/activity', 30, events => { seen = events; drawRecent(); });
  const some = names => names.length < 3 ? names.join(' and ') : `${names[0]}, ${names[1]} and ${plural(names.length - 2, 'other')}`;
  // Apps that went down or came back within a minute of each other are one
  // line, so a server restart doesn't fill the list.
  function together(events) {
    const runs = [];
    for (const e of [...events].sort((a, b) => b.at - a.at)) {
      const run = runs.at(-1);
      if (run && run.up === e.up && run.at - e.at < 60) run.names.push(e.name);
      else runs.push({ at: e.at, up: e.up, after: e.after, names: [e.name] });
    }
    return runs.map(r => ({
      at: r.at, bad: !r.up,
      text: r.names.length > 1 ? `${some(r.names)} ${r.up ? 'came back' : 'went down'}` : r.up ? `${r.names[0]} came back after ${span(r.after)}` : `${r.names[0]} went down`,
    }));
  }

  // said words an entry of the activity log.
  function said(d) {
    const title = boxes.find(b => b.name === d.name)?.title || d.name;
    return {
      start: `${title} started`, stop: `${title} stopped`, restart: `${title} restarted`, update: `${title} updated`,
      paired: `${d.name} was paired`, forgotten: `${d.name} is no longer paired`,
      'passkey added': `${d.name} added`, 'passkey removed': `${d.name} removed`,
    }[d.what] || `${title}: ${d.what}`;
  }

  // Doing one thing to a whole stack is one line as well.
  function doneHere(list) {
    const title = name => boxes.find(b => b.name === name)?.title || name;
    const past = { start: 'started', stop: 'stopped', restart: 'restarted', update: 'updated' };
    const runs = [];
    for (const d of [...list].sort((a, b) => b.at - a.at)) {
      const run = runs.at(-1);
      if (run && past[d.what] && !d.error && run.d.what === d.what && !run.d.error && run.d.at - d.at < 60) run.names.push(title(d.name));
      else runs.push({ d, names: [title(d.name)] });
    }
    return runs.map(({ d, names }) => ({
      at: d.at, bad: !!d.error,
      text: d.error ? `Could not ${d.what} ${names[0]}` : names.length > 1 ? `${some(names)} ${past[d.what]}` : said(d),
    }));
  }

  function drawRecent() {
    const items = [...together(seen), ...doneHere(info.recent || [])].sort((a, b) => b.at - a.at).slice(0, 12);
    // A mark on the button when the latest news is bad and fresh.
    $('recent-box').classList.toggle('bad', !!items[0]?.bad && Date.now() / 1000 - items[0].at < 172800);
    $('recent').replaceChildren(...(items.length ? items.map(i => el('li', { class: i.bad ? 'bad' : '' },
      el('span', {}, i.text), el('time', { datetime: new Date(i.at * 1000).toISOString() }, ago(i.at)))) : [el('li', { class: 'note' }, 'Nothing has happened yet.')]));
  }

  // Faster while something is changing.
  let timer;
  async function refresh() {
    clearTimeout(timer);
    if (document.hidden) return;
    try {
      const res = await fetch('/api/control', { signal: AbortSignal.timeout(20000) });
      if (!res.ok) throw new Error(await res.text());
      draw(await res.json());
    } catch (error) {
      if (!boxes.length) $('stacks').replaceChildren(el('p', { class: 'note' }, 'Docker did not answer. Check that the proxies are running; trying again.'));
    }
    const busy = pending.size || queue.length || boxes.some(b => working(b) || (b.state === 'running' && b.cpu < 0)) || info.checking;
    timer = setTimeout(refresh, busy ? 1500 : 5000);
  }
  document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
  refresh();

  // ---------- All the logs ----------
  let following = null;
  async function logs(name) {
    // Logs can hold secrets, so they need a paired device too.
    const first = await call('GET', logPath(name));
    if (!first) return;
    if (!first.ok) { toast(await reason(first, 'Could not read the logs.'), 'bad'); return; }
    const dialog = $('logs'), pre = $('logs-text'), find = $('logs-find');
    let text = await first.text();
    const show = () => paint(pre, text, find.value.trim().toLowerCase());
    $('logs-title').textContent = boxes.find(b => b.name === name)?.title || name;
    find.value = '';
    find.oninput = show;
    pre.painted = undefined;
    dialog.showModal();
    show();
    clearInterval(following);
    following = setInterval(async () => {
      const res = await fetch(logPath(name)).catch(() => null);
      if (res?.status === 401 || res?.status === 403) { dialog.close(); toast(await reason(res), 'bad'); return; }
      if (res?.ok) { text = await res.text(); show(); }
    }, 3000);
  }
  $('logs-close').addEventListener('click', () => $('logs').close());
  $('logs').addEventListener('close', () => { clearInterval(following); following = null; });
})();
