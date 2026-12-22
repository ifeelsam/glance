// The request desk: what waits for a decision, what is on its way, who asks for
// what, and how busy the weeks have been. Everything is built from text nodes.
(() => {
  const { el, plural } = Home;
  const desk = document.getElementById('desk');
  const base = (desk.dataset.app || '').replace(/\/+$/, '');
  const poster = file => `/tmdb/w342/${encodeURIComponent(file)}`;
  const open = r => base && r.tmdb ? `${base}/${r.kind}/${r.tmdb}` : undefined;
  const hash = text => [...text].reduce((h, c) => Math.imul(h ^ c.codePointAt(0), 16777619) >>> 0, 2166136261);

  const STATE = { waiting: 'Waiting', working: 'On the way', partial: 'Some seasons', available: 'In library', declined: 'Declined', failed: 'Failed' };
  const GROUPS = [['all', 'All', () => true], ['waiting', 'Waiting', r => r.state === 'waiting'], ['moving', 'On the way', r => r.state === 'working' || r.state === 'partial'], ['library', 'In library', r => r.state === 'available']];
  const pill = state => el('span', { class: `pill s-${state}` }, STATE[state]);
  const kind = r => r.kind === 'tv' ? (r.seasons ? `Show, ${plural(r.seasons, 'season')}` : 'Show') : 'Movie';
  const ago = ms => {
    const s = (Date.now() - ms) / 1000;
    if (s < 90) return 'just now';
    if (s < 3600) return `${Math.round(s / 60)} minutes ago`;
    if (s < 172800) return `${plural(Math.round(s / 3600), 'hour')} ago`;
    if (s < 5184000) return `${plural(Math.round(s / 86400), 'day')} ago`;
    return new Date(ms).toLocaleDateString([], { month: 'short', day: 'numeric', year: 'numeric' });
  };

  // A poster, or the title's first letter when there is none.
  const picture = (item, cls = '') => {
    const blank = () => el('span', { class: `${cls} blank`, 'aria-hidden': 'true' }, (item.title || '?').slice(0, 1));
    if (!item.poster) return blank();
    const image = el('img', { class: cls, src: poster(item.poster), alt: '', loading: 'lazy' });
    image.addEventListener('error', () => image.replaceWith(blank()));
    return image;
  };

  // ---------- The lead: the request that most needs you ----------
  function lead(d) {
    const first = d.queue[0] || d.recent[0];
    if (!d.titles || !first) {
      const none = !d.total;
      return el('section', { class: 'lead plain' }, el('div', { class: 'now' },
        el('h2', {}, none ? 'No requests yet' : d.waiting ? `${plural(d.waiting, 'request')} waiting` : 'Nothing is waiting'),
        el('p', { class: 'by' }, d.titles ? 'Requests show up here as people make them.' : 'Names and posters are off. Set "titles": true on jellyseerr in the config file to see who asked for what.'),
        base && el('div', { class: 'cta' }, el('a', { class: 'btn solid', href: d.waiting ? `${base}/requests?filter=pending` : base }, d.waiting ? 'Review in Jellyseerr' : 'Open Jellyseerr'))));
    }
    const waiting = d.queue[0] === first, behind = d.queue.slice(1, 3);
    const stack = el('div', { class: 'sleeve', 'aria-hidden': 'true' });
    stack.style.setProperty('--back', behind.length);
    [first, ...behind].forEach((r, n) => {
      const face = picture(r, 'face');
      face.style.setProperty('--n', n);
      stack.append(face);
    });
    const href = open(first);
    const more = d.waiting - 1;
    const node = el('section', { class: 'lead' }, stack, el('div', { class: 'now' },
      el('span', { class: `pill s-${first.state}` }, waiting ? 'Needs a decision' : STATE[first.state]),
      el('h2', {}, first.title),
      el('p', { class: 'by' }, [kind(first), first.year, first.fourk && '4K', `${first.by}, ${ago(first.at)}`].filter(Boolean).join(' · ')),
      base && el('div', { class: 'cta' },
        waiting ? el('a', { class: 'btn solid', href: `${base}/requests?filter=pending` }, d.waiting > 1 ? `Review all ${d.waiting}` : 'Review it') : href && el('a', { class: 'btn solid', href }, 'Open in Jellyseerr'),
        waiting && href && el('a', { class: 'textual', href }, 'Title page'),
        waiting && more > 0 && el('span', { class: 'caption' }, `and ${more} more waiting`))));
    if (first.poster) Home.tint(poster(first.poster), node, '--amb');
    return node;
  }

  // ---------- The numbers ----------
  function numbers(d) {
    const num = (n, label, hot) => el('div', { class: `num${hot && n ? ' hot' : ''}` }, el('b', {}, n.toLocaleString()), el('span', {}, label));
    const share = d.movies + d.shows || 1;
    const split = el('div', { class: 'split', role: 'img', 'aria-label': `${plural(d.movies, 'movie')} and ${plural(d.shows, 'show')}` },
      el('i', { class: 'movies' }), el('i', { class: 'shows' }));
    split.children[0].style.flexGrow = d.movies / share;
    split.children[1].style.flexGrow = d.shows / share;
    return el('section', { class: 'pane' },
      el('header', {}, el('h3', {}, 'Right now'), el('p', { class: 'caption' }, `${plural(d.total, 'request')} in all`)),
      el('div', { class: 'numbers' }, num(d.waiting, 'Waiting', true), num(d.working, 'On the way'), num(d.available, 'In library'), num(d.declined, 'Declined')),
      el('div', { class: 'mix' }, split, el('p', { class: 'caption' },
        el('span', { class: 'key movies' }), `${plural(d.movies, 'movie')}`, el('span', { class: 'key shows' }), `${plural(d.shows, 'show')}`)));
  }

  // ---------- The wall of posters ----------
  let group = 'all'; // survives a redraw
  function wall(d) {
    const seen = new Set(), items = [];
    for (const r of [...d.recent, ...d.queue, ...d.moving]) if (!seen.has(r.id)) { seen.add(r.id); items.push(r); }
    items.sort((a, b) => b.at - a.at);
    if (!items.length) return null;
    const grid = el('div', { class: 'wall' }), chips = el('div', { class: 'chips', role: 'group', 'aria-label': 'Show' });
    const draw = () => {
      const [, , test] = GROUPS.find(g => g[0] === group) || GROUPS[0];
      grid.replaceChildren(...items.filter(test).map((r, i) => {
        const href = open(r);
        const art = el('span', { class: 'art' }, picture(r), pill(r.state), r.fourk && el('span', { class: 'fourk' }, '4K'));
        const card = el(href ? 'a' : 'span', { class: 'poster', href }, art, el('b', { class: 'name' }, r.title), el('small', { class: 'meta' }, `${r.by}, ${ago(r.at)}`));
        card.style.setProperty('--i', Math.min(i, 24));
        return card;
      }));
      for (const chip of chips.children) chip.setAttribute('aria-pressed', chip.dataset.group === group);
    };
    const usable = GROUPS.filter(([, , test]) => items.some(test));
    if (!usable.some(g => g[0] === group)) group = 'all';
    if (usable.length > 2) { // "All" and one other say the same thing
      for (const [id, label] of usable) {
        const chip = el('button', { type: 'button', class: 'chip', 'data-group': id }, label);
        chip.addEventListener('click', () => { group = id; draw(); });
        chips.append(chip);
      }
    }
    draw();
    return el('section', { class: 'pane wide' }, el('header', {}, el('h3', {}, 'Requests'), chips), grid);
  }

  // ---------- Busy weeks ----------
  function pulse(d, alone) {
    const known = d.weeks.filter(n => n >= 0), peak = Math.max(1, ...known), sum = known.reduce((a, b) => a + b, 0);
    const bars = el('div', { class: 'pulse', role: 'img', 'aria-label': `Requests per week: ${d.weeks.map(n => n < 0 ? 'unknown' : n).join(', ')}` });
    d.weeks.forEach((n, i) => {
      const fill = el('i');
      fill.style.setProperty('--h', n < 0 ? 0 : n / peak);
      const date = new Date(Date.now() - (d.weeks.length - i) * 7 * 864e5);
      bars.append(el('div', { class: `col${n < 0 ? ' none' : ''}${i === d.weeks.length - 1 ? ' now' : ''}`, style: `--i:${i}` },
        el('span', { class: 'well' }, el('b', {}, n < 0 ? '–' : String(n)), fill),
        el('small', {}, i === d.weeks.length - 1 ? 'Now' : i % 3 === 0 ? date.toLocaleDateString([], { month: 'short', day: 'numeric' }) : '')));
    });
    return el('section', { class: `pane${alone ? ' wide' : ' span4'}` },
      el('header', {}, el('h3', {}, 'Busy weeks'), el('p', { class: 'caption' }, sum ? `${plural(sum, 'request')} in ${d.weeks.length} weeks, most in one: ${peak}` : 'Nothing requested lately')), bars);
  }

  function people(d) {
    const top = Math.max(1, ...d.people.map(p => p.count));
    return el('section', { class: 'pane' }, el('header', {}, el('h3', {}, 'Who asks'), el('p', { class: 'caption' }, 'All time')),
      el('ol', { class: 'people' }, ...d.people.map(p => {
        const avatar = el('span', { class: 'avatar', 'aria-hidden': 'true' }, [...p.name][0].toUpperCase());
        avatar.style.setProperty('--hue', hash(p.name) % 360);
        const bar = Home.bar(p.count / top * 100);
        return el('li', {}, avatar, el('span', { class: 'who' }, el('b', {}, p.name), bar), el('span', { class: 'count' }, p.count.toLocaleString()));
      })));
  }

  function trending(d) {
    return el('section', { class: 'pane wide' },
      el('header', {}, el('h3', {}, 'Trending'), el('p', { class: 'caption' }, 'What people are watching, and whether you have it')),
      el('div', { class: 'reel' }, ...d.trending.map(t => {
        const href = base && `${base}/${t.kind}/${t.tmdb}`;
        const art = el('span', { class: 'art' }, picture(t), t.state && pill(t.state));
        return el(href ? 'a' : 'span', { class: 'poster', href }, art, el('b', { class: 'name' }, t.title), el('small', { class: 'meta' }, [t.kind === 'tv' ? 'Show' : 'Movie', t.year].filter(Boolean).join(', ')));
      })));
  }

  function foot(d) {
    const bits = [d.version && `Jellyseerr ${d.version}`, d.update && 'an update is available'].filter(Boolean);
    const issues = d.issues ? (base ? el('a', { class: 'textual', href: `${base}/issues` }, `${plural(d.issues, 'open issue')}`) : `${plural(d.issues, 'open issue')}`) : null;
    if (!bits.length && !issues) return null;
    return el('p', { class: 'foot caption' }, bits.join(', '), bits.length && issues ? ', ' : '', issues);
  }

  let first = true;
  function draw(d) {
    const parts = [lead(d), numbers(d)];
    if (d.total) {
      parts.push(d.titles && wall(d), pulse(d, !d.people.length), d.people.length && people(d), d.trending.length && trending(d));
    }
    parts.push(foot(d));
    desk.replaceChildren(...parts.filter(Boolean));
    if (first) {
      first = false;
      desk.classList.add('fresh');
      setTimeout(() => desk.classList.remove('fresh'), 1800);
    }
  }

  Home.poll('/widgets/requests', 45, draw,
    () => { if (first) desk.replaceChildren(el('p', { class: 'note' }, 'Jellyseerr did not answer. Trying again soon; the server log has the reason.')); });
})();
