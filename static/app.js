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
// A change ripples out from the swatch you pressed, where the browser can do that.
Home.setTheme = (choice, origin) => {
  const apply = () => {
    store.set('theme', choice);
    root.dataset.theme = choice === 'auto' ? (light.matches ? 'paper' : 'aurora') : choice;
    document.querySelector('meta[name="theme-color"]').content = getComputedStyle(root).getPropertyValue('--bg').trim();
    for (const radio of document.querySelectorAll('input[name="theme"]')) radio.checked = radio.value === choice;
  };
  if (!origin || !document.startViewTransition || matchMedia('(prefers-reduced-motion: reduce)').matches) return apply();
  const { x, y } = origin, reach = Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y));
  document.startViewTransition(apply).ready.then(() => root.animate(
    { clipPath: [`circle(0px at ${x}px ${y}px)`, `circle(${reach}px at ${x}px ${y}px)`] },
    { duration: 800, easing: 'cubic-bezier(.2, .8, .2, 1)', pseudoElement: '::view-transition-new(root)' })).catch(() => {});
};
for (const radio of document.querySelectorAll('input[name="theme"]')) {
  radio.addEventListener('change', () => {
    const box = radio.parentElement.getBoundingClientRect();
    Home.setTheme(radio.value, { x: box.left + box.width / 2, y: box.top + box.height / 2 });
  });
}
light.addEventListener('change', () => Home.setTheme(Home.theme()));
Home.setTheme(Home.theme());

// ---------- Greeting and the day in one sentence ----------
const greeting = document.getElementById('greeting'), clockLine = document.getElementById('clockline'), story = document.getElementById('story');
if (greeting) {
  const tick = () => {
    const now = new Date(), hour = now.getHours();
    const [lead, word] = hour < 5 ? ['Up', 'late'] : hour < 12 ? ['Good', 'morning'] : hour < 18 ? ['Good', 'afternoon'] : ['Good', 'evening'];
    if (greeting.dataset.at !== word) { greeting.dataset.at = word; greeting.replaceChildren(`${lead} `, el('em', {}, word)); }
    clockLine.textContent = `${now.toLocaleDateString([], { weekday: 'long', day: 'numeric', month: 'long' })} · ${now.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`;
  };
  tick();
  setInterval(tick, 15000);
}

// What matters right now, in plain words. Rebuilt only when the words change.
const facts = {};
let told = '';
function tell() {
  if (!story) return;
  const bold = text => el('b', {}, text);
  const out = [], key = [];
  const list = facts.status;
  if (list?.length) {
    const bad = list.filter(s => !s.up);
    const mood = facts.cpu === undefined ? '' : facts.cpu < 15 ? 'idling' : facts.cpu < 50 ? 'running comfortably' : facts.cpu < 80 ? 'busy' : 'working hard';
    if (!bad.length) { out.push(`All ${list.length} services are up${mood ? ` and the server is ${mood}` : ''}. `); key.push('ok', list.length, mood); }
    else if (bad.length === 1) {
      const since = Home.span(Date.now() / 1000 - bad[0].since);
      out.push(bold(bad[0].name), ` has been down for ${since}. The other ${list.length - 1} ${list.length === 2 ? 'is' : 'are'} fine. `);
      key.push('down', bad[0].name, since);
    } else {
      // "A and B are down", then "A, B and 2 more are down".
      out.push(bold(bad[0].name), bad.length === 2 ? ' and ' : ', ', bold(bad[1].name), bad.length > 2 ? ` and ${bad.length - 2} more` : '', ' are down. ');
      key.push('downs', bad.map(s => s.name));
    }
  } else { out.push('Checking on your services. '); key.push('wait'); }
  const book = facts.book;
  if (book) {
    // Drop the subtitle: "Morning Star: [Dramatized Adaptation]" is just "Morning Star".
    const short = book.title.split(/[:\[(]/)[0].trim() || book.title;
    const title = short.length > 36 ? `${short.slice(0, 35)}…` : short;
    out.push(`You are ${Math.round(book.progress * 100)}% through `, bold(title), '.');
    key.push(book.title, Math.round(book.progress * 100));
  }
  const next = JSON.stringify(key);
  if (next === told) return;
  told = next;
  story.replaceChildren(...out);
}
Home.on('status', list => { facts.status = list; tell(); });
Home.on('server', v => { facts.cpu = v ? v.cpu : undefined; tell(); });
Home.on('listening', data => {
  facts.book = data?.books.filter(b => b.played && !b.finished && b.progress > 0).sort((a, b) => b.played - a.played)[0];
  tell();
});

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
      // The ring around the logo is the last 24 hours of uptime.
      card.style.setProperty('--up', `${s.day < 0 ? 100 : s.day}%`);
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
