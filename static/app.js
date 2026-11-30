// Theme picker, clock, card spotlight and widgets. No dependencies.
const root = document.documentElement;
const light = matchMedia('(prefers-color-scheme: light)');

// Storage can be unavailable (private windows); the page still works without it.
const store = {
  get(key) { try { return localStorage.getItem(key); } catch { return null; } },
  set(key, value) { try { value === null ? localStorage.removeItem(key) : localStorage.setItem(key, value); } catch {} },
};

function applyTheme(choice) {
  root.dataset.theme = choice === 'auto' ? (light.matches ? 'paper' : 'aurora') : choice;
  document.querySelector('meta[name="theme-color"]').content = getComputedStyle(root).getPropertyValue('--bg').trim();
}
const chosen = () => store.get('theme') || 'auto';
for (const radio of document.querySelectorAll('input[name="theme"]')) {
  radio.checked = radio.value === chosen();
  radio.addEventListener('change', () => { store.set('theme', radio.value); applyTheme(radio.value); });
}
light.addEventListener('change', () => applyTheme(chosen()));
applyTheme(chosen());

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

// ---------- Widgets ----------
function el(tag, attrs = {}, ...children) {
  const svg = ['svg', 'circle', 'path', 'line'].includes(tag);
  const node = svg ? document.createElementNS('http://www.w3.org/2000/svg', tag) : document.createElement(tag);
  for (const [name, value] of Object.entries(attrs)) node.setAttribute(name, value);
  node.append(...children);
  return node;
}

const RING = 2 * Math.PI * 42;

// Rings are kept between refreshes so the fill animates from its last value.
function ring(stat, cache) {
  let r = cache.get(stat.label);
  if (!r) {
    const fill = el('circle', { class: 'fill', cx: 50, cy: 50, r: 42, 'stroke-dasharray': RING, 'stroke-dashoffset': RING });
    const number = document.createTextNode('');
    const caption = el('p', { class: 'caption' });
    const node = el('div', { class: 'meter', role: 'img' },
      el('div', { class: 'ring' },
        el('svg', { viewBox: '0 0 100 100', 'aria-hidden': 'true' }, el('circle', { class: 'track', cx: 50, cy: 50, r: 42 }), fill),
        el('strong', {}, number, el('small', {}, stat.label))),
      caption);
    r = { node, fill, number, caption };
    cache.set(stat.label, r);
  }
  const percent = Math.min(100, Math.max(0, stat.percent));
  const level = percent >= 90 ? 'critical' : percent >= 75 ? 'high' : 'ok';
  r.node.dataset.level = level;
  r.number.textContent = `${Math.round(percent)}%`;
  // The word carries the warning too, so it does not rest on colour.
  r.caption.textContent = (level === 'ok' ? '' : `▲ ${level === 'high' ? 'High' : 'Critical'} · `) + (stat.value.endsWith('%') ? 'in use now' : stat.value);
  r.node.setAttribute('aria-label', `${stat.label} ${Math.round(percent)}%, ${r.caption.textContent}`);
  requestAnimationFrame(() => r.fill.setAttribute('stroke-dashoffset', RING * (1 - percent / 100)));
  return r.node;
}

// CPU history since the page opened, newest at the right.
function spark(history) {
  const width = 240, height = 48;
  if (history.length < 2) return el('div', { class: 'spark' }, el('p', { class: 'caption' }, 'CPU history: collecting'), el('svg', { 'aria-hidden': 'true' }));
  const x = i => i * width / (history.length - 1);
  const y = v => height - 1 - v / 100 * (height - 2);
  const points = history.map((v, i) => `${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(' L');
  const cross = el('line', { class: 'cross', y1: 0, y2: height, visibility: 'hidden' });
  const title = `CPU, last ${history.length * 5 < 60 ? `${history.length * 5}s` : `${Math.round(history.length / 12)} min`}`;
  const caption = el('p', { class: 'caption' }, title);
  const chart = el('svg', { viewBox: `0 0 ${width} ${height}`, preserveAspectRatio: 'none', role: 'img', 'aria-label': `${title}. Now ${Math.round(history.at(-1))}%` },
    el('path', { class: 'area', d: `M0,${height} L${points} L${width},${height} Z` }),
    el('path', { class: 'line', d: `M${points}` }), cross);
  chart.addEventListener('pointermove', event => {
    const box = chart.getBoundingClientRect();
    const at = (event.clientX - box.left) / box.width * width;
    const i = Math.min(history.length - 1, Math.max(0, Math.round(at / width * (history.length - 1))));
    cross.setAttribute('x1', x(i));
    cross.setAttribute('x2', x(i));
    cross.setAttribute('visibility', 'visible');
    const ago = (history.length - 1 - i) * 5;
    caption.textContent = `CPU ${Math.round(history[i])}%, ${ago ? `about ${ago}s ago` : 'now'}`;
  });
  chart.addEventListener('pointerleave', () => { cross.setAttribute('visibility', 'hidden'); caption.textContent = title; });
  return el('div', { class: 'spark' }, caption, chart);
}

function bars(stat) {
  const max = Math.max(...stat.bars.map(b => b.n), 1);
  const caption = el('p', { class: 'caption' }, `${stat.label} · ${stat.value}`);
  const rest = caption.textContent;
  const columns = stat.bars.map(b => {
    const mark = el('i');
    mark.style.height = `${b.n / max * 100}%`;
    const button = el('button', { type: 'button', 'aria-label': `${b.label}: ${b.text}` }, mark);
    for (const on of ['pointerenter', 'focus']) button.addEventListener(on, () => { caption.textContent = `${b.label} · ${b.text}`; });
    for (const off of ['pointerleave', 'blur']) button.addEventListener(off, () => { caption.textContent = rest; });
    return button;
  });
  return el('div', {}, caption, el('div', { class: 'bars' }, ...columns),
    el('div', { class: 'axis', 'aria-hidden': 'true' }, ...stat.bars.map(b => el('span', {}, b.label))));
}

function split(stat) {
  const total = stat.parts.reduce((sum, p) => sum + p.n, 0) || 1;
  const segments = stat.parts.map((p, i) => {
    const mark = el('i', { class: `s${i + 1}`, title: `${p.label}: ${p.text}, ${Math.round(p.n / total * 100)}%` });
    mark.style.flex = p.n / total;
    return mark;
  }).filter((_, i) => stat.parts[i].n > 0);
  return el('div', {}, el('p', { class: 'caption' }, stat.label),
    el('div', { class: 'split', role: 'img', 'aria-label': stat.parts.map(p => `${p.label} ${p.text}`).join(', ') }, ...segments),
    el('ul', { class: 'legend' }, ...stat.parts.map((p, i) => el('li', {}, el('i', { class: `s${i + 1}` }), `${p.label} ${p.text}`))));
}

function render(body, stats, cache, history) {
  const meters = stats.filter(s => s.percent !== undefined);
  const plain = stats.filter(s => s.percent === undefined && !s.bars && !s.parts);
  const parts = [];
  if (meters.length) {
    parts.push(el('div', { class: 'rings' }, ...meters.map(s => ring(s, cache))));
    const cpu = meters.find(s => s.label === 'CPU');
    if (cpu) {
      history.push(cpu.percent);
      if (history.length > 60) history.shift();
      parts.push(spark(history));
    }
  }
  if (plain.length) {
    parts.push(el('dl', { class: 'tiles' }, ...plain.map(s => el('div', { class: 'tile' }, el('dt', {}, s.label), el('dd', {}, s.value)))));
  }
  for (const s of stats) {
    if (s.bars) parts.push(bars(s));
    if (s.parts) parts.push(split(s));
  }
  body.replaceChildren(...parts);
}

// A widget that is switched off stops fetching. The choice stays in this browser.
for (const box of document.querySelectorAll('[data-widget]')) {
  const id = box.dataset.widget, check = box.querySelector('input'), body = box.querySelector('.body');
  const key = 'widget-off:' + id, cache = new Map(), history = [];
  let timer, running = false;

  const note = (text, ...extra) => body.replaceChildren(el('div', { class: 'note' }, el('span', {}, text), ...extra));

  async function load() {
    clearTimeout(timer);
    if (!check.checked || running) return;
    if (!document.hidden) {
      running = true;
      try {
        const res = await fetch('/widgets/' + id, { signal: AbortSignal.timeout(20000) });
        if (!res.ok) throw new Error(res.status);
        const stats = await res.json();
        if (check.checked) render(body, stats, cache, history);
      } catch {
        if (check.checked) {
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
    if (check.checked) {
      body.replaceChildren(el('div', { class: 'skeleton' }));
      load();
    } else {
      clearTimeout(timer);
      history.length = 0;
      note('Paused. Nothing is being fetched.');
    }
  });
  document.addEventListener('visibilitychange', () => { if (!document.hidden) load(); });
  check.checked ? load() : note('Paused. Nothing is being fetched.');
}
