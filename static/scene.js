// The hero: your services as a night city. Every service is a tower with its logo
// floating above it as a hologram. Lit windows mean it answers; a dark tower under
// a storm cloud means it does not. The sky follows the clock, the server tower's
// lights are your CPU cores, and traffic on the wet street is your network.
(() => {
  const { el, svg, hash, store } = Home;
  const hero = document.getElementById('scene');
  if (!hero) return;
  const city = hero.querySelector('.street'), skyBox = hero.querySelector('.skyline-sky'), tip = hero.querySelector('.tip'), copy = hero.querySelector('.hero-copy');
  const state = { cpu: 0, cores: [], rx: 0, tx: 0, playing: false, recent: false, dock: false };
  const K = .5; // how steeply the side of a tower recedes
  const calm = matchMedia('(prefers-reduced-motion: reduce)');

  // The page's service cards are the source of truth.
  const services = [...document.querySelectorAll('.card[data-name]')].map(card => ({
    name: card.dataset.name,
    app: card.dataset.app,
    href: card.getAttribute('href'),
    icon: card.querySelector('.logo img')?.src,
    initial: card.querySelector('.logo b')?.textContent,
    brand: card.style.getPropertyValue('--brand'),
  }));

  // Seeded randomness keeps the city identical between visits.
  const random = seed => () => (seed = (Math.imul(seed, 48271) + 1) >>> 0) / 4294967296;

  // ?hour=21 previews another time of day.
  const hourNow = () => {
    const forced = new URLSearchParams(location.search).get('hour');
    const now = new Date();
    return forced === null ? now.getHours() + now.getMinutes() / 60 : Number(forced) % 24;
  };
  const phase = h => h < 5 || h >= 20.5 ? 'night' : h < 8.5 ? 'dawn' : h < 17 ? 'day' : 'dusk';
  const down = () => (Home.status || []).filter(s => !s.up).map(s => s.name);

  // ---------- Sky: stars, aurora, sun or moon, clouds, lightning ----------
  function sky(W, H, GY, avoid) {
    const hour = hourNow(), rand = random(7), p = phase(hour);
    hero.dataset.phase = p;
    hero.dataset.weather = down().length ? 'storm' : 'clear';
    const day = hour >= 6 && hour < 19;
    const t = day ? (hour - 6) / 13 : ((hour + 5) % 24) / 11;
    let ox = W * (.12 + .76 * t);
    const oy = Math.max(150, GY * .6 - Math.sin(Math.PI * t) * GY * .46);
    // The sun and moon pass behind the sky, never behind the headline.
    if (ox > avoid.left - 50 && ox < avoid.right + 50 && oy > avoid.top - 50 && oy < avoid.bottom + 50) ox = Math.min(W - 70, avoid.right + 110);

    const stars = svg('g', { class: 'stars' });
    for (let i = 0; i < W / 7; i++) {
      stars.append(svg('circle', { cx: rand() * W, cy: rand() * GY * .8, r: rand() * 1.2 + .25, style: `animation-delay:${-rand() * 6}s;opacity:${.35 + rand() * .65}` }));
    }
    const curtain = (base, seed, from, to) => {
      const r = random(seed), pts = [];
      for (let x = -40; x <= W + 40; x += 36) pts.push([x, base + Math.sin(x / 210 + seed) * 34 + r() * 14]);
      const top = pts.map(([x, y]) => `${x},${y}`).join(' L');
      const bottom = pts.slice().reverse().map(([x, y]) => `${x},${y + 150 + r() * 40}`).join(' L');
      return svg('path', { d: `M${top} L${bottom} Z`, fill: `url(#${from})`, class: `curtain ${to}` });
    };
    const orb = svg('g', { class: day ? 'sun' : 'moon' },
      svg('circle', { class: 'halo', cx: ox, cy: oy, r: day ? 150 : 110, fill: `url(#${day ? 'sunglow' : 'moonglow'})` }),
      svg('circle', { class: 'disc', cx: ox, cy: oy, r: day ? 30 : 24 }),
      !day && [svg('circle', { class: 'crater', cx: ox - 7, cy: oy - 5, r: 5 }), svg('circle', { class: 'crater', cx: ox + 8, cy: oy + 6, r: 3.5 }), svg('circle', { class: 'crater', cx: ox + 4, cy: oy - 11, r: 2.5 })]);
    const clouds = svg('g', { class: 'clouds' });
    for (let i = 0; i < 5; i++) {
      const cx = rand() * W, cy = GY * .14 + rand() * GY * .3, s = .7 + rand() * .9;
      clouds.append(svg('g', { class: 'cloud', style: `animation-duration:${90 + rand() * 80}s;animation-delay:${-rand() * 90}s` },
        svg('ellipse', { cx, cy, rx: 80 * s, ry: 14 * s }), svg('ellipse', { cx: cx + 30 * s, cy: cy - 12 * s, rx: 44 * s, ry: 16 * s }), svg('ellipse', { cx: cx - 28 * s, cy: cy - 6 * s, rx: 36 * s, ry: 13 * s })));
    }
    const linear = (id, ...stops) => svg('linearGradient', { id, x1: 0, y1: 0, x2: 0, y2: 1 }, ...stops.map(([o, c, a]) => svg('stop', { offset: o, 'stop-color': c, 'stop-opacity': a })));
    const radial = (id, color) => svg('radialGradient', { id }, svg('stop', { offset: 0, 'stop-color': color, 'stop-opacity': .75 }), svg('stop', { offset: 1, 'stop-color': color, 'stop-opacity': 0 }));
    return svg('svg', { width: W, height: H, viewBox: `0 0 ${W} ${H}`, 'aria-hidden': 'true' },
      svg('defs', {}, radial('sunglow', '#ffd98a'), radial('moonglow', '#b9b6ff'),
        linearGradient2('aur1', '#34f5c5', '#7c5cff'), linearGradient2('aur2', '#5cd1ff', '#c05cff')),
      svg('g', { class: 'par stars-l' }, stars, svg('line', { class: 'meteor', x1: W * .66, y1: 70, x2: W * .66 + 90, y2: 120 })),
      svg('g', { class: 'par aurora-l' }, svg('g', { class: 'aurora' }, curtain(GY * .34, 2, 'aur1', 'a'), curtain(GY * .24, 5, 'aur2', 'b'))),
      svg('g', { class: 'par orb-l' }, orb),
      svg('g', { class: 'par clouds-l' }, clouds),
      svg('rect', { class: 'flash', width: W, height: H }));
  }
  const linearGradient2 = (id, a, b) => svg('linearGradient', { id, x1: 0, y1: 0, x2: 0, y2: 1 },
    svg('stop', { offset: 0, 'stop-color': a, 'stop-opacity': 0 }), svg('stop', { offset: .45, 'stop-color': a, 'stop-opacity': .55 }), svg('stop', { offset: .8, 'stop-color': b, 'stop-opacity': .22 }), svg('stop', { offset: 1, 'stop-color': b, 'stop-opacity': 0 }));

  // ---------- Geometry ----------
  // A box seen from the front-right: front face, right side and top.
  function box(x, top, w, h, d, cls, front) {
    return [
      svg('polygon', { class: `${cls} side`, points: `${x + w},${top} ${x + w + d},${top - d * K} ${x + w + d},${top + h - d * K} ${x + w},${top + h}` }),
      svg('polygon', { class: `${cls} topface`, points: `${x},${top} ${x + w},${top} ${x + w + d},${top - d * K} ${x + d},${top - d * K}` }),
      svg('rect', { class: `${cls} plane`, x, y: top, width: w, height: h, style: front ? `fill:url(#${front})` : undefined }),
    ];
  }

  // Distant rooftops, hazy and slow to move.
  function skyline(W, GY, name, seed, low, high, dots) {
    const r = random(seed);
    let d = `M-60 ${GY}`;
    const lights = svg('g', { class: `${name}-lights` });
    for (let at = -60; at < W + 60;) {
      const w = 24 + r() * 56, top = GY - (low + r() * (high - low));
      d += ` L${at} ${top} L${at + w} ${top}`;
      for (let n = 0; n < dots * w / 60; n++) lights.append(svg('rect', { x: at + 4 + r() * (w - 9), y: top + 8 + r() * (GY - top - 18), width: 2.2, height: 2.6, class: r() > .5 ? 'on' : '' }));
      if (r() > .86) lights.append(svg('circle', { class: 'blink', cx: at + w / 2, cy: top - 6, r: 1.6, style: `animation-delay:${-r() * 3}s` }));
      at += w;
    }
    return svg('g', { class: `par ${name}-l` }, svg('path', { class: `${name} silhouette`, d: `${d} L${W + 60} ${GY} Z` }), lights);
  }

  // ---------- A service tower ----------
  function tower(service, i, x, w, h, GY, status, defs, extras) {
    const seed = hash(service.name), rand = random(seed);
    const d = Math.round(w * .34), top = GY - h;
    const up = status ? status.up : null;
    const body = svg(service.href ? 'a' : 'g', {
      class: `building ${up === null ? 'unknown' : up ? 'up' : 'down'}`,
      href: service.href || undefined, tabindex: -1, 'aria-hidden': 'true',
      style: `--brand:${service.brand};--i:${i}`,
    });
    defs.append(svg('linearGradient', { id: `face${i}`, x1: 0, y1: 0, x2: 0, y2: 1, style: `--brand:${service.brand}` },
      svg('stop', { offset: 0, class: 'face-a' }), svg('stop', { offset: 1, class: 'face-b' })));
    body.append(...box(x, top, w, h, d, 'wall', `face${i}`));

    // Windows on the front, then on the receding side.
    const cols = Math.max(2, Math.floor((w - 14) / 15)), gx = (w - 14) / cols;
    const rows = [];
    for (let y = top + 24; y < GY - 30; y += 17) rows.push(y);
    const lightsOn = hero.dataset.phase === 'day' ? .45 : .72;
    const windows = svg('g', { class: 'windows' });
    for (const y of rows) for (let c = 0; c < cols; c++) {
      const lit = rand() < lightsOn, accent = rand() > .82;
      windows.append(svg('rect', { class: `win${lit ? ' on' : ''}${lit && accent ? ' accent' : ''}${rand() > .94 ? ' flicker' : ''}`, x: x + 7 + c * gx + (gx - 8) / 2, y, width: 8, height: 9, rx: 1.5 }));
    }
    body.append(windows);
    const side = svg('g', { class: 'windows side-windows', transform: `translate(${x + w} ${top}) skewY(${Math.atan(K) * 180 / Math.PI})` });
    for (const y of rows) for (let c = 0; c < 2; c++) side.append(svg('rect', { class: `win${rand() < lightsOn ? ' on' : ''}`, x: 4 + c * (d - 4) / 2, y: y - top, width: Math.max(4, (d - 12) / 2), height: 9, rx: 1 }));
    body.append(side);

    // Rooftop: one of four crowns.
    const roof = seed % 4;
    let roofH = 10;
    if (roof === 0) body.append(...box(x + w * .12, top - 10, w * .4, 10, d * .5, 'crown'));
    if (roof === 1) { roofH = 26; body.append(...box(x + w * .15, top - 26, w * .68, 26, d * .6, 'crown')); }
    if (roof === 2) { roofH = 52; body.append(svg('line', { class: 'mast', x1: x + w / 2 + d / 2, y1: top - d * K / 2, x2: x + w / 2 + d / 2, y2: top - 52 }), svg('circle', { class: 'beacon', cx: x + w / 2 + d / 2, cy: top - 54, r: 3 })); }
    if (roof === 3) { roofH = 22; body.append(svg('line', { class: 'mast', x1: x + w * .3, y1: top, x2: x + w * .3, y2: top - 20 }), svg('line', { class: 'mast', x1: x + w * .7, y1: top, x2: x + w * .7, y2: top - 20 }), svg('ellipse', { class: 'crown tank', cx: x + w / 2, cy: top - 24, rx: w * .26, ry: 6 }), svg('rect', { class: 'crown tank', x: x + w / 2 - w * .26, y: top - 24, width: w * .52, height: 8 })); }

    // Neon trim, an entrance and the glow it throws on the street.
    body.append(
      svg('path', { class: 'neon', d: `M${x} ${top} L${x + w} ${top} L${x + w + d} ${top - d * K} M${x + w} ${top} L${x + w} ${GY}` }),
      svg('ellipse', { class: 'doorglow', cx: x + w / 2, cy: GY + 4, rx: w * .55, ry: 8 }),
      svg('rect', { class: 'door', x: x + w / 2 - 7, y: GY - 22, width: 14, height: 22, rx: 2 }));

    // Hologram, above the crown and not reflected in the street.
    const cx = x + w / 2 + d / 2, ry = top - roofH - d * K / 2, cy = ry - 62;
    defs.append(svg('linearGradient', { id: `beam${i}`, x1: 0, y1: 1, x2: 0, y2: 0, style: `--brand:${service.brand}` }, svg('stop', { offset: 0, class: 'beam-a' }), svg('stop', { offset: 1, class: 'beam-b' })));
    const holo = svg('g', { class: `holo ${up === false ? 'off' : ''}`, style: `--brand:${service.brand};--i:${i}` },
      svg('path', { class: 'beam', d: `M${cx - 15} ${ry} L${cx - 9} ${cy + 20} L${cx + 9} ${cy + 20} L${cx + 15} ${ry} Z`, fill: `url(#beam${i})` }),
      svg('ellipse', { class: 'ring', cx, cy: ry, rx: 22, ry: 6 }),
      svg('g', { class: 'bob' },
        svg('circle', { class: 'disc', cx, cy, r: 21 }),
        service.icon ? svg('image', { href: service.icon, x: cx - 12, y: cy - 12, width: 24, height: 24 }) : svg('text', { class: 'initial', x: cx, y: cy + 6 }, service.initial || '?')));
    if (up === false) {
      const storm = svg('g', { class: 'storm' },
        svg('ellipse', { class: 'dark', cx, cy: cy - 40, rx: 46, ry: 13 }), svg('ellipse', { class: 'dark', cx: cx + 22, cy: cy - 48, rx: 26, ry: 12 }), svg('ellipse', { class: 'dark', cx: cx - 22, cy: cy - 46, rx: 24, ry: 11 }));
      for (let n = 0; n < 16; n++) {
        const rx = cx - 34 + rand() * 68;
        storm.append(svg('line', { class: 'drop', x1: rx, y1: cy - 34, x2: rx - 3, y2: cy - 22, style: `--fall:${GY - cy + 30}px;animation-delay:${-rand() * 1.2}s;animation-duration:${.7 + rand() * .5}s` }));
      }
      holo.append(storm, svg('text', { class: 'offline', x: cx, y: cy + 40 }, 'OFFLINE'));
    }
    if (service.app === 'audiobookshelf') {
      holo.append(svg('g', { class: 'tunes' }, ...['♪', '♫', '♪'].map((note, n) => svg('text', { class: 'tune', x: cx - 22 + n * 22, y: cy - 26, style: `animation-delay:${-n * 1.1}s` }, note))));
    }

    // The name and last answer time sit under the road.
    const label = svg('g', { class: 'label' },
      svg('text', { class: 'name', x: x + w / 2 + d / 2, y: GY + 58 + (i % 2) * 22 }, service.name),
      svg('text', { class: 'ms', 'data-name': service.name, x: x + w / 2 + d / 2, y: GY + 71 + (i % 2) * 22 }, status ? (status.up ? `${status.ms} ms` : 'offline') : ''));

    body.addEventListener('pointerenter', () => {
      const box = body.getBoundingClientRect(), outer = hero.getBoundingClientRect();
      tip.replaceChildren(el('b', {}, service.name), el('span', {}, up === null ? 'Checking' : up ? `Online · ${status.ms} ms` : 'Not answering'), el('small', {}, service.href ? 'Click to open' : 'Local only'));
      tip.hidden = false;
      const half = tip.offsetWidth / 2;
      tip.style.left = `${Math.max(half + 8, Math.min(outer.width - half - 8, box.left + box.width / 2 - outer.left))}px`;
      tip.style.top = `${Math.max(8, box.top - outer.top - tip.offsetHeight - 70)}px`;
    });
    body.addEventListener('pointerleave', () => { tip.hidden = true; });
    extras.holos.append(holo);
    extras.labels.append(label);
    return body;
  }

  // The server: a dark tower whose lit bars are the CPU cores.
  function serverTower(x, w, h, GY, extras, defs) {
    const d = Math.round(w * .34), top = GY - h;
    defs.append(svg('linearGradient', { id: 'faceServer', x1: 0, y1: 0, x2: 0, y2: 1 }, svg('stop', { offset: 0, class: 'server-a' }), svg('stop', { offset: 1, class: 'server-b' })));
    const g = svg('g', { class: 'building server', style: '--brand:var(--accent)' },
      ...box(x, top, w, h, d, 'wall', 'faceServer'), svg('g', { class: 'leds' }),
      svg('path', { class: 'neon', d: `M${x} ${top} L${x + w} ${top} L${x + w + d} ${top - d * K} M${x + w} ${top} L${x + w} ${GY}` }),
      svg('line', { class: 'mast', x1: x + w / 2 + d / 2, y1: top - d * K / 2, x2: x + w / 2 + d / 2, y2: top - 44 }),
      svg('g', { class: 'rings' }),
      svg('circle', { class: 'beacon live', cx: x + w / 2 + d / 2, cy: top - 46, r: 3.4 }));
    g.dataset.x = x; g.dataset.w = w; g.dataset.top = top; g.dataset.gy = GY;
    g.addEventListener('click', () => document.querySelector('[data-widget="system"]')?.scrollIntoView({ behavior: calm.matches ? 'auto' : 'smooth', block: 'center' }));
    g.style.cursor = 'pointer';
    extras.labels.append(svg('g', { class: 'label' }, svg('text', { class: 'name', x: x + w / 2 + d / 2, y: GY + 58 }, 'Server'), svg('text', { class: 'ms server-load', x: x + w / 2 + d / 2, y: GY + 71 }, '')));
    return g;
  }

  const coreBars = g => {
    const x = +g.dataset.x, w = +g.dataset.w, top = +g.dataset.top, GY = +g.dataset.gy;
    const n = Math.max(6, Math.min(16, state.cores.length || 8)), room = GY - top - 40, step = Math.min(14, room / n);
    return Array.from({ length: n }, (_, i) => svg('g', { class: 'core', 'data-i': i },
      svg('rect', { class: 'bay', x: x + 9, y: top + 22 + i * step, width: w - 18, height: 5, rx: 2.5 }),
      svg('rect', { class: 'fillbar', x: x + 9, y: top + 22 + i * step, width: 0, height: 5, rx: 2.5 })));
  };
  const rings = g => {
    const x = +g.dataset.x, w = +g.dataset.w, top = +g.dataset.top, d = Math.round(w * .34);
    const count = Math.min(3, 1 + Math.round(Math.log10(state.rx / 1024 + 1)));
    return Array.from({ length: count }, (_, i) => svg('ellipse', { class: 'wave', cx: x + w / 2 + d / 2, cy: top - 46, rx: 8, ry: 3, style: `animation-delay:${-i * 1.4}s` }));
  };

  // Light trails: one lane for download, one for upload.
  const carCount = rate => Math.min(10, 1 + Math.max(0, Math.round(Math.log10(rate / 1024 + 1) * 2)));
  function traffic(W, GY) {
    const seconds = Math.max(6, W / 80);
    return [[state.rx, 'in', GY + 11], [state.tx, 'out', GY + 25]].flatMap(([rate, dir, y]) => {
      const n = carCount(rate);
      return Array.from({ length: n }, (_, i) => svg('g', { class: `car ${dir}`, style: `--road:${W + 160}px;animation-duration:${seconds}s;animation-delay:${-(i + (dir === 'out' ? .5 : 0)) * seconds / n}s` },
        svg('rect', { class: 'tail', x: dir === 'in' ? -90 : 0, y: y - 1, width: 90, height: 2.4, rx: 1.2, fill: `url(#tail-${dir})` }),
        svg('circle', { class: 'head', cx: dir === 'in' ? 0 : 90, cy: y, r: 2.6 })));
    });
  }

  // ---------- Drawing ----------
  let W = 0, H = 0, built = '', moving = {}, grown = false, redrawTimer;
  function draw() {
    if (!toggle.checked) return;
    H = hero.clientHeight;
    const viewW = hero.clientWidth;
    const GY = H - 150;
    const narrow = viewW < 700, count = services.length + 1;
    // Towers share the width, and only scroll sideways when they would get too thin.
    const gap = narrow ? 12 : 18;
    const tw = Math.max(narrow ? 46 : 52, Math.min(narrow ? 60 : 80, ((viewW - 48) / count - gap) / 1.34));
    W = Math.max(viewW, 48 + count * (tw * 1.34 + gap));

    // Towers may not rise into the headline or the sentence under it.
    const box0 = hero.getBoundingClientRect();
    const words = [...copy.children].map(e => e.getBoundingClientRect());
    const textLeft = Math.min(...words.map(r => r.left)) - box0.left - 30, textRight = Math.max(...words.map(r => r.right)) - box0.left + 10, textBottom = Math.max(...words.map(r => r.bottom)) - box0.top;
    const capHigh = GY * (narrow ? .3 : .44), capText = Math.max(70, GY - textBottom - 150);

    const slot = (W - 48) / count;
    const defs = svg('defs', {});
    const extras = { holos: svg('g', { class: 'holos' }), labels: svg('g', { class: 'labels' }) };
    const towers = svg('g', { class: 'towers', id: 'towers' });
    const bw = tw;
    const place = i => 24 + slot * (i + .5) - (bw + bw * .34) / 2;

    towers.append(serverTower(place(0), bw, Math.min(capHigh * .8, 150), GY, extras, defs));
    const nowStatus = Home.status || [];
    services.forEach((service, i) => {
      const x = place(i + 1), h0 = hash(service.name) % 1000 / 1000;
      const clash = x + bw * 1.34 > textLeft && x < textRight;
      const limit = clash ? Math.min(capText, capHigh) : capHigh;
      towers.append(tower(service, i, x, bw, Math.max(70, limit * (.6 + .4 * h0)), GY, nowStatus.find(s => s.name === service.name), defs, extras));
    });

    const reflectionMask = svg('mask', { id: 'wet', maskUnits: 'userSpaceOnUse', x: 0, y: GY, width: W, height: 150 },
      svg('rect', { x: 0, y: GY, width: W, height: 150, fill: 'url(#wetfade)' }));
    defs.append(
      svg('linearGradient', { id: 'wetfade', x1: 0, y1: 0, x2: 0, y2: 1 }, svg('stop', { offset: 0, 'stop-color': '#fff', 'stop-opacity': .55 }), svg('stop', { offset: 1, 'stop-color': '#fff', 'stop-opacity': 0 })),
      svg('linearGradient', { id: 'tail-in' }, svg('stop', { offset: 0, class: 'tail-in-a' }), svg('stop', { offset: 1, class: 'tail-in-b' })),
      svg('linearGradient', { id: 'tail-out' }, svg('stop', { offset: 0, class: 'tail-out-b' }), svg('stop', { offset: 1, class: 'tail-out-a' })),
      svg('linearGradient', { id: 'haze', x1: 0, y1: 0, x2: 0, y2: 1 }, svg('stop', { offset: 0, class: 'haze-a' }), svg('stop', { offset: 1, class: 'haze-b' })),
      svg('linearGradient', { id: 'road', x1: 0, y1: 0, x2: 0, y2: 1 }, svg('stop', { offset: 0, class: 'road-a' }), svg('stop', { offset: 1, class: 'road-b' })),
      reflectionMask);

    const picture = svg('svg', { class: grown ? undefined : 'intro', width: W, height: H, viewBox: `0 0 ${W} ${H}`, 'aria-hidden': 'true' },
      defs,
      skyline(W, GY, 'far', 11, GY * .1, GY * .3, 6), skyline(W, GY, 'mid', 23, GY * .1, GY * .22, 3),
      svg('rect', { class: 'haze', x: 0, y: GY - GY * .22, width: W, height: GY * .22 + 2, fill: 'url(#haze)' }),
      svg('rect', { class: 'ground', x: 0, y: GY, width: W, height: H - GY }),
      svg('rect', { class: 'road', x: 0, y: GY, width: W, height: 38, fill: 'url(#road)' }),
      svg('line', { class: 'lane', x1: 0, y1: GY + 18, x2: W, y2: GY + 18 }),
      svg('g', { class: 'reflection', mask: 'url(#wet)' }, svg('use', { href: '#towers', transform: `translate(0 ${GY * 2 + 6}) scale(1 -1)` })),
      towers, svg('g', { class: 'traffic' }), extras.holos, extras.labels);
    grown = true;
    city.replaceChildren(picture);
    skyBox.replaceChildren(sky(viewW, H, GY, { left: textLeft, right: textRight, top: Math.min(...words.map(r => r.top)) - box0.top, bottom: textBottom }));
    tip.hidden = true;
    moving = {};
    animate();
  }

  function animate() {
    const picture = city.firstElementChild;
    if (!picture) return;
    // A layer is replaced only when its shape changes, so motion is not restarted.
    const set = (selector, key, make) => {
      if (moving[selector] === key) return;
      moving[selector] = key;
      const target = picture.querySelector(selector);
      if (target) target.replaceChildren(...make(target));
    };
    const server = picture.querySelector('.server');
    const GY = server ? +server.dataset.gy : 0;
    set('.traffic', `${carCount(state.rx)}/${carCount(state.tx)}`, () => traffic(W, GY));
    if (server) {
      const coreCount = Math.max(6, Math.min(16, state.cores.length || 8));
      set('.server .leds', coreCount, () => coreBars(server));
      set('.server .rings', Math.min(3, 1 + Math.round(Math.log10(state.rx / 1024 + 1))), () => rings(server));
      const w = +server.dataset.w - 18;
      server.querySelectorAll('.core').forEach((core, i) => {
        const v = state.cores.length ? state.cores[Math.floor(i * state.cores.length / coreCount)] : 0;
        const bar = core.querySelector('.fillbar');
        bar.setAttribute('width', Math.max(2, w * v / 100).toFixed(1));
        bar.setAttribute('class', `fillbar${v > 85 ? ' hot' : v > 60 ? ' warm' : ''}`);
      });
      picture.querySelector('.server-load').textContent = state.cpu ? `${Math.round(state.cpu)}% CPU` : '';
    }
    for (const label of picture.querySelectorAll('.ms[data-name]')) {
      const s = Home.status?.find(x => x.name === label.dataset.name);
      if (s) label.textContent = s.up ? `${s.ms} ms` : 'offline';
    }
    picture.classList.toggle('playing', state.playing);
  }

  const refresh = () => {
    const next = JSON.stringify([Home.status?.map(s => s.up), phase(hourNow())]);
    if (next !== built) { built = next; draw(); } else animate();
  };

  const toggle = hero.querySelector('.scene-switch .switch');
  const apply = () => {
    hero.classList.toggle('closed', !toggle.checked);
    if (toggle.checked) draw(); else { city.replaceChildren(); skyBox.replaceChildren(); }
  };
  toggle.checked = !store.get('scene-off');
  toggle.addEventListener('change', () => { store.set('scene-off', toggle.checked ? null : '1'); apply(); });

  Home.on('status', refresh);
  Home.on('server', v => { state.cpu = v?.cpu || 0; state.cores = v?.cores || []; state.rx = v?.rx || 0; state.tx = v?.tx || 0; refresh(); });
  // Music rises while a book plays here or progress was saved in the last minutes.
  const sounding = () => state.dock || state.recent;
  Home.on('listening', data => {
    state.recent = !!data?.books.some(b => b.played && Date.now() - b.played < 5 * 60000);
    state.playing = sounding();
    refresh();
  });
  Home.on('playing', ({ playing }) => { state.dock = playing; state.playing = sounding(); refresh(); });

  let seen = 0, seenH = 0;
  new ResizeObserver(() => {
    if (Math.abs(hero.clientWidth - seen) < 2 && Math.abs(hero.clientHeight - seenH) < 2) return;
    seen = hero.clientWidth; seenH = hero.clientHeight;
    clearTimeout(redrawTimer);
    redrawTimer = setTimeout(draw, 90);
  }).observe(hero);
  // The headline wraps differently once the web fonts arrive.
  document.fonts?.ready.then(() => { clearTimeout(redrawTimer); redrawTimer = setTimeout(draw, 60); });
  setInterval(refresh, 60000);

  // The city leans a little toward the pointer.
  let frame = 0;
  hero.addEventListener('pointermove', event => {
    if (calm.matches || event.pointerType === 'touch' || frame) return;
    frame = requestAnimationFrame(() => {
      frame = 0;
      const box = hero.getBoundingClientRect();
      hero.style.setProperty('--px', ((event.clientX - box.left) / box.width - .5).toFixed(3));
      hero.style.setProperty('--py', ((event.clientY - box.top) / box.height - .5).toFixed(3));
    });
  });
  hero.addEventListener('pointerleave', () => { hero.style.setProperty('--px', 0); hero.style.setProperty('--py', 0); });
  apply();
})();
