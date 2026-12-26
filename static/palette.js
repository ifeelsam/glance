// The command bar: type to find something or do something to it. A page gives it
// a function from what was typed to a list of { text, hint, mark, sure, run }.
// sure is a question; it means Enter has to be pressed twice.
Home.palette = (commands, placeholder) => {
  const { el } = Home;
  const input = el('input', { type: 'text', role: 'combobox', 'aria-expanded': 'true', 'aria-controls': 'palette-list', 'aria-label': placeholder, placeholder, autocomplete: 'off', spellcheck: 'false' });
  const list = el('ul', { id: 'palette-list', role: 'listbox', 'aria-label': 'Results' });
  const dialog = el('dialog', { class: 'palette', 'aria-label': placeholder }, input, list);
  document.body.append(dialog);
  let found = [], at = 0, armed = null;

  function mark(i) {
    at = Math.max(0, Math.min(found.length - 1, i));
    armed = null;
    [...list.children].forEach((li, n) => {
      li.setAttribute('aria-selected', String(n === at));
      if (found[n]) li.querySelector('.text').textContent = found[n].text;
      li.classList.remove('sure');
    });
    const li = list.children[at];
    if (li?.id) { input.setAttribute('aria-activedescendant', li.id); li.scrollIntoView({ block: 'nearest' }); }
  }
  function draw() {
    found = commands(input.value.trim().toLowerCase());
    list.replaceChildren(...found.map((c, i) => {
      const li = el('li', { role: 'option', id: `palette-${i}` }, c.mark || el('span'), el('span', { class: 'text' }, c.text), el('small', {}, c.hint || ''));
      li.addEventListener('pointermove', () => { if (i !== at) mark(i); });
      li.addEventListener('click', () => { if (i !== at) mark(i); go(); });
      return li;
    }));
    if (!found.length) list.append(el('li', { class: 'none' }, 'Nothing matches. Try an app, a stack, or “restart”.'));
    mark(0);
  }
  function go() {
    const c = found[at];
    if (!c) return;
    if (c.sure && armed !== c) {
      armed = c;
      const li = list.children[at];
      li.classList.add('sure');
      li.querySelector('.text').textContent = c.sure;
      return;
    }
    dialog.close();
    c.run();
  }
  input.addEventListener('input', draw);
  input.addEventListener('keydown', event => {
    if (event.isComposing) return;
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step) { event.preventDefault(); mark((at + step + found.length) % (found.length || 1)); }
    if (event.key === 'Enter') { event.preventDefault(); go(); }
  });
  dialog.addEventListener('click', event => { if (event.target === dialog) dialog.close(); });
  const open = () => { if (dialog.open) return; input.value = ''; draw(); dialog.showModal(); input.focus(); };
  document.addEventListener('keydown', event => {
    const k = event.key.toLowerCase() === 'k' && (event.metaKey || event.ctrlKey);
    if (!k && (event.key !== '/' || event.metaKey || event.ctrlKey || event.altKey || event.target.closest('input, textarea'))) return;
    if (!dialog.open && document.querySelector('dialog[open]')) return;
    event.preventDefault();
    if (dialog.open && k) dialog.close(); else open();
  });
  return open;
};
