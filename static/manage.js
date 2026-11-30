// Running the lab: a details panel per service (uptime, history, restart, logs),
// the activity feed and the setup check.
(() => {
  const { el, svg } = Home;
  const ago = at => {
    const s = Math.max(0, Date.now() / 1000 - at);
    return s < 90 ? 'just now' : s < 5400 ? `${Math.round(s / 60)}m ago` : s < 172800 ? `${Math.round(s / 3600)}h ago` : `${Math.round(s / 86400)}d ago`;
  };
  const web = url => /^https?:\/\//i.test(url || '') ? url : null;

  // One bar per half hour, oldest first. Gaps are times nothing was checked.
  Home.strip = (bars, caption) => {
    const strip = el('div', { class: 'strip', role: 'img', 'aria-label': 'Availability over the last 24 hours' });
    bars.forEach((v, i) => {
      const mark = el('i', { class: v < 0 ? 'unseen' : v === 1 ? 'ok' : v === 0 ? 'bad' : 'part' });
      if (caption) mark.addEventListener('pointerenter', () => {
        const at = new Date(Date.now() - (bars.length - 1 - i) * 1800000);
        caption.textContent = `${at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })} · ${v < 0 ? 'not checked' : `${Math.round(v * 100)}% up`}`;
      });
      strip.append(mark);
    });
    return strip;
  };

  const eventRow = (event, named) => el('li', { class: event.up ? 'came' : 'went' },
    el('span', {}, named ? el('b', {}, event.name, ' ') : null, event.up ? `back after ${Home.span(event.after)}` : 'went down'),
    el('time', { datetime: new Date(event.at * 1000).toISOString(), title: new Date(event.at * 1000).toLocaleString() }, ago(event.at)));

  Home.render.activity = (body, events) => {
    body.replaceChildren(events.length
      ? el('ul', { class: 'events' }, ...events.slice(0, 8).map(e => eventRow(e, true)))
      : el('p', { class: 'note' }, 'Nothing has gone down since watching began.'));
  };

  // Shown only when there is something to fix.
  Home.render.setup = (body, setup) => {
    const box = body.closest('.widget');
    box.classList.toggle('quiet', !setup.mismatches.length && !setup.found.length);
    const copy = text => {
      const button = el('button', { type: 'button', class: 'btn' }, 'Copy config');
      button.addEventListener('click', async () => {
        // The clipboard needs HTTPS; over plain LAN HTTP, show the text instead.
        try { await navigator.clipboard.writeText(text); button.textContent = 'Copied'; } catch { button.replaceWith(el('code', {}, text)); }
      });
      return button;
    };
    body.replaceChildren(el('ul', { class: 'fixes' },
      ...setup.mismatches.map(m => el('li', {},
        el('span', {}, el('b', {}, `${m.service}: wrong port?`), el('small', {}, `Config says ${m.configured}, but the container publishes ${m.suggested.join(' or ')}`)),
        copy(m.suggested[0]))),
      ...setup.found.map(f => el('li', {},
        el('span', {}, el('b', {}, `${f.container} is not on the dashboard`), el('small', {}, `Running with port ${f.port} open. Add it to "services".`)),
        copy(f.snippet)))));
  };

  // ---------- Details panel ----------
  const drawer = document.getElementById('drawer');
  if (!drawer) return;
  const content = drawer.querySelector('.content');
  let password = '', follow, current = 0;

  // credentials: 'omit' keeps the browser's own password prompt out of the way.
  const api = (path, options = {}) => fetch(path, {
    ...options, credentials: 'omit', signal: AbortSignal.timeout(100000),
    headers: { Authorization: `Basic ${btoa(String.fromCharCode(...new TextEncoder().encode(`me:${password}`)))}` },
  });

  function controls(name, container, opened) {
    const section = el('section', {}, el('h3', {}, `Container · ${container}`));
    const say = text => section.append(el('p', { class: 'caption' }, text));
    if (!container) return null;
    if (drawer.dataset.controls !== 'true') {
      say(drawer.dataset.docker === 'true'
        ? 'Controls work only at home. Open the dashboard by the server’s IP address, or add its name to docker.hosts.'
        : 'Set docker.password in the config to restart containers and read logs from here.');
      return section;
    }
    const area = el('div', { class: 'control' });
    section.append(area);
    const live = () => opened === current && drawer.open;

    const unlock = problem => {
      clearTimeout(follow);
      const input = el('input', { type: 'password', autocomplete: 'current-password', required: '', id: 'docker-password' });
      const form = el('form', {}, el('label', { for: 'docker-password' }, 'Control password'),
        el('div', { class: 'row' }, input, el('button', { class: 'btn' }, 'Unlock')),
        problem ? el('p', { class: 'problem', role: 'alert' }, problem) : null);
      form.addEventListener('submit', event => { event.preventDefault(); password = input.value; show(); });
      area.replaceChildren(form);
    };

    async function show() {
      const base = `/api/containers/${encodeURIComponent(container)}`;
      const state = el('p', { class: 'state' }), buttons = el('div', { class: 'actions' }), note = el('p', { class: 'problem', role: 'alert' });
      const log = el('pre', { tabindex: 0, 'aria-label': `Last log lines of ${container}` }, 'Loading logs');
      const lock = el('button', { type: 'button', class: 'btn' }, 'Lock');
      lock.addEventListener('click', () => { password = ''; unlock(); });

      async function info() {
        const res = await api(base);
        if (res.status === 401) { password = ''; unlock('Wrong password.'); return false; }
        if (!res.ok) throw new Error(await res.text());
        const data = await res.json();
        state.className = `state ${data.state}`;
        state.textContent = `${data.state} · ${data.status}`;
        const actions = data.state === 'running' ? ['restart', 'stop'] : data.state === 'missing' ? [] : ['start'];
        buttons.replaceChildren(...actions.map(action => {
          const button = el('button', { type: 'button', class: `btn${action === 'stop' ? ' danger' : ''}` }, action[0].toUpperCase() + action.slice(1));
          button.addEventListener('click', () => act(action));
          return button;
        }), lock);
        return true;
      }

      async function logs() {
        clearTimeout(follow);
        if (!live() || !password) return;
        if (!document.hidden) {
          try {
            const res = await api(`${base}/logs`);
            const text = res.ok ? await res.text() : 'Logs unavailable.';
            // Follow the newest line unless you have scrolled up to read.
            const atEnd = log.scrollHeight - log.scrollTop - log.clientHeight < 30 || log.textContent === 'Loading logs';
            log.textContent = text || 'No output yet.';
            if (atEnd) log.scrollTop = log.scrollHeight;
          } catch { log.textContent = 'Logs unavailable.'; }
        }
        if (live() && password) follow = setTimeout(logs, 3000);
      }

      async function act(action) {
        if (action !== 'start' && !confirm(`${action[0].toUpperCase() + action.slice(1)} ${name}?`)) return;
        for (const b of buttons.children) b.disabled = true;
        note.textContent = '';
        state.textContent = `${action === 'stop' ? 'Stopping' : `${action[0].toUpperCase() + action.slice(1)}ing`}…`;
        try {
          const res = await api(`${base}/${action}`, { method: 'POST' });
          if (!res.ok) note.textContent = await res.text();
          await info();
          logs();
        } catch { note.textContent = 'No answer from the dashboard. Check again in a moment.'; }
        // Lock is reused between redraws, so every button is switched back on.
        for (const b of buttons.children) b.disabled = false;
      }

      area.replaceChildren(el('p', { class: 'caption' }, 'Checking'));
      try {
        if (!await info() || !live()) return;
        area.replaceChildren(state, buttons, note, log);
        logs();
      } catch (error) {
        password = '';
        unlock(error.message || 'Cannot reach the dashboard.');
      }
    }

    password ? show() : unlock();
    return section;
  }

  Home.details = async name => {
    const card = document.querySelector(`.card[data-name="${CSS.escape(name)}"]`);
    if (!card) return;
    const opened = ++current;
    clearTimeout(follow);
    const status = Home.status?.find(s => s.name === name);
    const logo = card.querySelector('.logo').cloneNode(true);
    const close = el('button', { type: 'button', class: 'btn', 'aria-label': 'Close' }, '✕');
    close.addEventListener('click', () => drawer.close());
    const lasted = status ? Home.span(Date.now() / 1000 - status.since) : '';
    const head = el('header', { style: `--brand:${card.style.getPropertyValue('--brand')}` }, logo,
      el('div', {}, el('h2', {}, name), el('p', { class: `state ${!status ? '' : status.up ? 'running' : 'missing'}` },
        !status ? 'Not checked yet' : status.up ? `Online ${lasted} · ${status.ms} ms` : `Down for ${lasted}`)), close);
    const opens = el('div', { class: 'actions' }, ...['local', 'public'].map(kind => web(card.dataset[kind])
      ? el('a', { class: 'btn', href: card.dataset[kind] }, `Open ${kind}`) : null));
    const percent = v => v < 0 ? '–' : `${v >= 99.95 ? 100 : v.toFixed(1)}%`;
    const caption = el('p', { class: 'caption' }, 'Last 24 hours. Hover a bar for its time.');
    const uptime = status?.bars ? el('section', {}, el('h3', {}, 'Uptime'),
      el('dl', { class: 'tiles' }, el('div', { class: 'tile' }, el('dt', {}, '24 hours'), el('dd', {}, percent(status.day))),
        el('div', { class: 'tile' }, el('dt', {}, 'Up to 30 days'), el('dd', {}, percent(status.month)))),
      Home.strip(status.bars, caption), caption) : null;
    const history = el('section', {}, el('h3', {}, 'History'), el('p', { class: 'caption' }, 'Loading'));
    content.replaceChildren(...[head, opens, controls(name, card.dataset.container, opened), uptime, history].filter(Boolean));
    if (!drawer.open) drawer.showModal();
    try {
      const events = (await (await fetch('/widgets/activity')).json()).filter(e => e.name === name);
      history.lastChild.replaceWith(events.length ? el('ul', { class: 'events' }, ...events.slice(0, 10).map(e => eventRow(e, false)))
        : el('p', { class: 'caption' }, 'No outages recorded.'));
    } catch { history.lastChild.textContent = 'History unavailable.'; }
  };

  drawer.addEventListener('close', () => { current++; clearTimeout(follow); content.replaceChildren(); });
  drawer.addEventListener('click', event => { if (event.target === drawer) drawer.close(); });
  for (const button of document.querySelectorAll('.more')) button.addEventListener('click', () => Home.details(button.dataset.for));
})();
