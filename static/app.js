// Shared helpers for every page. The other scripts build on window.Home.
// No dependencies.
const Home = window.Home = { status: [] };

// Storage can be unavailable (private windows); the page still works without it.
Home.store = {
  get(key) { try { return localStorage.getItem(key); } catch { return null; } },
  set(key, value) { try { value === null ? localStorage.removeItem(key) : localStorage.setItem(key, value); } catch {} },
};

{
  const build = (node, attrs, children) => {
    for (const [name, value] of Object.entries(attrs)) if (value !== undefined) node.setAttribute(name, value);
    node.append(...children.filter(c => c !== null && c !== false && c !== undefined));
    return node;
  };
  Home.el = (tag, attrs = {}, ...children) => build(document.createElement(tag), attrs, children);
  Home.svg = (tag, attrs = {}, ...children) => build(document.createElementNS('http://www.w3.org/2000/svg', tag), attrs, children);
}
Home.icon = name => Home.svg('svg', { class: 'icon', 'aria-hidden': 'true' }, Home.svg('use', { href: `#i-${name}` }));

Home.hours = seconds => {
  const m = Math.floor(seconds / 60);
  if (m < 60) return `${m}m`;
  return m >= 6000 ? `${Math.floor(m / 60).toLocaleString()}h` : `${Math.floor(m / 60)}h ${m % 60}m`;
};
// How long something has lasted, in words.
Home.span = seconds => {
  const say = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;
  if (seconds < 60) return 'under a minute';
  if (seconds < 3600) return say(Math.floor(seconds / 60), 'minute');
  if (seconds < 172800) return say(Math.floor(seconds / 3600), 'hour');
  return say(Math.floor(seconds / 86400), 'day');
};
Home.bytes = n => {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return `${i > 2 && n < 100 ? Math.round(n * 10) / 10 : Math.round(n)} ${units[i]}`;
};
Home.plural = (n, word) => `${n.toLocaleString()} ${word}${n === 1 ? '' : 's'}`;
Home.percent = n => `${Math.round(n)}%`;
Home.bar = percent => {
  const bar = Home.el('span', { class: 'bar' }, Home.el('i'));
  bar.firstChild.style.width = `${Math.min(100, Math.max(0, percent))}%`;
  return bar;
};
// A book cover, or its first letter when there is none.
Home.cover = (book, cls = '') => {
  const image = Home.el('img', { class: cls, src: `/covers/${encodeURIComponent(book.id)}`, alt: '' });
  image.addEventListener('error', () => image.replaceWith(Home.el('span', { class: `${cls} blank` }, book.title.slice(0, 1))));
  return image;
};

// Tints a node with the colour of a picture, weighting vivid pixels, so a page
// can take its mood from a cover or poster. Pictures are only read once.
{
  const seen = new Map();
  Home.tint = (src, node, property) => {
    if (seen.has(src)) return node.style.setProperty(property, seen.get(src));
    const image = new Image();
    image.addEventListener('load', () => {
      const canvas = Home.el('canvas', { width: 16, height: 16 }), pen = canvas.getContext('2d', { willReadFrequently: true });
      pen.drawImage(image, 0, 0, 16, 16);
      const data = pen.getImageData(0, 0, 16, 16).data;
      let r = 0, g = 0, b = 0, total = 0;
      for (let i = 0; i < data.length; i += 4) {
        const weight = (Math.max(data[i], data[i + 1], data[i + 2]) - Math.min(data[i], data[i + 1], data[i + 2])) ** 2 + 40;
        r += data[i] * weight; g += data[i + 1] * weight; b += data[i + 2] * weight; total += weight;
      }
      const colour = `rgb(${Math.round(r / total)} ${Math.round(g / total)} ${Math.round(b / total)})`;
      seen.set(src, colour);
      node.style.setProperty(property, colour);
    });
    image.src = src;
  };
}

// Fetches now and then every so many seconds, but only while the page is seen.
// draw is called when the answer changes, failed with whether the server itself
// answered (with an error). Returns a stop function.
Home.poll = (path, every, draw, failed, answered) => {
  let timer, last = '', stopped = false, busy = false, due = 0;
  async function go() {
    clearTimeout(timer);
    if (stopped || busy || document.hidden) return;
    busy = true;
    let wait = every; // a failure is tried again sooner
    try {
      const res = await fetch(path, { signal: AbortSignal.timeout(25000) });
      if (!res.ok) throw new Error(res.status);
      const text = await res.text();
      answered?.();
      if (!stopped && text !== last) { last = text; draw(JSON.parse(text)); }
    } catch (error) {
      console.warn(path, error);
      if (!stopped) { last = ''; wait = Math.min(every, 10); failed?.(Number(error.message) > 0); }
    }
    busy = false;
    due = Date.now() + wait * 1000;
    clearTimeout(timer);
    if (!stopped) timer = setTimeout(go, wait * 1000);
  }
  const seen = () => { if (!document.hidden && Date.now() >= due) go(); else if (!document.hidden && !stopped) { clearTimeout(timer); timer = setTimeout(go, due - Date.now()); } };
  document.addEventListener('visibilitychange', seen);
  go();
  return () => { stopped = true; clearTimeout(timer); document.removeEventListener('visibilitychange', seen); };
};

// Disable the button while Docker works, since stopping can take a while.
for (const form of document.querySelectorAll('form[data-busy]')) {
  form.addEventListener('submit', event => {
    if (form.dataset.confirm && !confirm(form.dataset.confirm)) return event.preventDefault();
    const button = form.querySelector('button');
    button.disabled = true;
    button.textContent = form.dataset.busy;
  });
}
