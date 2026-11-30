// Core: helpers, theme, clock, status checks and the widget loader.
// The other scripts register renderers on window.Home. No dependencies.
const Home = window.Home = { render: {}, themes: ['auto', 'aurora', 'synthwave', 'terminal', 'paper'] };
const root = document.documentElement;
const light = matchMedia('(prefers-color-scheme: light)');

// Storage can be unavailable (private windows); the page still works without it.
const store = Home.store = {
  get(key) { try { return localStorage.getItem(key); } catch { return null; } },
  set(key, value) { try { value === null ? localStorage.removeItem(key) : localStorage.setItem(key, value); } catch {} },
};

function build(node, attrs, children) {
  for (const [name, value] of Object.entries(attrs)) if (value !== undefined) node.setAttribute(name, value);
  node.append(...children.filter(c => c !== null && c !== false && c !== undefined));
  return node;
}
const el = Home.el = (tag, attrs = {}, ...children) => build(document.createElement(tag), attrs, children);
Home.svg = (tag, attrs = {}, ...children) => build(document.createElementNS('http://www.w3.org/2000/svg', tag), attrs, children);

Home.hours = seconds => {
  const m = Math.floor(seconds / 60);
  if (m < 60) return `${m}m`;
  return m >= 6000 ? `${Math.floor(m / 60).toLocaleString()}h` : `${Math.floor(m / 60)}h ${m % 60}m`;
};
Home.bytes = n => {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return `${i ? n.toFixed(1) : Math.round(n)} ${units[i]}`;
};
// How long something lasted: seconds matter for a short outage.
Home.span = seconds => seconds < 60 ? `${Math.max(0, Math.round(seconds))}s` : Home.hours(seconds);
// A small stable number from a string, for procedural looks.
Home.hash = text => [...text].reduce((h, c) => Math.imul(h ^ c.codePointAt(0), 16777619) >>> 0, 2166136261);
Home.emit = (name, detail) => document.dispatchEvent(new CustomEvent(`home:${name}`, { detail }));
Home.on = (name, fn) => document.addEventListener(`home:${name}`, event => fn(event.detail));

// ---------- Theme ----------
Home.theme = () => store.get('theme') || 'auto';
Home.setTheme = choice => {
  store.set('theme', choice);
  root.dataset.theme = choice === 'auto' ? (light.matches ? 'paper' : 'aurora') : choice;
  document.querySelector('meta[name="theme-color"]').content = getComputedStyle(root).getPropertyValue('--bg').trim();
  for (const radio of document.querySelectorAll('input[name="theme"]')) radio.checked = radio.value === choice;
};
for (const radio of document.querySelectorAll('input[name="theme"]')) radio.addEventListener('change', () => Home.setTheme(radio.value));
light.addEventListener('change', () => Home.setTheme(Home.theme()));
Home.setTheme(Home.theme());

// ---------- Clock ----------
const clock = document.querySelector('.clock');
if (clock) {
  const greeting = document.getElementById('greeting');
  const tick = () => {
    const now = new Date(), hour = now.getHours();
    greeting.textContent = hour < 5 ? 'Up late' : hour < 12 ? 'Good morning' : hour < 18 ? 'Good afternoon' : 'Good evening';
    clock.querySelector('time').textContent = now.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    clock.querySelector('span').textContent = now.toLocaleDateString([], { weekday: 'long', day: 'numeric', month: 'long' });
  };
  tick();
  setInterval(tick, 1000);
}

for (const card of document.querySelectorAll('a.card')) {
  card.addEventListener('pointermove', event => {
    const box = card.getBoundingClientRect();
    card.style.setProperty('--x', `${event.clientX - box.left}px`);
    card.style.setProperty('--y', `${event.clientY - box.top}px`);
  });
}

// Disable the button while Docker works, since stopping can take a while.
for (const form of document.querySelectorAll('form[data-busy]')) {
  form.addEventListener('submit', event => {
    if (form.dataset.confirm && !confirm(form.dataset.confirm)) return event.preventDefault();
    const button = form.querySelector('button');
    button.disabled = true;
    button.lastChild.textContent = form.dataset.busy;
  });
}

// ---------- Up or down ----------
async function checkStatus() {
  if (document.hidden) return;
  try {
    const res = await fetch('/status', { signal: AbortSignal.timeout(15000) });
    if (!res.ok) return;
    const list = await res.json();
    for (const s of list) {
      const card = document.querySelector(`.card[data-name="${CSS.escape(s.name)}"]`);
      if (!card) continue;
      card.dataset.up = s.up;
      card.querySelector('.ping').textContent = s.up ? `${s.ms} ms` : `down ${Home.span(Date.now() / 1000 - s.since)}`;
      card.querySelector('.strip')?.remove();
      card.append(Home.strip(s.bars));
    }
    const up = list.filter(s => s.up).length;
    const summary = document.getElementById('summary');
    summary.textContent = up === list.length ? `all ${up} online` : `${up} of ${list.length} online`;
    summary.closest('.net').classList.toggle('trouble', up < list.length);
    Home.status = list;
    Home.emit('status', list);
  } catch { /* the next round tries again */ }
}

// ---------- Widgets ----------
// A widget that is switched off stops fetching. The choice stays in this browser.
function widget(box) {
  const id = box.dataset.widget, check = box.querySelector('.switch'), body = box.querySelector('.body');
  const key = 'widget-off:' + id, memory = {};
  let timer, running = false, last = '';

  const note = (text, ...extra) => body.replaceChildren(el('div', { class: 'note' }, el('span', {}, text), ...extra));
  const paused = () => note('Paused. Nothing is being fetched.');

  async function load() {
    clearTimeout(timer);
    if (!check.checked || running) return;
    if (!document.hidden) {
      running = true;
      try {
        const res = await fetch('/widgets/' + id, { signal: AbortSignal.timeout(25000) });
        if (!res.ok) throw new Error(res.status);
        const text = await res.text();
        // Redraw only on change, so hovering and animations are not interrupted.
        if (check.checked && text !== last) {
          last = text;
          const data = JSON.parse(text);
          Home.render[box.dataset.kind](body, data, memory);
          Home.emit(box.dataset.kind, data);
        }
      } catch (error) {
        console.warn(id, error);
        if (check.checked) {
          last = '';
          const retry = el('button', { type: 'button', class: 'btn' }, 'Retry');
          retry.addEventListener('click', load);
          note('Unavailable. Check the server log.', retry);
        }
      }
      running = false;
    }
    clearTimeout(timer);
    if (check.checked) timer = setTimeout(load, box.dataset.every * 1000);
  }

  check.checked = !store.get(key);
  check.addEventListener('change', () => {
    store.set(key, check.checked ? null : '1');
    last = '';
    for (const k of Object.keys(memory)) delete memory[k];
    if (check.checked) {
      body.replaceChildren(el('div', { class: 'skeleton' }));
      load();
    } else {
      clearTimeout(timer);
      paused();
      Home.emit(box.dataset.kind, null);
    }
  });
  document.addEventListener('visibilitychange', () => { if (!document.hidden) load(); });
  check.checked ? load() : paused();
}

// Plain numbers, with an optional split bar.
Home.render.stats = (body, stats) => {
  const { el } = Home;
  const tiles = stats.filter(s => !s.parts);
  body.replaceChildren(
    el('dl', { class: 'tiles' }, ...tiles.map(s => el('div', { class: 'tile' }, el('dt', {}, s.label), el('dd', {}, s.value)))),
    ...stats.filter(s => s.parts).map(s => {
      const total = s.parts.reduce((sum, p) => sum + p.n, 0) || 1;
      const bar = el('div', { class: 'split', role: 'img', 'aria-label': s.parts.map(p => `${p.label} ${p.text}`).join(', ') });
      s.parts.forEach((p, i) => {
        if (!p.n) return;
        const mark = el('i', { class: `s${i + 1}`, title: `${p.label}: ${p.text}, ${Math.round(p.n / total * 100)}%` });
        mark.style.flex = p.n / total;
        bar.append(mark);
      });
      return el('div', {}, el('p', { class: 'caption' }, s.label), bar,
        el('ul', { class: 'legend' }, ...s.parts.map((p, i) => el('li', {}, el('i', { class: `s${i + 1}` }), `${p.label} ${p.text}`))));
    }));
};

// Deferred scripts have all run by now, so every renderer is registered.
document.addEventListener('DOMContentLoaded', () => {
  document.querySelectorAll('[data-widget]').forEach(widget);
  if (document.getElementById('summary')) {
    checkStatus();
    setInterval(checkStatus, 30000);
    document.addEventListener('visibilitychange', checkStatus);
  }
});
