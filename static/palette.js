// Command palette: Ctrl/⌘ K or "/" to open a service, a book or switch looks.
(() => {
  const { el } = Home;
  const dialog = document.getElementById('palette');
  if (!dialog) return;
  const input = dialog.querySelector('input'), list = dialog.querySelector('[role="listbox"]');
  let books = [], canPlay = false, shown = [], at = 0;
  Home.on('listening', data => { books = data?.books || []; canPlay = !!data?.player; });

  function commands() {
    const out = [];
    for (const card of document.querySelectorAll('a.card[data-name]')) {
      out.push({ kind: card.dataset.up === 'false' ? 'Offline' : 'Open', label: card.dataset.name, icon: card.querySelector('.logo img')?.src, run: () => location.assign(card.href) });
    }
    for (const card of document.querySelectorAll('.card[data-name]')) {
      out.push({ kind: 'Manage', label: `${card.dataset.name} details`, icon: card.querySelector('.logo img')?.src, run: () => Home.details(card.dataset.name) });
    }
    for (const book of books) {
      const href = Home.bookLink?.(book.id);
      if (canPlay) out.push({ kind: 'Play', label: book.title, extra: book.author, icon: `/covers/${encodeURIComponent(book.id)}`, run: () => Home.play(book).catch(error => alert(error.message)) });
      else if (href) out.push({ kind: 'Book', label: book.title, extra: book.author, icon: `/covers/${encodeURIComponent(book.id)}`, run: () => location.assign(href) });
    }
    for (const theme of Home.themes) out.push({ kind: 'Theme', label: `${theme[0].toUpperCase()}${theme.slice(1)} theme`, run: () => Home.setTheme(theme) });
    for (const mode of ['auto', 'local', 'public']) out.push({ kind: 'Links', label: `Use ${mode} links`, run: () => location.assign(`/?net=${mode}`) });
    if (document.querySelector('a[href="/containers"]')) out.push({ kind: 'Open', label: 'Manage containers', run: () => location.assign('/containers') });
    return out;
  }

  // Letters in order are enough: "jf" finds Jellyfin. Tighter matches rank first.
  function score(query, text) {
    const t = text.toLowerCase();
    if (!query) return 0;
    const whole = t.indexOf(query);
    if (whole >= 0) return whole;
    let from = 0, first = -1;
    for (const letter of query.replaceAll(' ', '')) {
      const found = t.indexOf(letter, from);
      if (found < 0) return -1;
      if (first < 0) first = found;
      from = found + 1;
    }
    return 100 + from - first;
  }

  function mark() {
    [...list.children].forEach((row, i) => row.setAttribute('aria-selected', i === at));
    const row = list.children[at];
    if (row) { input.setAttribute('aria-activedescendant', row.id); row.scrollIntoView({ block: 'nearest' }); }
    else input.removeAttribute('aria-activedescendant');
  }

  function filter() {
    const query = input.value.trim().toLowerCase();
    shown = commands().map(c => ({ ...c, score: score(query, `${c.label} ${c.extra || ''}`) })).filter(c => c.score >= 0).sort((a, b) => a.score - b.score).slice(0, 40);
    at = 0;
    list.replaceChildren(...shown.map((c, i) => {
      const row = el('li', { role: 'option', id: `command-${i}` },
        c.icon ? el('img', { src: c.icon, alt: '' }) : el('span', { class: 'dot', 'aria-hidden': 'true' }),
        el('span', { class: 'name' }, c.label, c.extra ? el('small', {}, c.extra) : null), el('span', { class: 'kind' }, c.kind));
      row.addEventListener('pointermove', () => { if (at !== i) { at = i; mark(); } });
      row.addEventListener('click', () => run(i));
      return row;
    }));
    dialog.querySelector('.none').hidden = shown.length > 0;
    mark();
  }

  function run(i) {
    const command = shown[i];
    if (!command) return;
    dialog.close();
    command.run();
  }

  const open = () => { if (!dialog.open) { input.value = ''; dialog.showModal(); filter(); input.focus(); } };
  document.getElementById('search').addEventListener('click', open);
  input.addEventListener('input', filter);
  input.addEventListener('keydown', event => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (shown.length) { at = (at + (event.key === 'ArrowDown' ? 1 : -1) + shown.length) % shown.length; mark(); }
    } else if (event.key === 'Enter') { event.preventDefault(); run(at); }
  });
  dialog.addEventListener('click', event => { if (event.target === dialog) dialog.close(); });
  document.addEventListener('keydown', event => {
    const typing = event.target.matches('input:not([type="checkbox"]):not([type="radio"]), textarea');
    if ((event.key.toLowerCase() === 'k' && (event.metaKey || event.ctrlKey)) || (event.key === '/' && !typing)) {
      event.preventDefault();
      open();
    }
  });
})();
