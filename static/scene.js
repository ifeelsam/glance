// The skyline: every service is a building on your street. Windows are lit while
// it answers, dark with a red beacon when it does not. The sky follows the clock,
// chimney smoke follows CPU load and traffic follows the network.
(() => {
  const { el, svg, hash, store } = Home;
  const stage = document.getElementById('scene');
  if (!stage) return;
  const scroller = stage.querySelector('.street'), tip = stage.querySelector('.tip');
  const HEIGHT = 380, GROUND = 322;
  const state = { cpu: 0, rx: 0, tx: 0, playing: false, recent: false, dock: false };

  // The page's service cards are the source of truth.
  const services = [...document.querySelectorAll('.card[data-name]')].map(card => ({
    card,
    name: card.dataset.name,
    app: card.dataset.app,
    href: card.getAttribute('href'),
    icon: card.querySelector('.logo img')?.src,
    initial: card.querySelector('.logo b')?.textContent,
    brand: card.style.getPropertyValue('--brand'),
  }));

  // Seeded randomness keeps the street identical between visits.
  const random = seed => () => (seed = (Math.imul(seed, 48271) + 1) >>> 0) / 4294967296;

  // ?hour=21 previews another time of day.
  const hourNow = () => {
    const forced = new URLSearchParams(location.search).get('hour');
    const now = new Date();
    return forced === null ? now.getHours() + now.getMinutes() / 60 : Number(forced) % 24;
  };
  const phase = h => h < 5 || h >= 20.5 ? 'night' : h < 8.5 ? 'dawn' : h < 17 ? 'day' : 'dusk';

  function sky(width) {
    const hour = hourNow(), rand = random(7);
    stage.dataset.phase = phase(hour);
    const day = hour >= 6 && hour < 19;
    const t = day ? (hour - 6) / 13 : ((hour + 5) % 24) / 11;
    const x = width * (.08 + .84 * t), y = 190 - Math.sin(Math.PI * t) * 140;
    const stars = svg('g', { class: 'stars' });
    for (let i = 0; i < width / 11; i++) {
      stars.append(svg('circle', { cx: rand() * width, cy: rand() * 200, r: rand() * 1.3 + .3, style: `animation-delay:${-rand() * 4}s` }));
    }
    const orb = svg('g', { class: day ? 'sun' : 'moon' },
      svg('circle', { class: 'halo', cx: x, cy: y, r: 46 }),
      svg('circle', { class: 'disc', cx: x, cy: y, r: 22 }),
      !day && svg('circle', { class: 'bite', cx: x + 10, cy: y - 6, r: 19 }));
    const clouds = svg('g', { class: 'clouds' });
    for (let i = 0; i < 4; i++) {
      const cx = rand() * width, cy = 45 + rand() * 90;
      clouds.append(svg('g', { class: 'cloud', style: `animation-duration:${70 + rand() * 60}s;animation-delay:${-rand() * 60}s` },
        svg('ellipse', { cx, cy, rx: 46, ry: 11 }), svg('ellipse', { cx: cx + 18, cy: cy - 8, rx: 24, ry: 12 }), svg('ellipse', { cx: cx - 16, cy: cy - 4, rx: 20, ry: 10 })));
    }
    // Two distant ridges of rooftops.
    const ridge = (cls, base, spread, seed) => {
      const r = random(seed);
      let d = `M0 ${GROUND}`;
      for (let at = 0; at < width;) {
        const w = 22 + r() * 48, top = base - r() * spread;
        d += ` L${at} ${top} L${at + w} ${top}`;
        at += w;
      }
      return svg('path', { class: cls, d: `${d} L${width} ${GROUND} Z` });
    };
    return [
      svg('defs', {}, svg('linearGradient', { id: 'sky', x1: 0, y1: 0, x2: 0, y2: 1 },
        svg('stop', { offset: 0, class: 'sky-top' }), svg('stop', { offset: .55, class: 'sky-mid' }), svg('stop', { offset: 1, class: 'sky-low' }))),
      svg('rect', { width, height: HEIGHT, fill: 'url(#sky)' }),
      stars, svg('line', { class: 'meteor', x1: width * .62, y1: 24, x2: width * .62 + 60, y2: 46 }), orb, clouds,
      ridge('ridge far', 262, 70, 11), ridge('ridge near', 298, 55, 23),
    ];
  }

  // Your house, home of the server. Smoke thickens with CPU load.
  const puffCount = () => 2 + Math.round(state.cpu / 12);
  const smoke = () => Array.from({ length: puffCount() }, (_, i) =>
    svg('circle', { cx: 100, cy: GROUND - 118, r: 5 + (i % 3) * 2, style: `animation-delay:${-i * 3.6 / puffCount()}s` }));

  function house() {
    const g = svg('g', { class: 'house', tabindex: -1 },
      svg('g', { class: 'smoke' }),
      svg('rect', { class: 'wall', x: 93, y: GROUND - 112, width: 14, height: 38 }),
      svg('rect', { class: 'wall', x: 34, y: GROUND - 72, width: 88, height: 72 }),
      svg('path', { class: 'roof', d: `M24 ${GROUND - 68} L78 ${GROUND - 116} L132 ${GROUND - 68} Z` }),
      svg('rect', { class: 'win on', x: 44, y: GROUND - 56, width: 18, height: 18, rx: 2 }),
      svg('rect', { class: 'win on', x: 94, y: GROUND - 56, width: 18, height: 18, rx: 2 }),
      svg('rect', { class: 'door', x: 68, y: GROUND - 34, width: 20, height: 34, rx: 3 }),
      svg('circle', { class: 'win on', cx: 78, cy: GROUND - 82, r: 7 }),
      svg('text', { class: 'tag', x: 78, y: GROUND + 40 }, state.cpu ? `server ${Math.round(state.cpu)}%` : 'server'));
    g.addEventListener('click', () => document.querySelector('[data-widget="system"]')?.scrollIntoView({ behavior: 'smooth', block: 'center' }));
    return g;
  }

  function building(service, i, slot, left) {
    const seed = hash(service.name), rand = random(seed);
    const w = Math.min(70, slot - 12), x = left + i * slot + (slot - w) / 2;
    const h = 108 + (seed % 96), top = GROUND - h;
    const status = Home.status?.find(s => s.name === service.name);
    const up = status ? status.up : null;
    const g = svg(service.href ? 'a' : 'g', {
      class: `building ${up === null ? 'unknown' : up ? 'up' : 'down'}`,
      href: service.href || undefined, tabindex: -1,
      style: `--brand:${service.brand};animation-delay:${i * 55}ms`,
    });
    const roof = seed % 4;
    if (roof === 0) g.append(svg('path', { class: 'roof', d: `M${x - 3} ${top} L${x + w / 2} ${top - 28} L${x + w + 3} ${top} Z` }));
    if (roof === 1) g.append(svg('path', { class: 'roof', d: `M${x + 6} ${top} a${w / 2 - 6} 22 0 0 1 ${w - 12} 0 Z` }));
    if (roof === 2) g.append(svg('rect', { class: 'roof', x: x + 9, y: top - 12, width: w - 18, height: 12 }), svg('rect', { class: 'roof', x: x + 18, y: top - 22, width: w - 36, height: 10 }));
    if (roof === 3) g.append(svg('line', { class: 'mast', x1: x + w * .72, y1: top, x2: x + w * .72, y2: top - 26 }), svg('rect', { class: 'roof', x: x + 6, y: top - 7, width: w * .4, height: 7 }));
    g.append(svg('rect', { class: 'wall', x, y: top, width: w, height: h, rx: 3 }));

    const cols = w > 52 ? 3 : 2, gap = w / cols;
    for (let row = 0, y = top + 48; y < GROUND - 36; row++, y += 18) {
      for (let col = 0; col < cols; col++) {
        const lit = rand() > .28;
        g.append(svg('rect', { class: `win${lit ? ' on' : ''}${rand() > .9 ? ' flicker' : ''}`, x: x + col * gap + gap / 2 - 5, y, width: 10, height: 10, rx: 1.5 }));
      }
    }
    g.append(svg('rect', { class: 'door', x: x + w / 2 - 9, y: GROUND - 24, width: 18, height: 24, rx: 3 }));
    g.append(svg('circle', { class: 'sign', cx: x + w / 2, cy: top + 23, r: 17 }));
    g.append(service.icon
      ? svg('image', { href: service.icon, x: x + w / 2 - 11, y: top + 12, width: 22, height: 22 })
      : svg('text', { class: 'initial', x: x + w / 2, y: top + 29 }, service.initial || '?'));
    const beaconY = top - [32, 26, 26, 30][roof];
    g.append(svg('circle', { class: 'beacon', cx: roof === 3 ? x + w * .72 : x + w / 2, cy: beaconY, r: 3.5 }));
    if (up === false) g.append(svg('text', { class: 'offline', x: x + w / 2, y: beaconY - 10 }, 'offline'));
    if (service.app === 'audiobookshelf') {
      g.append(svg('g', { class: 'tunes' }, ...['♪', '♫', '♪'].map((note, n) => svg('text', { class: 'tune', x: x + 8 + n * (w - 16) / 2, y: beaconY - 4, style: `animation-delay:${-n * 1.1}s` }, note))));
    }
    // Names alternate between two rows so neighbours never collide.
    g.append(svg('text', { class: 'tag', x: x + w / 2, y: GROUND + (i % 2 ? 50 : 34) }, service.name));

    g.addEventListener('pointerenter', () => {
      tip.replaceChildren(el('b', {}, service.name), el('span', {}, up === null ? 'Checking' : up ? `Online · ${status.ms} ms` : 'Not answering'),
        el('small', {}, service.href ? 'Click to open' : 'Local only'));
      tip.hidden = false;
      const half = tip.offsetWidth / 2;
      tip.style.left = `${Math.max(half + 6, Math.min(stage.clientWidth - half - 6, x + w / 2 - scroller.scrollLeft))}px`;
      tip.style.top = `${Math.max(8, top - 100)}px`;
    });
    g.addEventListener('pointerleave', () => { tip.hidden = true; });
    return g;
  }

  // Headlights: one lane for download, one for upload.
  const carCount = rate => Math.min(9, 1 + Math.max(0, Math.round(Math.log10(rate / 1024 + 1) * 2)));
  function traffic(width) {
    const seconds = Math.max(5, width / 90);
    return [[state.rx, 'in', GROUND + 3], [state.tx, 'out', GROUND + 11]].flatMap(([rate, dir, y]) => {
      const cars = carCount(rate);
      return Array.from({ length: cars }, (_, i) => svg('g', { class: `car ${dir}`, style: `--road:${width + 60}px;animation-duration:${seconds}s;animation-delay:${-(i + (dir === 'out' ? .5 : 0)) * seconds / cars}s` },
        svg('rect', { class: 'trail', x: dir === 'in' ? -40 : -12, y: y + 1, width: 22, height: 2 }),
        svg('rect', { class: 'body-car', x: -18, y, width: 16, height: 4, rx: 2 })));
    });
  }

  // The street itself is rebuilt only when it changes shape or a service goes up
  // or down. Smoke, traffic and music update in place.
  let width = 0, built = '', moving = {}, grown = false;
  function draw() {
    if (!toggle.checked) return;
    const slotMin = 68, left = 150;
    width = Math.max(scroller.clientWidth, left + services.length * slotMin + 16);
    const slot = Math.min(112, (width - left - 16) / Math.max(1, services.length));
    const offset = left + (width - left - 16 - slot * services.length) / 2;
    const picture = svg('svg', { class: grown ? undefined : 'intro', width, height: HEIGHT, viewBox: `0 0 ${width} ${HEIGHT}`, 'aria-hidden': 'true' },
      ...sky(width), svg('rect', { class: 'ground', y: GROUND + 18, width, height: HEIGHT - GROUND - 18 }),
      svg('rect', { class: 'road', y: GROUND, width, height: 18 }), svg('line', { class: 'lane', x1: 0, y1: GROUND + 9, x2: width, y2: GROUND + 9 }),
      svg('g', { class: 'traffic' }), house(), ...services.map((s, i) => building(s, i, slot, offset)));
    grown = true;
    scroller.replaceChildren(picture);
    tip.hidden = true;
    moving = {};
    animate();
  }

  function animate() {
    const picture = scroller.firstElementChild;
    if (!picture) return;
    // Replace a layer only when its count changes, so motion is not restarted.
    const set = (name, key, make) => {
      if (moving[name] === key) return;
      moving[name] = key;
      picture.querySelector(`.${name}`)?.replaceChildren(...make());
    };
    set('smoke', puffCount(), smoke);
    set('traffic', `${carCount(state.rx)}/${carCount(state.tx)}`, () => traffic(width));
    picture.classList.toggle('playing', state.playing);
    picture.querySelector('.house .tag').textContent = state.cpu ? `server ${Math.round(state.cpu)}%` : 'server';
  }

  const refresh = () => {
    const next = JSON.stringify([Home.status?.map(s => s.up), phase(hourNow())]);
    if (next !== built) { built = next; draw(); } else animate();
  };

  const toggle = stage.querySelector('.switch');
  const apply = () => {
    stage.classList.toggle('closed', !toggle.checked);
    if (toggle.checked) draw(); else scroller.replaceChildren();
  };
  toggle.checked = !store.get('scene-off');
  toggle.addEventListener('change', () => { store.set('scene-off', toggle.checked ? null : '1'); apply(); });

  Home.on('status', refresh);
  Home.on('server', v => { state.cpu = v?.cpu || 0; state.rx = v?.rx || 0; state.tx = v?.tx || 0; refresh(); });
  // Music rises while a book plays here or progress was saved in the last minutes.
  const sounding = () => state.dock || state.recent;
  Home.on('listening', data => {
    state.recent = !!data?.books.some(b => b.played && Date.now() - b.played < 5 * 60000);
    state.playing = sounding();
    refresh();
  });
  Home.on('playing', ({ playing }) => { state.dock = playing; state.playing = sounding(); refresh(); });
  let seen = 0, pending;
  new ResizeObserver(() => {
    if (Math.abs(scroller.clientWidth - seen) < 2) return;
    seen = scroller.clientWidth;
    clearTimeout(pending);
    pending = setTimeout(draw, 80);
  }).observe(scroller);
  setInterval(refresh, 60000);
  apply();
})();
