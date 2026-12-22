// The control center: the server's vitals and every container, with start, stop,
// restart, logs and updates. Rows are patched in place, so nothing jumps while
// you look at it.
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
  const fill = (id, p) => { $(id).style.width = `${Math.min(100, Math.max(0, p))}%`; $(id).parentElement.classList.toggle('hot', p >= 90); };
  let hostMemory = 0;
  poll('/widgets/system', 3, v => {
    history.push(v.cpu);
    hostMemory = v.memTotal;
    $('v-cpu').textContent = `${Math.round(v.cpu)}%`;
    $('v-cpu-note').textContent = `${plural(v.cores.length, 'core')}, load ${v.load[0]}`;
    spark();
    $('v-mem').textContent = bytes(v.memUsed);
    $('v-mem-note').textContent = `of ${bytes(v.memTotal)}`;
    fill('v-mem-bar', v.memUsed / v.memTotal * 100);
    const worst = v.disks.reduce((a, d) => (d.used / d.total > a.used / a.total ? d : a), v.disks[0] || { used: 0, total: 1 });
    $('v-disk').textContent = `${bytes(worst.total - worst.used)} free`;
    $('v-disk-note').textContent = `of ${bytes(worst.total)}${v.disks.length > 1 ? ` on ${worst.path}` : ''}`;
    fill('v-disk-bar', worst.used / worst.total * 100);
    $('v-up').textContent = `Up ${span(v.uptime)}`;
    $('v-net').textContent = `${bytes(v.rx)}/s in, ${bytes(v.tx)}/s out`;
    drawTemps(v.temps || []);
  });

  // ---------- Temperatures: a gauge per chip, filled up to what the chip says is too hot ----------
  const gauges = new Map();
  const FALLBACK = { CPU: 95, NVMe: 75, Drive: 55, GPU: 90 }; // for chips that give no limit
  function drawTemps(list) {
    const box = $('temps');
    box.hidden = !list.length;
    const wanted = new Set(list.map(s => s.label));
    for (const [label, g] of gauges) if (!wanted.has(label)) { g.node.remove(); gauges.delete(label); }
    for (const s of list) {
      let g = gauges.get(s.label);
      if (!g) {
        const d = 'M12 52A38 38 0 0 1 88 52';
        const arc = Home.svg('path', { class: 'arc', d, pathLength: 100 });
        g = { arc, deg: el('b', { class: 'deg' }), note: el('small', {}) };
        g.node = el('div', { class: 'gauge' },
          Home.svg('svg', { viewBox: '0 0 100 58', 'aria-hidden': 'true' }, Home.svg('path', { class: 'track', d, pathLength: 100 }), arc),
          g.deg, el('span', { class: 'name' }, s.label), g.note);
        gauges.set(s.label, g);
        box.append(g.node);
      }
      const limit = s.limit || FALLBACK[s.label.split(' ')[0]] || 85, ratio = s.c / limit;
      const state = ratio >= .85 ? 'hot' : ratio >= .7 ? 'warm' : 'cool'; // always a word as well as a colour
      g.arc.style.setProperty('--fill', Math.min(100, ratio * 100).toFixed(1));
      g.node.className = `gauge ${state}`;
      g.deg.textContent = `${Math.round(s.c)}°`;
      g.note.textContent = `${{ cool: 'Cool', warm: 'Warm', hot: 'Hot' }[state]}, limit ${Math.round(limit)}°`;
      g.node.setAttribute('role', 'img');
      g.node.setAttribute('aria-label', `${s.label} ${Math.round(s.c)} degrees, ${state}`);
    }
  }

  const statsOff = $('stats-off');
  const label = () => { statsOff.textContent = store.get('stats-off') ? 'Show server stats on the home page' : 'Hide server stats on the home page'; };
  statsOff.addEventListener('click', () => { store.set('stats-off', store.get('stats-off') ? null : '1'); label(); });
  label();

  if (page.docker !== 'true' || page.home !== 'true') return;

  // ---------- Password ----------
  let password = (() => { try { return sessionStorage.getItem('glance-pw') || ''; } catch { return ''; } })();
  const remember = p => { password = p; try { p ? sessionStorage.setItem('glance-pw', p) : sessionStorage.removeItem('glance-pw'); } catch {} drawLock(); };
  const auth = () => ({ Authorization: `Basic ${btoa(String.fromCharCode(...new TextEncoder().encode(`me:${password}`)))}` });
  const lock = $('lock');
  function drawLock() {
    lock.hidden = page.control !== 'true';
    lock.querySelector('span').textContent = password ? 'Lock' : 'Unlock';
    lock.classList.toggle('open', !!password);
  }
  lock.addEventListener('click', () => password ? remember('') : unlock());
  drawLock();

  let waiting = null;
  function unlock(why) {
    $('unlock-why').textContent = why || 'Enter the control password from your config file.';
    $('unlock-problem').textContent = '';
    $('password').value = '';
    $('unlock').showModal();
    return new Promise(resolve => { waiting = resolve; });
  }
  $('unlock-cancel').addEventListener('click', () => $('unlock').close());
  $('unlock').addEventListener('close', () => { waiting?.(false); waiting = null; });
  $('unlock-form').addEventListener('submit', async event => {
    event.preventDefault();
    const go = $('unlock-go'), tried = $('password').value;
    go.disabled = true;
    const before = password;
    password = tried;
    const any = boxes[0]?.name || 'x';
    const res = await fetch(`/api/containers/${encodeURIComponent(any)}`, { headers: auth() }).catch(() => null);
    go.disabled = false;
    if (!res || res.status === 401) {
      password = before;
      $('unlock-problem').textContent = res ? 'That password did not work.' : 'Glance did not answer. Try again.';
      $('password').select();
      return;
    }
    remember(tried);
    const done = waiting;
    waiting = null;
    $('unlock').close();
    done?.(true);
  });

  async function send(path) {
    if (!password && !(await unlock())) return null;
    let res = await fetch(path, { method: 'POST', headers: auth() }).catch(() => null);
    if (res?.status === 401) {
      remember('');
      if (!(await unlock('That password no longer works. Enter it again.'))) return null;
      res = await fetch(path, { method: 'POST', headers: auth() }).catch(() => null);
    }
    return res;
  }

  // ---------- Containers ----------
  let boxes = [], show = 'all', sort = 'stack', info = {};
  const cpuHistory = new Map(); // name -> recent CPU samples
  const jobWas = new Map();     // name -> whether an update was running, to tell when it ends
  const rows = new Map();
  const groups = new Map();
  const pending = new Map(); // name -> what we asked for, until Docker shows it
  const queue = [];          // names waiting for "Update all"

  const tidy = s => s.replace(/^Exited \(\d+\) Less than a second ago/, 'Stopped just now').replace(/^Exited \(\d+\) /, 'Stopped ').replace(/^Up Less than a second/, 'Just started').replace(/ \(healthy\)$/, '')
    .replace(/ \(health: starting\)$/, ', starting').replace(/^Created$/, 'Never started');
  const shortImage = i => i.replace(/^(docker\.io|lscr\.io|ghcr\.io|registry\.hub\.docker\.com)\//, '').replace(/^library\//, '');
  const percent = n => `${n < 10 ? n.toFixed(1) : Math.round(n)}%`;
  const kind = b => b.state === 'running' ? 'running' : ['restarting', 'paused'].includes(b.state) ? b.state : 'stopped';

  function button(cls, name, text, handler) {
    const b = el('button', { type: 'button', class: `act ${cls}`, 'aria-label': `${text} ${name}`, title: text }, icon(cls === 'power' ? 'stop' : cls), el('span', {}, text));
    b.addEventListener('click', () => handler(b));
    return b;
  }

  function row(b) {
    const slugOf = (b.icon.match(/icons\/([a-z0-9-]+)\./) || [])[1] || '';
    const logo = el('span', { class: `logo ${slugOf}` }, b.icon ? el('img', { src: b.icon, alt: '', width: 40, height: 40 }) : el('b', { 'aria-hidden': 'true' }, b.initial));
    if (!b.icon) logo.firstChild.style.background = b.brand;
    const title = b.open ? el('a', { class: 'title', href: b.open }, b.title) : el('strong', { class: 'title' }, b.title);
    const li = el('li', { class: 'box', 'data-name': b.name },
      logo,
      el('span', { class: 'who' }, title, el('small', { class: 'image', title: b.image }, b.title !== b.name ? `${b.name}, ${shortImage(b.image)}` : shortImage(b.image))),
      el('span', { class: 'state' }, el('i', { class: 'dot', 'aria-hidden': 'true' }), el('span', { class: 'status' })),
      el('span', { class: 'use' }, svgSpark(), el('span', { class: 'nums' }, el('span', { class: 'cpu' }), el('span', { class: 'mem' })), el('span', { class: 'share', title: 'Share of the server’s memory' }, el('i'))),
      el('span', { class: 'acts' }),
      el('span', { class: 'job', 'aria-live': 'polite' }, el('span', { class: 'job-text' }), el('span', { class: 'job-bar' }, el('i'))),
      el('div', { class: 'more-info' }));
    li.style.setProperty('--brand', b.brand);
    // Pressing the row, not one of its buttons or links, opens its details.
    li.addEventListener('click', event => {
      if (event.target.closest('button, a')) return;
      toggleDetails(li);
    });
    li.insertBefore(el('button', { type: 'button', class: 'expand', 'aria-expanded': 'false', 'aria-label': `Details for ${b.title}`, title: 'Details' }, icon('down')), li.querySelector('.job'));
    li.querySelector('.expand').addEventListener('click', () => toggleDetails(li));
    const acts = li.querySelector('.acts');
    if (b.locked) {
      acts.append(el('span', { class: 'locked', title: b.locked }, icon('lock'), el('span', {}, 'Glance’s Docker access')));
    } else if (page.control === 'true') {
      acts.append(
        button('update', b.name, 'Update', () => startUpdate(b.name)),
        button('power', b.name, 'Stop', btn => power(b.name, btn)),
        button('restart', b.name, 'Restart', () => act(b.name, 'restart')),
        button('logs', b.name, 'Logs', () => logs(b.name)));
    } else {
      acts.append(button('logs', b.name, 'Logs', () => logs(b.name)));
    }
    return li;
  }

  function svgSpark() {
    const ns = 'http://www.w3.org/2000/svg', svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('class', 'mini');
    svg.setAttribute('viewBox', '0 0 60 20');
    svg.setAttribute('preserveAspectRatio', 'none');
    svg.setAttribute('aria-hidden', 'true');
    svg.append(document.createElementNS(ns, 'path'));
    return svg;
  }
  function drawMini(li, samples) {
    const path = li.querySelector('.mini path');
    if (samples.length < 2) { path.setAttribute('d', ''); return; }
    const top = Math.max(5, ...samples), n = samples.length;
    path.setAttribute('d', 'M' + samples.map((v, i) => `${(i / (n - 1) * 60).toFixed(1)},${(19 - v / top * 17).toFixed(1)}`).join('L'));
  }

  const ago = at => { const s = Date.now() / 1000 - at; return s < 45 ? 'just now' : `${span(s)} ago`; };
  function toggleDetails(li) {
    const open = !li.classList.contains('open');
    li.classList.toggle('open', open);
    li.querySelector('.expand').setAttribute('aria-expanded', String(open));
    const b = boxes.find(x => x.name === li.dataset.name);
    if (open && b) details(li, b);
  }
  function details(li, b) {
    const facts = [
      ['Container', b.name],
      ['Image', b.image],
      ['Stack', b.project || 'none'],
      ['Image is', { ready: 'out of date, an update is ready', current: 'up to date', local: 'built here or pinned', failed: 'not checked, the registry did not answer' }[b.update] || 'not checked yet'],
    ];
    const links = [
      ...(b.open ? [el('a', { class: 'chip solid', href: b.open }, /^open\b/i.test(b.title) ? b.title : `Open ${b.title}`)] : []),
      ...(b.ports || []).map(port => el('a', { class: 'chip', href: `${location.protocol === 'https:' ? 'https' : 'http'}://${location.hostname}:${port}` }, `Port ${port}`)),
    ];
    li.querySelector('.more-info').replaceChildren(
      el('dl', {}, ...facts.flatMap(([k, v]) => [el('dt', {}, k), el('dd', {}, v)])),
      links.length ? el('div', { class: 'chips' }, ...links) : el('p', { class: 'note' }, 'No ports published on the network.'));
  }

  function patch(li, b) {
    const k = pending.get(b.name)?.kind || kind(b), job = b.job;
    li.className = `box${li.classList.contains('open') ? ' open' : ''} ${k}${b.update === 'ready' ? ' ready' : ''}${job && !job.done ? ' working' : ''}${job?.done && job.error ? ' failed' : ''}${job?.done && !job.error ? ' updated' : ''}`;
    li.hidden = !(show === 'all' || (show === 'running' && k === 'running') || (show === 'stopped' && k !== 'running') || (show === 'ready' && (b.update === 'ready' || job)));
    const status = pending.get(b.name)?.text || tidy(b.status);
    li.querySelector('.status').textContent = status;
    li.querySelector('.state').classList.toggle('warn', /unhealthy/.test(b.status));
    li.querySelector('.cpu').textContent = b.state === 'running' ? percent(b.cpu) : '';
    li.querySelector('.mem').textContent = b.state === 'running' && b.memory ? bytes(b.memory) : '';
    const share = li.querySelector('.share i');
    share.style.width = `${hostMemory && b.state === 'running' ? Math.min(100, b.memory / hostMemory * 100) : 0}%`;
    drawMini(li, b.state === 'running' ? cpuHistory.get(b.name) || [] : []);
    if (li.classList.contains('open')) details(li, b);
    const power = li.querySelector('.power');
    if (power && !power.classList.contains('confirm')) {
      const on = k === 'running' || k === 'restarting';
      power.querySelector('use').setAttribute('href', on ? '#i-stop' : '#i-play');
      power.querySelector('span').textContent = on ? 'Stop' : 'Start';
      power.setAttribute('aria-label', `${on ? 'Stop' : 'Start'} ${b.name}`);
      power.title = on ? 'Stop' : 'Start';
    }
    const restart = li.querySelector('.restart');
    if (restart) restart.disabled = k !== 'running';
    const up = li.querySelector('.update');
    if (up) {
      up.hidden = !(b.update === 'ready' && !(job && !job.done));
      // Not disabled: a greyed-out button cannot say why. Pressing it explains.
      up.classList.toggle('off', !info.update);
      up.setAttribute('aria-disabled', String(!info.update));
      up.title = info.update ? 'Download the new image and restart' : 'Updating from here is off. Press to see how to turn it on';
    }
    const text = li.querySelector('.job-text'), bar = li.querySelector('.job-bar i');
    if (job) {
      text.textContent = job.error ? `Update failed: ${job.error}` : job.phase === 'Downloading' ? `Downloading ${Math.round(job.percent)}%` : job.phase;
      bar.style.width = `${job.done ? 100 : job.phase === 'Downloading' ? job.percent * .85 : job.phase === 'Restarting' ? 92 : 4}%`;
    } else {
      text.textContent = '';
    }
  }

  function group(project) {
    let g = groups.get(project);
    if (!g) {
      const list = el('ul', { class: 'boxes' });
      g = el('section', { class: 'stack' }, el('header', {}, el('h2', {}, project || 'On their own'), el('small', { class: 'count' })), list);
      g.list = list;
      groups.set(project, g);
    }
    return g;
  }

  function draw(data) {
    info = data;
    boxes = data.containers;
    for (const b of boxes) {
      const h = cpuHistory.get(b.name) || [];
      if (b.state === 'running') h.push(b.cpu); else h.length = 0;
      cpuHistory.set(b.name, h.slice(-30));
      // Say when an update ends.
      const running = !!(b.job && !b.job.done);
      if (jobWas.get(b.name) && !running && b.job) {
        b.job.error ? toast(`Could not update ${b.title}: ${b.job.error}`, 'bad') : toast(b.job.phase === 'Updated' ? `${b.title} updated` : `${b.title} was already up to date`);
      }
      jobWas.set(b.name, running);
    }
    if (sort !== 'stack') boxes = [...boxes].sort((a, b) => sort === 'cpu' ? b.cpu - a.cpu : b.memory - a.memory);
    for (const [name, want] of pending) {
      const b = boxes.find(x => x.name === name);
      if (!b || Date.now() > want.until || kind(b) === want.kind) pending.delete(name);
    }
    const stacks = $('stacks');
    stacks.querySelector('.loading')?.remove();
    const seen = new Set();
    const order = [];
    for (const b of boxes) {
      seen.add(b.name);
      let li = rows.get(b.name);
      if (!li) { li = row(b); rows.set(b.name, li); }
      patch(li, b);
      const g = group(sort === 'stack' ? b.project : '\u0000');
      if (!order.includes(g)) order.push(g);
      const mates = boxes.filter(x => sort !== 'stack' || x.project === b.project);
      if (li.parentElement !== g.list || li !== g.list.children[mates.indexOf(b)]) g.list.append(li);
    }
    for (const [name, li] of rows) if (!seen.has(name)) { li.remove(); rows.delete(name); }
    for (const g of order) {
      const mine = boxes.filter(b => group(sort === 'stack' ? b.project : '\u0000') === g);
      g.querySelector('h2').textContent = sort === 'stack' ? (g === groups.get('') ? 'On their own' : [...groups].find(([, v]) => v === g)[0]) : `By ${sort === 'cpu' ? 'CPU' : 'memory'}`;
      g.querySelector('.count').textContent = `${mine.filter(b => b.state === 'running').length} of ${mine.length} running`;
      g.hidden = ![...g.list.children].some(li => !li.hidden);
    }
    const current = [...stacks.children];
    if (order.some((g, i) => current[i] !== g) || current.length !== order.length) stacks.replaceChildren(...order);
    if (!boxes.length) stacks.replaceChildren(el('p', { class: 'note' }, 'Docker has no containers yet.'));

    const count = f => boxes.filter(f).length;
    const counts = { all: boxes.length, running: count(b => kind(b) === 'running'), stopped: count(b => kind(b) !== 'running'), ready: count(b => b.update === 'ready') };
    for (const f of document.querySelectorAll('button[data-show]')) f.querySelector('span').textContent = counts[f.dataset.show];
    document.querySelector('[data-show="ready"]').hidden = !counts.ready && show !== 'ready';
    drawUpdates(counts.ready);
    drawRecent();

    // Update all, one at a time.
    if (queue.length && !boxes.some(b => b.job && !b.job.done)) startUpdate(queue.shift(), true);
  }

  function drawUpdates(ready) {
    const box = $('updates'), parts = [];
    const ago = info.checked ? `Checked ${span(Date.now() / 1000 - info.checked)} ago.` : '';
    const again = el('button', { type: 'button', class: 'textual' }, 'Check again');
    again.addEventListener('click', async () => {
      again.disabled = true;
      await fetch('/api/control/check', { method: 'POST' }).catch(() => {});
      refresh();
    });
    if (info.checking) parts.push(el('span', { class: 'checking' }, 'Looking for updates'));
    else if (ready) {
      parts.push(el('b', {}, `${plural(ready, 'update')} ready`));
      if (info.update && page.control === 'true') {
        const all = el('button', { type: 'button', class: 'btn solid' }, icon('update'), queue.length ? 'Updating' : 'Update all');
        all.disabled = queue.length > 0 || boxes.some(b => b.job && !b.job.done);
        all.addEventListener('click', async () => {
          if (!password && !(await unlock())) return;
          queue.push(...boxes.filter(b => b.update === 'ready' && !b.locked).map(b => b.name));
          refresh();
        });
        parts.push(all);
      }
      parts.push(el('span', { class: 'note' }, ago), again);
    } else parts.push(el('span', {}, info.checked ? 'Every image is up to date.' : ''), el('span', { class: 'note' }, ago), again);
    if (ready && !info.update && page.control === 'true') parts.push(el('div', { class: 'how wide' },
      el('b', {}, 'Updating from here is off'),
      el('p', {}, 'It needs a third Docker proxy, kept separate because it can create containers, which is root-level access. To turn it on, on the server:'),
      el('ol', {},
        el('li', {}, 'Start the proxies: ', el('code', {}, 'docker compose -f /usr/local/share/homelab-screen/docker-proxy.yml up -d')),
        el('li', {}, 'In ', el('code', {}, '/etc/homelab-screen/config.json'), ' add ', el('code', {}, '"update": "http://127.0.0.1:2377"'), ' inside ', el('code', {}, 'docker')),
        el('li', {}, 'Restart: ', el('code', {}, 'sudo systemctl restart homelab-screen'))),
      el('p', { class: 'note' }, 'Skip it if you would rather update from a terminal.')));
    if (page.control !== 'true') parts.push(el('p', { class: 'note wide' }, 'Starting and stopping is off. Set docker.control and docker.password in your config to turn it on.'));
    box.replaceChildren(...parts);
  }

  async function act(name, action) {
    const li = rows.get(name);
    const res = await send(`/api/containers/${encodeURIComponent(name)}/${action}`);
    if (!res) return;
    const title = boxes.find(x => x.name === name)?.title || name;
    if (!res.ok) { flash(li, (await res.text()) || 'Docker refused.'); toast(`Could not ${action} ${title}`, 'bad'); return; }
    toast({ stop: `${title} stopped`, start: `${title} started`, restart: `${title} restarted` }[action]);
    pending.set(name, { kind: action === 'stop' ? 'stopped' : 'running', text: { stop: 'Stopping', start: 'Starting', restart: 'Restarting' }[action], until: Date.now() + 30000 });
    if (action === 'restart') pending.get(name).text = 'Restarted just now';
    const b = boxes.find(x => x.name === name);
    if (b) patch(li, b);
    refresh();
  }

  // Stopping asks once more on the same button, so a stray tap does nothing.
  function power(name, btn) {
    const b = boxes.find(x => x.name === name);
    if (!b) return;
    if (kind(b) !== 'running') return act(name, 'start');
    if (!btn.classList.contains('confirm')) {
      btn.classList.add('confirm');
      btn.querySelector('span').textContent = 'Stop?';
      btn.setAttribute('aria-label', `Press again to stop ${name}`);
      clearTimeout(btn.timer);
      btn.timer = setTimeout(() => { btn.classList.remove('confirm'); patch(rows.get(name), b); }, 3000);
      return;
    }
    clearTimeout(btn.timer);
    btn.classList.remove('confirm');
    act(name, 'stop');
  }

  async function startUpdate(name, queued) {
    if (!info.update) {
      toast('Updating from here is off. The steps are at the top of the list.', 'bad');
      $('updates').scrollIntoView({ behavior: 'smooth', block: 'center' });
      $('updates').classList.add('look');
      setTimeout(() => $('updates').classList.remove('look'), 2500);
      return;
    }
    const res = await send(`/api/containers/${encodeURIComponent(name)}/update`);
    if (!res) { if (queued) queue.length = 0; return; }
    if (!res.ok) flash(rows.get(name), await res.text());
    refresh();
  }

  function flash(li, text) {
    if (!li) return;
    const t = li.querySelector('.job-text');
    li.classList.add('failed');
    t.textContent = text;
    setTimeout(() => { li.classList.remove('failed'); t.textContent = ''; }, 6000);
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

  // ---------- Confirmations ----------
  function toast(text, kind = 'good') {
    const t = el('div', { class: `toast ${kind}` }, icon(kind === 'bad' ? 'close' : 'check'), el('span', {}, text));
    $('toasts').append(t);
    setTimeout(() => { t.classList.add('leaving'); setTimeout(() => t.remove(), 300); }, kind === 'bad' ? 7000 : 3500);
  }

  // ---------- Recent: what Glance saw and what was done here ----------
  let seen = [];
  poll('/widgets/activity', 30, events => { seen = events; drawRecent(); });
  // Apps that went down or came back within a minute of each other are one
  // line, so a server restart doesn't fill the list.
  function together(events) {
    const runs = [];
    for (const e of [...events].sort((a, b) => b.at - a.at)) {
      const run = runs.at(-1);
      if (run && run.up === e.up && run.at - e.at < 60) run.names.push(e.name);
      else runs.push({ at: e.at, up: e.up, after: e.after, names: [e.name] });
    }
    const list = names => names.length < 3 ? names.join(' and ') : `${names[0]}, ${names[1]} and ${plural(names.length - 2, 'other')}`;
    return runs.map(r => ({
      at: r.at, bad: !r.up,
      text: r.names.length > 1 ? `${list(r.names)} ${r.up ? 'came back' : 'went down'}` : r.up ? `${r.names[0]} came back after ${span(r.after)}` : `${r.names[0]} went down`,
    }));
  }

  function drawRecent() {
    const title = name => boxes.find(b => b.name === name)?.title || name;
    const items = [
      ...together(seen),
      ...(info.recent || []).map(d => ({ at: d.at, bad: !!d.error, text: d.error ? `Could not ${d.what} ${title(d.name)}` : `${title(d.name)} ${{ start: 'started', stop: 'stopped', restart: 'restarted', update: 'updated' }[d.what]}` })),
    ].sort((a, b) => b.at - a.at).slice(0, 12);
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
    const busy = pending.size || queue.length || boxes.some(b => b.job && !b.job.done) || info.checking;
    timer = setTimeout(refresh, busy ? 1500 : 5000);
  }
  document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
  refresh();

  // ---------- Logs ----------
  let following = null;
  async function logs(name) {
    if (!password && !(await unlock('Logs can hold secrets, so they need the control password too.'))) return;
    const dialog = $('logs'), pre = $('logs-text');
    $('logs-title').textContent = boxes.find(b => b.name === name)?.title || name;
    pre.textContent = '';
    dialog.showModal();
    const load = async () => {
      const res = await fetch(`/api/containers/${encodeURIComponent(name)}/logs`, { headers: auth() }).catch(() => null);
      if (res?.status === 401) { dialog.close(); remember(''); return; }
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
