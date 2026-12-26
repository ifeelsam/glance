// The background of every page: a colour, a gradient, pictures you upload (kept in
// this browser only), your Immich photos (fetched by the server) or an Unsplash
// photo. It is chosen in the Background sheet on the home page, remembered per
// browser, and drawn here on whichever page is open. Dim and blur keep text readable.
(() => {
  const { el, store, icon } = Home;
  const $ = id => document.getElementById(id);
  // Every page has the layer; only the home page has the sheet to change it.
  let backdrop = $('backdrop');
  if (!backdrop) {
    backdrop = el('div', { id: 'backdrop', 'aria-hidden': 'true', hidden: '' });
    document.body.prepend(backdrop);
  }
  const sheet = $('bg');
  // Where there is no sheet nothing is offered, so the server is simply asked.
  const hasImmich = !sheet || document.body.dataset.backdrop === 'true', hasUnsplash = !sheet || document.body.dataset.unsplash === 'true';

  const FALLBACK = { source: 'default', colour: '#2b5560', from: '#1e3c72', to: '#2a5298', angle: 135, dim: 40, blur: 0, album: '', shift: 0, topic: 'nature' };
  const read = () => { try { return { ...FALLBACK, ...JSON.parse(store.get('bg')) }; } catch { return { ...FALLBACK }; } };
  let cfg = read();
  const save = () => store.set('bg', JSON.stringify(cfg));
  const photo = () => cfg.source === 'upload' || cfg.source === 'immich' || cfg.source === 'unsplash';
  const day = Math.floor(Date.now() / 864e5);
  // The same picture all day, and another when you ask for one.
  const pick = list => list[(day + cfg.shift) % list.length];

  // ---------- Pictures you upload live in IndexedDB, never on the server ----------
  const database = () => new Promise((resolve, reject) => {
    const req = indexedDB.open('glance', 1);
    req.onupgradeneeded = () => req.result.createObjectStore('bg', { keyPath: 'id', autoIncrement: true });
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });
  const tx = async (mode, run) => {
    const db = await database();
    return new Promise((resolve, reject) => {
      const t = db.transaction('bg', mode), out = run(t.objectStore('bg'));
      t.oncomplete = () => { db.close(); resolve(out.result); };
      t.onerror = () => reject(t.error);
    });
  };
  const stored = () => tx('readonly', s => s.getAll()).catch(() => []);
  const keep = blob => tx('readwrite', s => s.add({ blob, at: Date.now() }));
  const drop = id => tx('readwrite', s => s.delete(id));

  // Big pictures slow a page down, so they are shrunk before they are kept.
  async function shrink(file) {
    const bitmap = await createImageBitmap(file);
    const k = Math.min(1, 2560 / Math.max(bitmap.width, bitmap.height));
    const canvas = el('canvas', { width: Math.round(bitmap.width * k), height: Math.round(bitmap.height * k) });
    canvas.getContext('2d').drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    return new Promise(resolve => canvas.toBlob(resolve, 'image/jpeg', .86));
  }

  // ---------- Putting it on the page ----------
  let layer = null, runs = 0, blobs = [], problem = () => {};
  const clear = () => { layer?.remove(); layer = null; for (const u of blobs) URL.revokeObjectURL(u); blobs = []; };

  function show(fill, image, first) {
    const next = el('div', { class: 'layer' }), old = layer;
    layer = next;
    const ready = instant => {
      if (instant) next.classList.add('now');
      backdrop.append(next);
      requestAnimationFrame(() => next.classList.add('on'));
      if (old) setTimeout(() => old.remove(), 1000);
    };
    if (image) {
      next.style.backgroundImage = `url("${image}")`;
      const probe = new Image(), began = performance.now();
      // A picture that was already cached shows at once, so moving between pages
      // does not make the background flash in each time.
      probe.onload = () => ready(!old && performance.now() - began < 250);
      probe.onerror = () => { layer = old; problem('That picture would not load.'); };
      probe.src = image;
    } else { next.style.background = fill; ready(first || !old); }
  }

  const listOf = async () => {
    const key = `bg-list:${cfg.album || 'favourites'}`;
    try { const kept = JSON.parse(sessionStorage.getItem(key)); if (Date.now() - kept.at < 6e5) return kept.ids; } catch { /* ask */ }
    const res = await fetch(`/bg/immich/list${cfg.album ? `?album=${encodeURIComponent(cfg.album)}` : ''}`).catch(() => null);
    if (!res?.ok) throw new Error('Immich did not answer. The server log has the reason.');
    const ids = await res.json();
    try { sessionStorage.setItem(key, JSON.stringify({ at: Date.now(), ids })); } catch { /* fine */ }
    return ids;
  };

  // Unsplash asks for the photographer's name, linked, wherever a photo is shown.
  const credit = el('p', { class: 'credit', hidden: '' });
  document.body.append(credit);
  const giveCredit = p => {
    credit.hidden = !p;
    if (p) credit.replaceChildren('Photo by ', el('a', { href: p.link, target: '_blank', rel: 'noopener' }, p.name), ' on ', el('a', { href: p.home, target: '_blank', rel: 'noopener' }, 'Unsplash'));
  };
  async function unsplash(another) {
    const res = await fetch(`/bg/unsplash?query=${encodeURIComponent(cfg.topic)}${another ? '&new=1' : ''}`).catch(() => null);
    if (!res?.ok) throw new Error((await res?.json().catch(() => null))?.message || 'Unsplash did not answer.');
    return res.json();
  }

  let applied = false, askAnother = false;
  async function apply() {
    const mine = ++runs, first = !applied;
    applied = true;
    backdrop.style.setProperty('--dim', photo() ? cfg.dim : 0);
    backdrop.style.setProperty('--blur', photo() ? cfg.blur : 0);
    problem('');
    if (cfg.source !== 'unsplash') giveCredit(null);
    const on = yes => { backdrop.hidden = !yes; document.body.classList.toggle('has-bg', yes); };
    try {
      if (cfg.source === 'solid') { on(true); show(cfg.colour, null, first); }
      else if (cfg.source === 'gradient') { on(true); show(`linear-gradient(${cfg.angle}deg, ${cfg.from}, ${cfg.to})`, null, first); }
      else if (cfg.source === 'upload') {
        const all = await stored();
        if (mine !== runs) return;
        if (!all.length) { clear(); on(false); return; }
        const chosen = pick(all);
        on(true);
        const url = URL.createObjectURL(chosen.blob);
        const spare = blobs; blobs = [url];
        show(null, url);
        setTimeout(() => spare.forEach(u => URL.revokeObjectURL(u)), 1500);
      } else if (cfg.source === 'immich' && hasImmich) {
        const ids = await listOf();
        if (mine !== runs) return;
        if (!ids.length) { clear(); on(false); problem('Nothing to show there yet.'); return; }
        on(true);
        show(null, `/bg/immich/${encodeURIComponent(pick(ids))}`);
      } else if (cfg.source === 'unsplash' && hasUnsplash) {
        const p = await unsplash(askAnother);
        askAnother = false;
        if (mine !== runs) return;
        on(true);
        show(null, p.url);
        giveCredit(p.credit === false ? null : p);
      } else { clear(); on(false); }
    } catch (error) { clear(); on(false); problem(error.message); }
  }

  // ---------- The sheet (home page only) ----------
  function buildSheet() {
  const GRADIENTS = [['Dusk', '#2b1055', '#7597de'], ['Aurora', '#0f2027', '#2c7a7b'], ['Ember', '#42275a', '#d4524a'], ['Forest', '#0f2d1f', '#5b8c5a'], ['Sand', '#c9b38f', '#f1e4c8'], ['Ink', '#0a0f1a', '#2a3550']];
  const SWATCHES = ['#17323a', '#2b5560', '#1d1b2e', '#3a2a1f', '#12261e', '#2a2f3a', '#cfdfde', '#efe6d8'];
  const status = el('p', { class: 'problem', role: 'alert' });
  problem = text => { status.textContent = text; };

  const source = el('select', { id: 'bg-source', 'aria-label': 'Source' },
    ...[['default', 'Default'], ['solid', 'Solid colour'], ['gradient', 'Colour gradient'], ['upload', 'Upload images'], hasImmich && ['immich', 'Immich photos'], hasUnsplash && ['unsplash', 'Unsplash']]
      .filter(Boolean).map(([value, text]) => el('option', { value }, text)));

  const slider = (label, key, max, unit) => {
    const input = el('input', { type: 'range', min: 0, max, step: 1, 'aria-label': label }), out = el('output', {}, '');
    const sync = () => { input.value = cfg[key]; out.textContent = `${cfg[key]}${unit}`; };
    input.addEventListener('input', () => { cfg[key] = Number(input.value); out.textContent = `${cfg[key]}${unit}`; save(); apply(); });
    return { node: el('label', { class: 'field' }, el('span', {}, label), el('span', { class: 'inline' }, input, out)), sync };
  };
  const colour = (label, key) => {
    const input = el('input', { type: 'color', 'aria-label': label });
    input.addEventListener('input', () => { cfg[key] = input.value; save(); drawPresets(); apply(); });
    return { input, node: el('label', { class: 'inline' }, input, el('span', {}, label)), sync: () => { input.value = cfg[key]; } };
  };

  // solid
  const solid = colour('Colour', 'colour');
  const swatches = el('div', { class: 'swatches', role: 'group', 'aria-label': 'Colours' }, ...SWATCHES.map(c => {
    const b = el('button', { type: 'button', class: 'swatch', 'aria-label': c, 'data-c': c });
    b.style.background = c;
    b.addEventListener('click', () => { cfg.colour = c; save(); solid.sync(); drawPresets(); apply(); });
    return b;
  }));
  // gradient
  const from = colour('From', 'from'), to = colour('To', 'to');
  const angle = el('input', { type: 'range', min: 0, max: 360, step: 5, 'aria-label': 'Angle' });
  angle.addEventListener('input', () => { cfg.angle = Number(angle.value); save(); apply(); });
  const gradients = el('div', { class: 'swatches', role: 'group', 'aria-label': 'Gradients' }, ...GRADIENTS.map(([name, a, b]) => {
    const btn = el('button', { type: 'button', class: 'swatch wide', 'aria-label': name, title: name, 'data-g': `${a}${b}` });
    btn.style.background = `linear-gradient(135deg, ${a}, ${b})`;
    btn.addEventListener('click', () => { cfg.from = a; cfg.to = b; save(); from.sync(); to.sync(); drawPresets(); apply(); });
    return btn;
  }));
  function drawPresets() {
    for (const b of swatches.children) b.setAttribute('aria-pressed', String(b.dataset.c === cfg.colour));
    for (const b of gradients.children) b.setAttribute('aria-pressed', String(b.dataset.g === `${cfg.from}${cfg.to}`));
  }
  // upload
  const file = el('input', { type: 'file', accept: 'image/*', multiple: '', 'aria-label': 'Choose pictures' });
  const thumbs = el('div', { class: 'thumbs' });
  async function drawThumbs() {
    const all = await stored();
    const urls = all.map(p => URL.createObjectURL(p.blob));
    thumbs.replaceChildren(...all.map((p, i) => {
      const t = el('div', { class: 'thumb' }), x = el('button', { type: 'button', 'aria-label': 'Remove this picture' }, icon('close'));
      t.style.backgroundImage = `url("${urls[i]}")`;
      x.addEventListener('click', async () => { await drop(p.id); await drawThumbs(); apply(); });
      t.append(x);
      return t;
    }));
    setTimeout(() => urls.forEach(u => URL.revokeObjectURL(u)), 4000);
    return all.length;
  }
  file.addEventListener('change', async () => {
    problem('');
    const have = await stored();
    const room = Math.max(0, 12 - have.length);
    try {
      for (const f of [...file.files].slice(0, room)) await keep(await shrink(f));
      if (file.files.length > room) problem('Twelve pictures is the most. Remove one to add another.');
    } catch { problem('This browser would not keep that picture. A private window cannot.'); }
    file.value = '';
    await drawThumbs();
    apply();
  });
  // immich
  const album = el('select', { 'aria-label': 'Photos from' }, el('option', { value: '' }, 'Favourites'));
  album.addEventListener('change', () => { cfg.album = album.value; cfg.shift = 0; save(); apply(); });
  async function drawAlbums() {
    if (!hasImmich || album.dataset.loaded) return;
    const res = await fetch('/bg/immich/albums').catch(() => null);
    if (!res?.ok) return;
    album.dataset.loaded = '1';
    for (const a of await res.json()) album.append(el('option', { value: a.id }, `${a.name} (${a.count})`));
    album.value = cfg.album;
  }
  const another = el('button', { type: 'button', class: 'btn' }, 'Show another');
  another.addEventListener('click', () => { cfg.shift++; save(); apply(); });
  // unsplash
  const topics = el('datalist', { id: 'bg-topics' }, ...['nature', 'mountains', 'ocean', 'forest', 'city', 'architecture', 'space', 'minimal', 'texture', 'abstract', 'travel', 'night'].map(t => el('option', { value: t })));
  const topic = el('input', { type: 'text', list: 'bg-topics', maxlength: 60, placeholder: 'Any topic, such as mountains', 'aria-label': 'Topic', autocomplete: 'off', spellcheck: 'false' });
  topic.addEventListener('change', () => { cfg.topic = topic.value.trim(); save(); apply(); });
  const fresh = el('button', { type: 'button', class: 'btn' }, 'Show another');
  fresh.addEventListener('click', () => { askAnother = true; apply(); });
  const dim = slider('Dim', 'dim', 80, '%'), blur = slider('Blur', 'blur', 24, 'px');

  const panels = {
    solid: el('div', { class: 'panel-b' }, solid.node, swatches),
    gradient: el('div', { class: 'panel-b' }, from.node, to.node, el('label', { class: 'field' }, el('span', {}, 'Angle'), angle), gradients),
    upload: el('div', { class: 'panel-b' }, file, thumbs, el('p', { class: 'note' }, 'Pictures stay in this browser and are not sent anywhere. Big ones are shrunk so the page stays fast. With several, one shows each day.')),
    immich: el('div', { class: 'panel-b' }, album, another, el('p', { class: 'note' }, 'Your own photos, fetched by the server. One shows each day.')),
    unsplash: el('div', { class: 'panel-b' }, el('label', { class: 'field' }, el('span', {}, 'Topic'), topic, topics), fresh, el('p', { class: 'note' }, 'One photo a day from unsplash.com, credited in the corner. Your browser loads it from Unsplash, which can see that you did.')),
  };
  const looks = el('div', { class: 'panel-b' }, dim.node, blur.node);
  const reset = el('button', { type: 'button', class: 'textual' }, 'Reset');
  reset.addEventListener('click', () => { cfg = { ...FALLBACK }; save(); draw(); apply(); });
  const close = el('button', { type: 'button', class: 'btn solid' }, 'Done');
  close.addEventListener('click', () => sheet.close());

  const closeX = el('button', { type: 'button', class: 'close', 'aria-label': 'Close' }, icon('close'));
  closeX.addEventListener('click', () => sheet.close());
  sheet.append(el('div', { class: 'step' },
    el('header', {}, el('h2', { id: 'bg-title' }, 'Background'), closeX),
    source, ...Object.values(panels), looks, status,
    el('div', { class: 'row' }, reset, close)));

  function draw() {
    source.value = [...source.options].some(o => o.value === cfg.source) ? cfg.source : 'default';
    topic.value = cfg.topic;
    solid.sync(); from.sync(); to.sync(); angle.value = cfg.angle; dim.sync(); blur.sync(); drawPresets();
    for (const [name, node] of Object.entries(panels)) node.hidden = name !== cfg.source;
    looks.hidden = !photo();
  }
  source.addEventListener('change', () => {
    cfg.source = source.value;
    save(); draw(); apply();
    if (cfg.source === 'upload') drawThumbs();
    if (cfg.source === 'immich') drawAlbums();
  });

  $('bg-open').addEventListener('click', () => {
    draw();
    drawThumbs();
    drawAlbums();
    sheet.showModal();
  });
  }

  if (sheet) buildSheet();
  apply();
})();
