// The file browser: folders you listed in the config. Browse, filter, sort, preview
// images, video, audio, PDFs and text, and download. Folders listed as writable also
// take uploads, new folders, renames and deletes (to a trash folder).
(() => {
  const { el, icon, bytes, plural, store } = Home;
  const $ = id => document.getElementById(id);
  const main = $('files'), viewer = $('viewer');

  // ---------- Where we are, kept in the address so Back works ----------
  const parse = () => {
    const [root, ...rest] = decodeURIComponent(location.hash.slice(1)).split('/');
    return { root: Number(root) || 0, path: rest.filter(Boolean).join('/') };
  };
  const go = (root, path) => { location.hash = `${root}/${path.split('/').filter(Boolean).map(encodeURIComponent).join('/')}`; };
  const join = (path, name) => path ? `${path}/${name}` : name;

  const ui = { view: store.get('files-view') === 'grid' ? 'grid' : 'list', sort: store.get('files-sort') || 'name', hidden: store.get('files-hidden') === '1', q: '' };
  let here = { root: 0, path: '' }, data = null, shown = [];

  const url = (kind, name, extra = '') => `/api/files${kind ? `/${kind}` : ''}?root=${here.root}&path=${encodeURIComponent(join(here.path, name))}${extra}`;
  const KIND = { dir: 'folder', image: 'image', video: 'film', audio: 'music', text: 'logs', pdf: 'file', other: 'file' };
  const when = s => new Date(s * 1000).toLocaleString([], { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
  const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

  // ---------- Asking the server ----------
  async function ask(path) {
    const me = await Devices.refreshMe();
    if (!me.paired) return { need: 'pair' };
    const res = await Devices.call('GET', path);
    if (!res) return { need: 'pair' }; // backed out of a prompt
    if (!res.ok) return { message: await Devices.reason(res, 'Glance could not open that.') };
    return { res };
  }

  function pairPrompt(text = 'Pair this device to browse files. You do it once, and it stays paired.') {
    const button = el('button', { type: 'button', class: 'btn solid' }, 'Pair this device');
    button.addEventListener('click', async () => { if (await Devices.pair()) load(); });
    main.replaceChildren(el('div', { class: 'pairing' }, el('p', {}, text), button));
  }

  async function load() {
    here = parse();
    const got = await ask(`/api/files?root=${here.root}&path=${encodeURIComponent(here.path)}${ui.hidden ? '&hidden=1' : ''}`);
    if (got.need) return pairPrompt();
    if (got.message) {
      main.replaceChildren(el('p', { class: 'problem', role: 'alert' }, got.message), here.path ? el('button', { type: 'button', class: 'btn' }, 'Back to the top') : '');
      main.querySelector('button')?.addEventListener('click', () => go(here.root, ''));
      return;
    }
    data = await got.res.json();
    draw();
  }

  // ---------- Changing things ----------
  const TRASH = '.glance-trash';
  const can = () => !!data.roots[here.root].writable;
  const inTrash = () => here.path.split('/')[0] === TRASH;

  async function change(method, path, body) {
    const res = await Devices.call(method, path, body);
    if (!res) return false; // backed out of pairing
    if (res.ok) return true;
    Devices.toast(await Devices.reason(res, 'Glance could not do that.'), 'bad');
    return false;
  }

  // A small question box, in place of the browser's own.
  function box({ title, text, value, ok, danger }) {
    return new Promise(resolve => {
      const input = value === undefined ? null : el('input', { type: 'text', value, autocomplete: 'off', spellcheck: 'false', 'aria-label': title, maxlength: '255' });
      const yes = el('button', { type: 'submit', class: `btn solid${danger ? ' alarm' : ''}` }, ok);
      const no = el('button', { type: 'button', class: 'btn' }, 'Cancel');
      const dlg = el('dialog', { class: 'fbox', 'aria-label': title },
        el('form', { method: 'dialog' }, el('h2', {}, title), ...(text ? [el('p', {}, text)] : []), ...(input ? [input] : []), el('div', { class: 'row' }, no, yes)));
      let answer = null;
      dlg.querySelector('form').addEventListener('submit', () => { answer = input ? input.value.trim() : true; });
      no.addEventListener('click', () => dlg.close());
      dlg.addEventListener('close', () => { dlg.remove(); resolve(answer || null); });
      document.body.append(dlg);
      dlg.showModal();
      if (input) { input.focus(); input.setSelectionRange(0, input.value.lastIndexOf('.') > 0 ? input.value.lastIndexOf('.') : input.value.length); }
    });
  }

  const target = name => `root=${here.root}&path=${encodeURIComponent(join(here.path, name))}`;

  async function upload(picked) {
    const all = [...picked];
    let sent = 0;
    for (const [i, f] of all.entries()) {
      $('summary').textContent = `Uploading ${i + 1} of ${all.length}: ${f.name}`;
      if (await change('PUT', `/api/files/upload?root=${here.root}&path=${encodeURIComponent(here.path)}&name=${encodeURIComponent(f.name)}`, f)) sent++;
    }
    if (sent) Devices.toast(sent === 1 ? `Uploaded ${all[0].name}` : `Uploaded ${sent} files`);
    load();
  }

  async function newFolder() {
    const name = await box({ title: 'New folder', value: '', ok: 'Create' });
    if (name && await change('POST', `/api/files/mkdir?root=${here.root}&path=${encodeURIComponent(here.path)}&name=${encodeURIComponent(name)}`)) load();
  }

  async function rename(e) {
    const to = await box({ title: 'Rename', value: e.name, ok: 'Rename' });
    if (to && to !== e.name && await change('POST', `/api/files/rename?${target(e.name)}&to=${encodeURIComponent(to)}`)) load();
  }

  async function remove(e) {
    const final = inTrash();
    const yes = await box(final
      ? { title: `Delete ${e.name} for good?`, text: 'This cannot be undone.', ok: 'Delete for good', danger: true }
      : { title: `Move ${e.name} to the trash?`, text: 'It stays in the Trash folder until you delete it there.', ok: 'Move to trash' });
    if (yes && await change('DELETE', `/api/files?${target(e.name)}`)) load();
  }

  // ---------- Drawing the folder ----------
  const compare = {
    name: (a, b) => collator.compare(a.name, b.name),
    mod: (a, b) => b.mod - a.mod,
    size: (a, b) => b.size - a.size,
  };
  function icon2(e) {
    const cell = el('span', { class: `ico k-${e.kind}` }, icon(KIND[e.kind]));
    // Small pictures show themselves. Big ones would be slow, so they keep the icon.
    if (e.kind === 'image' && e.size <= 4e6 && !/\.svg$/i.test(e.name)) {
      const img = el('img', { src: url('raw', e.name), alt: '', loading: 'lazy', decoding: 'async' });
      img.addEventListener('error', () => img.remove());
      cell.append(img);
    }
    return cell;
  }

  function draw() {
    const roots = data.roots.length > 1 ? el('div', { class: 'chips', role: 'group', 'aria-label': 'Folder' },
      ...data.roots.map((r, i) => {
        const b = el('button', { type: 'button', class: 'chip', 'aria-pressed': String(i === here.root) }, r.name);
        b.addEventListener('click', () => go(i, ''));
        return b;
      })) : null;

    const parts = here.path.split('/').filter(Boolean);
    const crumbs = el('ol', { class: 'crumbs', 'aria-label': 'Path' },
      ...[data.roots[here.root].name, ...parts].map((label, i) => {
        const last = i === parts.length;
        const b = el('button', { type: 'button', ...(last ? { 'aria-current': 'page' } : {}) }, label);
        if (!last) b.addEventListener('click', () => go(here.root, parts.slice(0, i).join('/')));
        return el('li', {}, b);
      }));

    const find = el('label', { class: 'find' }, el('span', { class: 'sr' }, 'Filter this folder'), el('input', { type: 'search', placeholder: 'Filter this folder', value: ui.q, autocomplete: 'off', spellcheck: 'false', id: 'filter' }));
    find.querySelector('input').addEventListener('input', event => {
      ui.q = event.target.value;
      list();
    });
    const sort = el('label', { class: 'sort' }, el('span', { class: 'sr' }, 'Sort by'),
      el('select', {}, ...[['name', 'Name'], ['mod', 'Newest'], ['size', 'Largest']].map(([v, t]) => el('option', { value: v, ...(v === ui.sort ? { selected: '' } : {}) }, t))));
    sort.querySelector('select').addEventListener('change', event => { ui.sort = event.target.value; store.set('files-sort', ui.sort); list(); });
    const seg = el('div', { class: 'seg', role: 'group', 'aria-label': 'View' },
      ...[['list', 'List', 'logs'], ['grid', 'Grid', 'grid']].map(([v, t, i]) => {
        const b = el('button', { type: 'button', 'aria-label': t, title: t, 'aria-pressed': String(ui.view === v) }, icon(i));
        b.addEventListener('click', () => { ui.view = v; store.set('files-view', v); for (const x of seg.children) x.setAttribute('aria-pressed', String(x === b)); list(); });
        return b;
      }));
    const hid = el('label', { class: 'hid' }, el('input', { type: 'checkbox', ...(ui.hidden ? { checked: '' } : {}) }), 'Hidden files');
    hid.querySelector('input').addEventListener('change', event => { ui.hidden = event.target.checked; store.set('files-hidden', ui.hidden ? '1' : null); load(); });

    const picker = el('input', { type: 'file', multiple: '', hidden: '', 'aria-hidden': 'true', tabindex: '-1' });
    picker.addEventListener('change', () => { if (picker.files.length) upload(picker.files); picker.value = ''; });
    const tool = (label, ico, run) => { const b = el('button', { type: 'button', class: 'btn' }, icon(ico), label); b.addEventListener('click', run); return b; };
    const edits = !can() ? null : el('div', { class: 'edits' }, picker,
      ...(inTrash() ? [] : [tool('Upload', 'upload', () => picker.click()), tool('New folder', 'newfolder', newFolder)]),
      ...(here.path === TRASH ? [] : [tool('Trash', 'trash', () => go(here.root, TRASH))]));

    main.replaceChildren(
      ...(roots ? [el('div', { class: 'toolbar' }, roots)] : []),
      el('div', { class: 'toolbar' }, crumbs, find, sort, seg, hid),
      ...(edits ? [edits] : []),
      el('p', { class: 'summary', id: 'summary' }),
      el('ul', { class: 'entries', id: 'entries' }));
    list();
  }

  function list() {
    const q = ui.q.trim().toLowerCase();
    const sorter = compare[ui.sort];
    shown = data.entries.filter(e => !q || e.name.toLowerCase().includes(q)).sort((a, b) => (a.dir !== b.dir ? (a.dir ? -1 : 1) : sorter(a, b)));
    const folders = shown.filter(e => e.dir).length, files = shown.length - folders;
    const total = shown.reduce((n, e) => n + (e.dir ? 0 : e.size), 0);
    $('summary').textContent = shown.length ? `${[folders && plural(folders, 'folder'), files && `${plural(files, 'file')}, ${bytes(total)}`].filter(Boolean).join(' and ')}${data.truncated ? '. Showing the first 5,000' : ''}` : '';
    const ul = $('entries');
    ul.className = `entries ${ui.view}`;
    if (!shown.length) {
      ul.replaceChildren(el('li', { class: 'empty' }, q ? 'Nothing here matches.' : 'This folder is empty.'));
      return;
    }
    ul.replaceChildren(...shown.map((e, i) => {
      const b = el('button', { type: 'button', 'aria-label': `${e.dir ? 'Open folder' : 'Preview'} ${e.name}` },
        icon2(e), el('span', { class: 'name', title: e.name }, e.name),
        el('span', { class: 'meta size' }, e.dir ? '' : bytes(e.size)), el('span', { class: 'meta mod' }, when(e.mod)));
      b.addEventListener('click', () => e.dir ? go(here.root, join(here.path, e.name)) : preview(i));
      if (!can() || e.name === TRASH) return el('li', {}, b);
      const act = (label, ico, run) => { const a = el('button', { type: 'button', class: 'round', 'aria-label': `${label} ${e.name}`, title: label }, icon(ico)); a.addEventListener('click', run); return a; };
      return el('li', { class: 'can' }, b, el('span', { class: 'acts' }, ...(inTrash() ? [] : [act('Rename', 'edit', () => rename(e))]), act(inTrash() ? 'Delete for good' : 'Move to trash', 'trash', () => remove(e))));
    }));
  }

  // ---------- Preview ----------
  let at = 0;
  const files = () => shown.map((e, i) => [e, i]).filter(([e]) => !e.dir);
  async function preview(i) {
    at = i;
    const e = shown[i], raw = url('raw', e.name), ranked = files(), pos = ranked.findIndex(([, n]) => n === i);
    const stage = el('div', { class: 'stage' });
    const step = (label, to, disabled) => {
      const b = el('button', { type: 'button', class: 'round', 'aria-label': label, title: label, ...(disabled ? { disabled: '' } : {}) }, icon('back'));
      if (to > 0) b.style.transform = 'scaleX(-1)';
      b.addEventListener('click', () => preview(ranked[pos + to][1]));
      return b;
    };
    const close = el('button', { type: 'button', class: 'round', 'aria-label': 'Close' }, icon('close'));
    close.addEventListener('click', () => viewer.close());
    const dl = el('a', { class: 'round', href: url('raw', e.name, '&download=1'), 'aria-label': `Download ${e.name}`, title: 'Download' }, icon('update'));
    const out = el('a', { class: 'round', href: raw, target: '_blank', rel: 'noopener', 'aria-label': 'Open in a new tab', title: 'Open in a new tab' }, icon('open'));
    viewer.replaceChildren(
      el('header', {}, el('div', { class: 'who' }, el('b', {}, e.name), el('small', {}, `${bytes(e.size)}, ${when(e.mod)}`)),
        el('div', { class: 'acts' }, step('Previous file', -1, pos <= 0), step('Next file', 1, pos >= ranked.length - 1), dl, out, close)),
      stage);
    if (!viewer.open) viewer.showModal();

    const sorry = text => stage.replaceChildren(el('p', { class: 'problem', role: 'alert' }, text));
    if (e.kind === 'image') { const img = el('img', { src: raw, alt: e.name }); img.addEventListener('error', () => sorry('That picture would not load. Reload the page and try again.')); stage.append(img); }
    else if (e.kind === 'video') stage.append(el('video', { src: raw, controls: '', playsinline: '', preload: 'metadata', autofocus: '' }));
    else if (e.kind === 'audio') stage.append(el('audio', { src: raw, controls: '', preload: 'metadata' }));
    else if (e.kind === 'pdf') stage.append(el('iframe', { src: raw, title: e.name }));
    else if (e.kind === 'text') {
      stage.append(el('pre', {}, 'Loading'));
      const got = await ask(url('text', e.name));
      if (at !== i || !viewer.open) return;
      if (got.message || got.need) return sorry(got.message || 'Pair this device to read this.');
      const pre = el('pre', {}, await got.res.text());
      stage.replaceChildren(pre);
      if (got.res.headers.get('X-Truncated')) stage.after(el('p', { class: 'summary', style: 'padding: 0 22px 12px' }, 'Showing the first 256 KB. Download it for the rest.'));
    } else stage.append(el('div', { class: 'none' }, el('span', { class: 'ico k-other' }, icon('file')), el('p', {}, 'There is no preview for this kind of file.'), el('a', { class: 'btn solid', href: url('raw', e.name, '&download=1') }, 'Download')));
  }
  viewer.addEventListener('close', () => viewer.replaceChildren());
  viewer.addEventListener('click', event => { if (event.target === viewer) viewer.close(); });
  viewer.addEventListener('keydown', event => {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
    const ranked = files(), pos = ranked.findIndex(([, n]) => n === at), next = ranked[pos + (event.key === 'ArrowRight' ? 1 : -1)];
    if (next) { event.preventDefault(); preview(next[1]); }
  });

  // Dropping files on the page uploads them, where uploads are allowed.
  const droppable = event => data && can() && !inTrash() && event.dataTransfer?.types.includes('Files');
  addEventListener('dragover', event => { if (droppable(event)) event.preventDefault(); });
  addEventListener('drop', event => { if (droppable(event)) { event.preventDefault(); upload(event.dataTransfer.files); } });

  addEventListener('hashchange', load);
  load();
})();
