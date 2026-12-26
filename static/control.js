// The control center: the server's vitals and every container, with start, stop,
// restart, logs and updates. It is built to fit a whole server on one screen: a
// row says only what is unusual, and the rest is one press away. Rows are patched
// in place, so nothing jumps while you look at it.
(() => {
  const { el, icon, bytes, span, plural, store, poll } = Home;
  const $ = id => document.getElementById(id);
  const page = document.body.dataset;

  // ---------- Vitals ----------
  const history = [];
  function spark() {
    const pts = history.slice(-40), n = Math.max(2, pts.length);
    const xy = pts.map((v, i) => `${(i / (n - 1) * 100).toFixed(1)},${(30 - Math.min(100, v) * .28).toFixed(1)}`);
    if (xy.length < 2) return;
    $('spark').querySelector('.line').setAttribute('d', `M${xy.join('L')}`);
    $('spark').querySelector('.area').setAttribute('d', `M0,32L${xy.join('L')}L${xy.at(-1).split(',')[0]},32Z`);
  }
  const fill = (id, p) => { $(id).style.width = `${Math.min(100, Math.max(0, p))}%`; $(id).closest('.cell').classList.toggle('hot', p >= 90); };
  let hostMemory = 0;
  poll('/widgets/system', 3, v => {
    history.push(v.cpu);
    hostMemory = v.memTotal;
    $('v-cpu').textContent = `${Math.round(v.cpu)}%`;
    $('c-cpu').title = `${plural(v.cores.length, 'core')}, load ${v.load.join(', ')}`;
    spark();
    const [used, total] = [bytes(v.memUsed), bytes(v.memTotal)], unit = total.split(' ')[1];
    $('v-mem').textContent = `${used.endsWith(unit) ? used.split(' ')[0] : used} of ${total}`;
    fill('v-mem-bar', v.memUsed / v.memTotal * 100);
    const worst = v.disks.reduce((a, d) => (d.used / d.total > a.used / a.total ? d : a), v.disks[0] || { used: 0, total: 1 });
    $('v-disk').textContent = `${bytes(worst.total - worst.used)} free`;
    $('c-disk').title = v.disks.map(d => `${d.path}: ${bytes(d.total - d.used)} free of ${bytes(d.total)}`).join('\n');
    fill('v-disk-bar', worst.used / worst.total * 100);
    $('v-up').textContent = span(v.uptime);
    $('v-net').textContent = `${bytes(v.rx)}/s in, ${bytes(v.tx)}/s out`;
    drawTemps(v.temps || []);
  });

  // ---------- Temperatures: a bar per chip, filled up to what the chip says is too hot ----------
  const heats = new Map();
  const FALLBACK = { CPU: 95, NVMe: 75, Drive: 55, GPU: 90 }; // for chips that give no limit
  function drawTemps(list) {
    const wanted = new Set(list.map(s => s.label));
    for (const [label, h] of heats) if (!wanted.has(label)) { h.node.remove(); heats.delete(label); }
    for (const s of list) {
      let h = heats.get(s.label);
      if (!h) {
        h = { deg: el('b'), bar: el('i') };
        h.node = el('div', { class: 'cell heat' }, el('span', { class: 'what' }, s.label === 'CPU' ? 'CPU temp' : s.label), h.deg, el('span', { class: 'bar' }, h.bar));
        heats.set(s.label, h);
        $('temps').append(h.node);
      }
      const limit = s.limit || FALLBACK[s.label.split(' ')[0]] || 85, ratio = s.c / limit;
      const state = ratio >= .85 ? 'hot' : ratio >= .7 ? 'warm' : 'cool';
      h.node.className = `cell heat ${state}`;
      h.bar.style.width = `${Math.min(100, ratio * 100).toFixed(1)}%`;
      h.deg.textContent = `${state === 'cool' ? '' : state === 'warm' ? 'Warm ' : 'Hot '}${Math.round(s.c)}°`; // a word as well as a colour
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
  let boxes = [], show = 'all', sort = 'stack', seek = '', info = {};
  const cpuHistory = new Map(); // name -> recent CPU samples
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

  // Labelled buttons are for the details; rows only have room for icons.
  function button(cls, name, text, handler) {
    const b = el('button', { type: 'button', class: `act ${cls}`, 'aria-label': `${text} ${name}`, title: text }, icon(cls === 'power' ? 'stop' : cls), el('span', {}, text));
    b.addEventListener('click', () => handler(b));
    return b;
  }

  function row(b) {
    const slugOf = (b.icon.match(/icons\/([a-z0-9-]+)\./) || [])[1] || '';
    const logo = el('span', { class: `logo ${slugOf}` }, b.icon ? el('img', { src: b.icon, alt: '', width: 26, height: 26 }) : el('b', { 'aria-hidden': 'true' }, b.initial));
    if (!b.icon) logo.firstChild.style.background = b.brand;
    const can = page.control === 'true' && !b.locked;
    const make = {
      update: () => button('update', b.name, 'Update', () => startUpdate(b.name)),
      power: () => button('power', b.name, 'Stop', btn => power(b.name, btn)),
      restart: () => button('restart', b.name, 'Restart', () => act(b.name, 'restart')),
      logs: () => button('logs', b.name, 'Logs', () => logs(b.name)),
    };
    const li = el('li', { class: 'box', 'data-name': b.name },
      el('div', { class: 'line' },
        el('span', { class: 'mug' }, logo, el('i', { class: 'dot', 'aria-hidden': 'true' })),
        el('button', { type: 'button', class: 'title', 'aria-expanded': 'false' }),
        el('span', { class: 'flag' }), el('span', { class: 'new' }, can ? make.update() : null),
        el('span', { class: 'cpu' }), el('span', { class: 'mem' }),
        b.locked ? null : el('span', { class: 'quick' }, ...(can ? [make.restart()] : []), make.logs()),
        el('span', { class: 'acts' }, ...(can ? [make.power()] : b.locked ? [el('span', { class: 'locked', title: 'Glance uses this to reach Docker, so it has no controls here' }, icon('lock'))] : []))),
      el('span', { class: 'job', 'aria-live': 'polite' }, el('span', { class: 'job-text' }), el('span', { class: 'job-bar' }, el('i'))),
      el('div', { class: 'more-info' },
        b.locked ? el('p', { class: 'note' }, 'Glance uses this to reach Docker, so it has no controls here.')
          : el('div', { class: 'do' }, ...(can ? [make.power(), make.restart()] : []), make.logs(), ...(can ? [make.update()] : [])),
        el('dl'), el('div', { class: 'chips' })));
    // Pressing anywhere on the line opens the details.
    li.querySelector('.line').addEventListener('click', event => {
      if (event.target.closest('button:not(.title), a')) return;
      toggleDetails(li);
    });
    return li;
  }

  function drawMini(samples) {
    const top = Math.max(5, ...samples), n = samples.length;
    return Home.svg('svg', { class: 'mini', viewBox: '0 0 60 20', preserveAspectRatio: 'none', role: 'img', 'aria-label': `CPU lately, up to ${percent(Math.max(...samples))}` },
      Home.svg('path', { d: 'M' + samples.map((v, i) => `${(i / (n - 1) * 60).toFixed(1)},${(19 - v / top * 17).toFixed(1)}`).join('L') }));
  }

  const ago = at => { const s = Date.now() / 1000 - at; return s < 45 ? 'just now' : `${span(s)} ago`; };
  // One row is open at a time, so the page stays short.
  function toggleDetails(li) {
    const open = !li.classList.contains('open');
    for (const other of rows.values()) if (other === li || other.classList.contains('open')) {
      other.classList.toggle('open', other === li && open);
      other.querySelector('.title').setAttribute('aria-expanded', String(other === li && open));
    }
    const b = boxes.find(x => x.name === li.dataset.name);
    if (open && b) { details(li, b); li.scrollIntoView({ block: 'nearest' }); }
  }
  function details(li, b) {
    const samples = cpuHistory.get(b.name) || [], code = (b.status.match(/^Exited \((\d+)\)/) || [])[1];
    const facts = [
      ['Status', tidy(b.status) + (code && !['0', '137', '143'].includes(code) ? `, with error ${code}` : '')],
      ...(b.state === 'running' && samples.length > 1 ? [['CPU', drawMini(samples)]] : []),
      ...(b.state === 'running' && hostMemory ? [['Memory', `${bytes(b.memory)}, ${percent(b.memory / hostMemory * 100)} of the server’s`]] : []),
      ['Name', b.name],
      ['Image', `${shortImage(b.image)}${{ ready: ', update ready', current: ', up to date', local: ', built here or pinned', failed: ', the registry did not answer' }[b.update] || ''}`],
    ];
    const links = [
      ...(b.open ? [el('a', { class: 'chip solid', href: b.open }, /^open\b/i.test(b.title) ? b.title : `Open ${b.title}`)] : []),
      ...(b.ports || []).map(port => el('a', { class: 'chip', href: `${location.protocol === 'https:' ? 'https' : 'http'}://${location.hostname}:${port}` }, `Port ${port}`)),
    ];
    li.querySelector('dl').replaceChildren(...facts.flatMap(([k, v]) => [el('dt', {}, k), el('dd', {}, v)]));
    // The links only change when the config does; replacing them would drop focus.
    const chips = li.querySelector('.chips'), key = links.map(a => a.href).join();
    if (chips.dataset.key !== key) { chips.dataset.key = key; chips.replaceChildren(...links); }
  }

  // wanted says whether the filter and the search let a container through.
  function wanted(b) {
    const k = pending.get(b.name)?.kind || kind(b);
    if (seek && !`${b.title} ${b.name} ${b.image} ${b.project}`.toLowerCase().includes(seek)) return false;
    return show === 'all' || (show === 'running' && k === 'running') || (show === 'stopped' && k !== 'running') || (show === 'ready' && (b.update === 'ready' || !!b.job));
  }

  function patch(li, b, key = li.dataset.key) {
    const asked = pending.get(b.name), k = asked?.kind || kind(b), job = b.job;
    li.dataset.key = key;
    li.className = `box${li.classList.contains('open') ? ' open' : ''} ${k}${asked ? ' asked' : ''}${/unhealthy/.test(b.status) ? ' unwell' : ''}${b.update === 'ready' ? ' ready' : ''}${working(b) ? ' working' : ''}${job?.done && job.error || li.failing ? ' failed' : ''}${job?.done && !job.error ? ' updated' : ''}`;
    li.hidden = !wanted(b);
    const title = li.querySelector('.title');
    title.textContent = nameIn(b, key);
    title.title = `${b.name}\n${tidy(b.status)}`;
    const running = b.state === 'running' && !asked;
    li.querySelector('.flag').textContent = asked?.text || unusual(b);
    li.querySelector('.cpu').textContent = running && b.cpu >= 0 ? percent(b.cpu) : '';
    li.querySelector('.cpu').classList.toggle('idle', b.cpu < 1);
    li.querySelector('.mem').textContent = asked ? '' : running ? (b.memory ? bytes(b.memory) : '') : k === 'stopped' ? brief(b.status) : '';
    if (li.classList.contains('open')) details(li, b);
    const on = k === 'running' || k === 'restarting';
    for (const power of li.querySelectorAll('.power')) {
      power.disabled = !!asked;
      if (power.classList.contains('confirm')) continue;
      power.querySelector('use').setAttribute('href', on ? '#i-stop' : '#i-play');
      power.querySelector('span').textContent = power.title = on ? 'Stop' : 'Start';
      power.setAttribute('aria-label', `${on ? 'Stop' : 'Start'} ${b.name}`);
    }
    for (const restart of li.querySelectorAll('.restart')) restart.disabled = k !== 'running' || !!asked;
    for (const up of li.querySelectorAll('.update')) {
      up.hidden = !(b.update === 'ready' && !working(b));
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
        draw(info);
      });
      g = el('section', { class: 'stack' }, el('header', {}, fold, el('small', { class: 'count' }), el('span', { class: 'all' })), list);
      if (key !== ALONE && page.control === 'true') {
        const all = (cls, text, action) => {
          const b = button(cls, `everything in ${key}`, text, () => twice(b, text.replace(' all', ''), () => actAll(key, action())));
          return b;
        };
        g.querySelector('.all').append(all('restart', 'Restart all', () => 'restart'), all('power', 'Stop all', () => g.on ? 'stop' : 'start'));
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
    return stacks.contains(document.activeElement) || !!stacks.querySelector('.box.open') || (matchMedia('(hover: hover)').matches && stacks.matches(':hover'));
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
    const count = Math.max(1, Math.min(4, Math.floor(($('stacks').clientWidth + 12) / 352)));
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
  // Searching or filtering looks inside folded stacks too.
  const isFolded = key => folded.has(key) && !seek && show === 'all';

  function draw(data) {
    if (!data.containers) return; // Docker has not answered yet
    info = data;
    boxes = data.containers;
    if (data !== draw.last) {
      draw.last = data;
      for (const b of boxes) {
        const h = cpuHistory.get(b.name) || [];
        if (b.state !== 'running') h.length = 0; else if (b.cpu >= 0) h.push(b.cpu);
        cpuHistory.set(b.name, h.slice(-60));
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
    if (none) stacks.append(el('p', { class: 'note' }, !boxes.length ? 'Docker has no containers yet.' : seek ? `Nothing matches “${$('seek').value.trim()}”.` : 'Nothing here right now.'));

    const count = f => boxes.filter(f).length;
    const counts = { all: boxes.length, running: count(b => kind(b) === 'running'), stopped: count(b => kind(b) !== 'running'), ready: count(b => b.update === 'ready') };
    for (const f of document.querySelectorAll('button[data-show]')) f.querySelector('span').textContent = counts[f.dataset.show];
    document.querySelector('[data-show="ready"]').hidden = !counts.ready && show !== 'ready';
    drawUpdates(counts.ready);
    drawRecent();

    // Update all, one at a time.
    if (queue.length && !boxes.some(working)) startUpdate(queue.shift(), true);
  }

  function heading(g, key, mine) {
    const on = mine.filter(b => b.state === 'running'), shut = isFolded(key);
    g.on = on.length > 0;
    g.classList.toggle('shut', shut);
    g.querySelector('.fold').setAttribute('aria-expanded', String(!shut));
    const memory = on.reduce((sum, b) => sum + b.memory, 0);
    g.querySelector('.count').textContent = !on.length ? 'Stopped' : `${on.length < mine.length ? `${on.length} of ${mine.length}` : on.length} running${memory ? `, ${bytes(memory)}` : ''}`;
    const locked = mine.every(b => b.locked), all = g.querySelector('.all');
    all.hidden = locked;
    const power = all.querySelector('.power'), restart = all.querySelector('.restart');
    if (!power) return;
    restart.hidden = !on.length;
    if (power.classList.contains('confirm')) return;
    power.querySelector('use').setAttribute('href', on.length ? '#i-stop' : '#i-play');
    power.title = power.querySelector('span').textContent = on.length ? 'Stop all' : 'Start all';
    power.setAttribute('aria-label', `${power.title} in ${key}`);
  }

  function drawUpdates(ready) {
    const box = $('updates'), checked = info.checked ? `Checked ${span(Date.now() / 1000 - info.checked)} ago` : 'Not checked yet';
    // Only rebuilt when it says something new, so its buttons keep their focus.
    const key = [ready, info.checking, info.update, queue.length > 0, boxes.some(working), checked].join();
    if (box.dataset.key === key) return;
    box.dataset.key = key;
    const again = el('button', { type: 'button', class: 'act', title: `${checked}. Look again`, 'aria-label': 'Look for updates again' }, icon('restart'));
    again.addEventListener('click', async () => {
      again.disabled = true;
      const res = await send('/api/control/check');
      if (res && !res.ok) toast(await reason(res), 'bad');
      refresh();
    });
    if (info.checking) box.replaceChildren(el('span', { class: 'checking note' }, 'Looking for updates'));
    else if (!ready) box.replaceChildren(el('span', { class: 'note', title: checked }, info.checked ? 'Up to date' : checked), again);
    else if (page.control !== 'true') box.replaceChildren(el('b', {}, `${plural(ready, 'update')} ready`), again);
    else {
      const all = el('button', { type: 'button', class: 'btn blue' }, icon('update'), queue.length ? `Updating, ${queue.length} to go` : boxes.some(working) ? 'Updating' : ready > 1 ? `Update all ${ready}` : `Update ${boxes.find(b => b.update === 'ready').title}`);
      all.disabled = info.update && (queue.length > 0 || boxes.some(working));
      all.addEventListener('click', async () => {
        if (!info.update) return explainUpdates();
        if (!(await ensurePaired())) return;
        // One passkey check up front, rather than one per container.
        const me = Devices.me;
        if (me.passkeys && !me.checkedUntil && !(await Devices.confirmPasskey())) return;
        queue.push(...boxes.filter(b => b.update === 'ready' && !b.locked).map(b => b.name));
        refresh();
      });
      box.replaceChildren(all, again);
    }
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
    const done = () => { clearTimeout(btn.timer); btn.classList.remove('confirm'); draw(info); };
    if (btn.classList.contains('confirm')) { done(); run(); return; }
    btn.classList.add('confirm');
    btn.querySelector('span').textContent = `${word}?`;
    btn.setAttribute('aria-label', `Press again to ${word.toLowerCase()}`);
    clearTimeout(btn.timer);
    btn.timer = setTimeout(() => { btn.querySelector('span').textContent = btn.title; done(); }, 3000);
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
      draw(info);
    });
  }
  for (const f of document.querySelectorAll('[data-sort]')) {
    f.addEventListener('click', () => {
      sort = f.dataset.sort;
      for (const o of document.querySelectorAll('[data-sort]')) o.setAttribute('aria-pressed', String(o === f));
      draw(info);
    });
  }

  $('seek').addEventListener('input', () => { seek = $('seek').value.trim().toLowerCase(); draw(info); });
  $('seek').addEventListener('keydown', event => {
    if (event.key === 'Escape') { $('seek').value = seek = ''; draw(info); }
    if (event.key !== 'Enter') return;
    const found = boxes.filter(wanted); // Enter opens the only match
    if (found.length === 1 && !rows.get(found[0].name).classList.contains('open')) toggleDetails(rows.get(found[0].name));
  });
  document.addEventListener('keydown', event => {
    if (event.key !== '/' || event.ctrlKey || event.metaKey || event.target.closest('input, textarea, dialog')) return;
    event.preventDefault();
    $('seek').focus();
  });
  new ResizeObserver(() => draw(info)).observe($('stacks'));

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

  // ---------- Logs ----------
  let following = null;
  async function logs(name) {
    // Logs can hold secrets, so they need a paired device too.
    const first = await call('GET', `/api/containers/${encodeURIComponent(name)}/logs`);
    if (!first) return;
    if (!first.ok) { toast(await reason(first, 'Could not read the logs.'), 'bad'); return; }
    const dialog = $('logs'), pre = $('logs-text');
    $('logs-title').textContent = boxes.find(b => b.name === name)?.title || name;
    pre.textContent = '';
    dialog.showModal();
    const load = async () => {
      const res = await fetch(`/api/containers/${encodeURIComponent(name)}/logs`).catch(() => null);
      if (res?.status === 401 || res?.status === 403) { dialog.close(); toast(await reason(res), 'bad'); return; }
      const text = res?.ok ? await res.text() : 'Could not read the logs.';
      const atEnd = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 40;
      if (text !== pre.textContent) {
        pre.textContent = text || 'Nothing printed yet.';
        if (atEnd || !following) pre.scrollTop = pre.scrollHeight;
      }
    };
    await load();
    clearInterval(following);
    following = setInterval(load, 3000);
  }
  $('logs-close').addEventListener('click', () => $('logs').close());
  $('logs').addEventListener('close', () => { clearInterval(following); following = null; });
})();
