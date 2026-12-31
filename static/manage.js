// The details panel of one app: links, restart, logs, uptime and history.
(() => {
  const { el } = Home;
  const ago = at => {
    const s = Math.max(0, Date.now() / 1000 - at);
    return s < 90 ? 'just now' : s < 5400 ? `${Math.round(s / 60)}m ago` : s < 172800 ? `${Math.round(s / 3600)}h ago` : `${Math.round(s / 86400)}d ago`;
  };
  const web = url => /^https?:\/\//i.test(url || '') ? url : null;

  // One bar per half hour, oldest first. Gaps are times nothing was checked.
  const strip = (bars, caption) => {
    const row = el('div', { class: 'strip', role: 'img', 'aria-label': 'Availability over the last 24 hours' });
    bars.forEach((v, i) => {
      const mark = el('i', { class: v < 0 ? 'unseen' : v === 1 ? 'ok' : v === 0 ? 'bad' : 'part' });
      if (caption) mark.addEventListener('pointerenter', () => {
        const at = new Date(Date.now() - (bars.length - 1 - i) * 1800000);
        caption.textContent = `${at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}: ${v < 0 ? 'not checked' : `${Math.round(v * 100)}% up`}`;
      });
      row.append(mark);
    });
    return row;
  };

  const eventRow = event => el('li', {}, el('span', {}, event.up ? `Back after ${Home.span(event.after)}` : 'Went down'),
    el('time', { datetime: new Date(event.at * 1000).toISOString(), title: new Date(event.at * 1000).toLocaleString() }, ago(event.at)));

  // ---------- Details panel ----------
  const drawer = document.getElementById('drawer');
  if (!drawer) return;
  const content = drawer.querySelector('.content');
  let follow, current = 0, redraw = null;
  Home.onStatus = () => redraw?.();

  // With restart set, the container is restarted as soon as this device may.
  // Pairing, and the passkey when the server wants one, are handled by devices.js.
  function controls(name, container, opened, restart) {
    const section = el('section', {}, el('h3', {}, `Container ${container}`));
    const say = text => section.append(el('p', { class: 'caption' }, text));
    if (!container) return null;
    if (drawer.dataset.docker !== 'true') {
      say('Set docker.read in the config, and start the Docker proxies, to see this container here.');
      return section;
    }
    if (drawer.dataset.control !== 'true') {
      say('Set docker.control in the config to start, stop and read logs from here.');
      return section;
    }
    const area = el('div', { class: 'control' });
    section.append(area);
    const live = () => opened === current && drawer.open;
    const base = `/api/containers/${encodeURIComponent(container)}`;

    // Not paired yet: one button, and the action carries on once it is done.
    const needPairing = () => {
      clearTimeout(follow);
      const go = el('button', { type: 'button', class: 'btn solid' }, 'Pair this device');
      go.addEventListener('click', async () => { if (await Devices.pair()) show(); });
      area.replaceChildren(el('p', { class: 'caption' }, restart ? `Pair this device to restart ${name}. You do it once, and it stays paired.` : 'Pair this device to start, stop and read logs from here. You do it once, and it stays paired.'), go);
    };
    const refused = text => area.replaceChildren(el('p', { class: 'problem', role: 'alert' }, text));

    async function show() {
      const state = el('p'), buttons = el('div', { class: 'actions' }), note = el('p', { class: 'problem', role: 'alert' });
      const log = el('pre', { tabindex: 0, 'aria-label': `Last log lines of ${container}` }, 'Loading logs');

      // A plain read never opens a dialog: a refusal says what is missing.
      async function info() {
        const res = await fetch(base, { cache: 'no-store' }).catch(() => null);
        if (!res) throw new Error('No answer from the dashboard.');
        if (res.status === 401) { needPairing(); return false; }
        if (!res.ok) { refused(await Devices.reason(res)); return false; }
        const data = await res.json();
        state.textContent = data.status;
        const actions = data.state === 'running' ? ['restart', 'stop'] : data.state === 'missing' ? [] : ['start'];
        buttons.replaceChildren(...actions.map(action => {
          const button = el('button', { type: 'button', class: 'btn' }, action[0].toUpperCase() + action.slice(1));
          button.addEventListener('click', () => {
            if (action === 'start' || confirm(`${action[0].toUpperCase() + action.slice(1)} ${name}?`)) act(action);
          });
          return button;
        }));
        return true;
      }

      async function logs() {
        clearTimeout(follow);
        if (!live()) return;
        if (!document.hidden) {
          try {
            const res = await fetch(`${base}/logs`, { cache: 'no-store' });
            const text = res.ok ? await res.text() : 'Logs unavailable.';
            // Follow the newest line unless you have scrolled up to read.
            const atEnd = log.scrollHeight - log.scrollTop - log.clientHeight < 30 || log.textContent === 'Loading logs';
            log.textContent = text || 'No output yet.';
            if (atEnd) log.scrollTop = log.scrollHeight;
          } catch { log.textContent = 'Logs unavailable.'; }
        }
        if (live()) follow = setTimeout(logs, 3000);
      }

      async function act(action) {
        for (const b of buttons.children) b.disabled = true;
        note.textContent = '';
        state.textContent = `${action === 'stop' ? 'Stopping' : `${action[0].toUpperCase() + action.slice(1)}ing`}`;
        try {
          const res = await Devices.call('POST', `${base}/${action}`);
          if (res && !res.ok) note.textContent = await Devices.reason(res);
          else if (res && action !== 'stop') Home.started(name);
          await info();
          logs();
        } catch { note.textContent = 'No answer from the dashboard. Check again in a moment.'; }
        for (const b of buttons.children) b.disabled = false;
      }

      area.replaceChildren(el('p', { class: 'caption' }, 'Checking'));
      try {
        if (!await info() || !live()) return;
        area.replaceChildren(state, buttons, note, log);
        if (restart) { restart = false; await act('restart'); } else logs();
      } catch (error) {
        refused(error.message || 'Cannot reach the dashboard.');
      }
    }

    // Known not to be paired: say so without asking the server first.
    Devices.refreshMe().then(me => { if (live()) me.paired ? show() : needPairing(); });
    return section;
  }

  Home.details = async (name, restart = false) => {
    const card = document.querySelector(`.app[data-name="${CSS.escape(name)}"]`);
    if (!card) return;
    const opened = ++current;
    clearTimeout(follow);
    const status = Home.status?.find(s => s.name === name);
    const logo = card.querySelector('.logo').cloneNode(true);
    const close = el('button', { type: 'button', class: 'close', 'aria-label': 'Close' }, Home.icon('close'));
    close.addEventListener('click', () => drawer.close());
    const state = el('p', { class: 'note' });
    redraw = () => {
      const s = Home.status?.find(x => x.name === name), lasted = s ? Home.span(Date.now() / 1000 - s.since) : '';
      state.textContent = !s ? 'Not checked yet' : s.up ? `Up for ${lasted}, answers in ${s.ms} ms` : `Down for ${lasted}`;
    };
    redraw();
    const link = { down: 'The public link is down.', unseen: 'The public link has never answered from this server.' }[status?.public];
    const dead = card.classList.contains('down');
    const head = el('header', {}, logo, el('div', {}, el('h2', {}, name), state, dead && el('p', {}, 'It is down, so its page would not load. Start it below, or open a link anyway.'), link && el('p', {}, link)), close);
    const opens = el('div', { class: 'actions' }, ...['local', 'public'].map(kind => web(card.dataset[kind])
      ? el('a', { class: 'btn', href: card.dataset[kind] }, `Open ${kind} link`) : null));
    // A tile that was added from a setup note can be taken off again. Ones from the config file stay.
    const added = card.dataset.added === 'true' ? el('button', { type: 'button', class: 'btn' }, 'Remove from page') : null;
    added?.addEventListener('click', async () => {
      added.disabled = true;
      const res = await Devices.call('POST', `/api/setup/remove?container=${encodeURIComponent(card.dataset.container)}`);
      if (res?.ok) { location.reload(); return; }
      added.disabled = false;
      if (res) Devices.toast(await Devices.reason(res, 'Could not remove that.'), 'bad');
    });
    if (added) opens.append(added);
    const percent = v => v < 0 ? 'unknown' : `${v >= 99.95 ? 100 : v.toFixed(1)}%`;
    const caption = el('p', { class: 'caption' }, 'The last 24 hours, half an hour a bar.');
    const uptime = status?.bars ? el('section', {}, el('h3', {}, 'Uptime'),
      el('p', {}, `${percent(status.day)} over 24 hours, ${percent(status.month)} over 30 days`), strip(status.bars, caption), caption) : null;
    const history = el('section', {}, el('h3', {}, 'History'), el('p', { class: 'caption' }, 'Loading'));
    content.replaceChildren(...[head, opens, controls(name, card.dataset.container, opened, restart), uptime, history].filter(Boolean));
    if (!drawer.open) drawer.showModal();
    // A finger has no use for a focus ring on the close button.
    if (matchMedia('(hover: none)').matches) document.activeElement?.blur?.();
    try {
      const events = (await (await fetch('/widgets/activity')).json()).filter(e => e.name === name);
      history.lastChild.replaceWith(events.length ? el('ul', { class: 'events' }, ...events.slice(0, 10).map(e => eventRow(e)))
        : el('p', { class: 'caption' }, 'No outages recorded.'));
    } catch { history.lastChild.textContent = 'History unavailable.'; }
  };

  drawer.addEventListener('close', () => { current++; redraw = null; clearTimeout(follow); content.replaceChildren(); });

  // On a phone the panel is a bottom sheet: pull it down to close it.
  {
    let from = null, pulled = 0;
    const phone = () => matchMedia('(max-width: 40rem)').matches;
    drawer.addEventListener('touchstart', event => {
      if (!phone() || drawer.scrollTop > 0 || event.target.closest('pre, input, textarea, select')) { from = null; return; }
      from = event.touches[0].clientY; pulled = 0;
      drawer.style.transition = 'none';
    }, { passive: true });
    drawer.addEventListener('touchmove', event => {
      if (from === null) return;
      pulled = Math.max(0, event.touches[0].clientY - from);
      drawer.style.transform = pulled ? `translateY(${pulled}px)` : '';
    }, { passive: true });
    const release = () => {
      if (from === null) return;
      from = null;
      drawer.style.transition = 'transform .2s ease-out';
      if (pulled > 110) {
        drawer.style.transform = 'translateY(100%)';
        setTimeout(() => { drawer.close(); drawer.style.transform = drawer.style.transition = ''; }, 190);
      } else drawer.style.transform = '';
    };
    drawer.addEventListener('touchend', release);
    drawer.addEventListener('touchcancel', release);
  }
  drawer.addEventListener('click', event => { if (event.target === drawer) drawer.close(); });
})();
