// Motion. Everything here answers something that happened: a tap, an app going
// down or coming back, a number changing. Nothing loops while the page sits
// still, so an idle tab costs nothing. Reduce Motion turns all of it off.
(() => {
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  const root = document.documentElement;

  // A real spring, sampled into linear() so CSS and the Web Animations API can
  // both use it. Older browsers get an overshooting curve instead.
  const spring = (stiffness, damping) => {
    if (!CSS.supports('transition-timing-function', 'linear(0, 1)')) return { easing: 'cubic-bezier(.34, 1.4, .64, 1)', duration: 520 };
    let x = 0, v = 0, t = 0;
    const points = [], dt = 1 / 120;
    while (t < 2) {
      v += (-stiffness * (x - 1) - damping * v) * dt;
      x += v * dt;
      t += dt;
      points.push(x);
      if (t > .15 && Math.abs(x - 1) < .002 && Math.abs(v) < .02) break;
    }
    const step = Math.max(1, Math.round(points.length / 40));
    const kept = points.filter((_, i) => i % step === 0).map(n => +n.toFixed(3));
    return { easing: `linear(0, ${kept.join(', ')}, 1)`, duration: Math.round(t * 1000) };
  };
  const bouncy = spring(240, 16), firm = spring(380, 30);
  root.style.setProperty('--bouncy', bouncy.easing);
  root.style.setProperty('--bouncy-time', `${bouncy.duration}ms`);
  root.style.setProperty('--firm', firm.easing);
  root.style.setProperty('--firm-time', `${firm.duration}ms`);

  const play = (node, keyframes, options) => {
    try { return node.animate(keyframes, options); } catch { return null; }
  };
  try { CSS.registerProperty({ name: '--flood', syntax: '<length>', inherits: false, initialValue: '0px' }); } catch { /* already, or unsupported */ }
  const store = { get: k => { try { return sessionStorage.getItem(k); } catch { return '1'; } }, set: k => { try { sessionStorage.setItem(k, '1'); } catch {} } };

  // ---------- Confetti, shaped like the page's tiles ----------
  function burst(x, y, count = 36, power = 1) {
    const canvas = Object.assign(document.createElement('canvas'), { className: 'confetti' });
    canvas.setAttribute('aria-hidden', 'true');
    const dpr = Math.min(2, devicePixelRatio || 1), w = innerWidth, h = innerHeight;
    canvas.width = w * dpr;
    canvas.height = h * dpr;
    document.body.append(canvas);
    const ctx = canvas.getContext('2d');
    ctx.scale(dpr, dpr);
    const colours = ['#e6b877', '#93b9ff', '#bda9f8', '#9fd9bd', getComputedStyle(document.body).color];
    const bits = Array.from({ length: count }, (_, i) => {
      const angle = Math.random() * Math.PI * 2, speed = (3 + Math.random() * 7) * power;
      return { x, y, vx: Math.cos(angle) * speed, vy: Math.sin(angle) * speed - 5 * power, turn: Math.random() * 6, spin: (Math.random() - .5) * .35, size: 6 + Math.random() * 7, colour: colours[i % colours.length] };
    });
    const start = performance.now(), life = 1500;
    let last = start;
    const frame = now => {
      const dt = Math.min(3, (now - last) / 16.7), age = (now - start) / life;
      last = now;
      ctx.clearRect(0, 0, w, h);
      ctx.globalAlpha = Math.max(0, 1 - age * age);
      for (const b of bits) {
        b.vy += .32 * dt;
        b.vx *= .985 ** dt;
        b.x += b.vx * dt;
        b.y += b.vy * dt;
        b.turn += b.spin * dt;
        ctx.save();
        ctx.translate(b.x, b.y);
        ctx.rotate(b.turn);
        ctx.fillStyle = b.colour;
        ctx.beginPath();
        ctx.roundRect ? ctx.roundRect(-b.size / 2, -b.size * .4, b.size, b.size * .8, 2) : ctx.rect(-b.size / 2, -b.size * .4, b.size, b.size * .8);
        ctx.fill();
        ctx.restore();
      }
      if (age < 1) requestAnimationFrame(frame); else canvas.remove();
    };
    requestAnimationFrame(frame);
  }
  const centre = node => { const r = node.getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; };

  // ================= Listening room =================
  const room = document.getElementById('room');
  if (room) {
    const seen = new Set();
    let vinyl = null;
    const once = (name, node, run) => { if (node && !seen.has(name)) { seen.add(name); run(node); } };
    const draw = () => {
      once('track', room.querySelector('.track i'), bar => play(bar, [{ transform: 'scaleX(0)' }, { transform: 'none' }], { ...firm, duration: 900, delay: 250, fill: 'backwards' }));
      // The record slides out of its sleeve, and keeps its place if the page redraws.
      const disc = room.querySelector('.vinyl');
      if (disc && !disc.dataset.out) {
        disc.dataset.out = '1';
        const moving = vinyl?.playState === 'running' ? vinyl.currentTime : null;
        if (!seen.has('vinyl') || moving !== null) {
          seen.add('vinyl');
          vinyl = play(disc, [{ translate: '-62% 0' }, { translate: '0 0' }], { ...bouncy, duration: bouncy.duration * 1.6, delay: 200, fill: 'backwards' });
          if (vinyl && moving !== null) vinyl.currentTime = moving;
        }
      }
      once('heat', room.querySelector('.heat'), heat => [...heat.children].forEach((cell, i) =>
        play(cell, [{ transform: 'scale(0)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...bouncy, delay: Math.floor(i / 7) * 16 + (i % 7) * 10, fill: 'backwards' })));
      once('petals', room.querySelector('.rhythm'), wheel => wheel.querySelectorAll('.petal').forEach((petal, i) =>
        play(petal, [{ transform: 'scale(0) rotate(-40deg)' }, { transform: 'none' }], { ...bouncy, delay: 200 + i * 70, fill: 'backwards' })));
      once('shelf', room.querySelector('.shelf'), shelf => [...shelf.children].forEach((book, i) =>
        play(book, [{ transform: 'translateY(-70px) rotate(-6deg)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...bouncy, delay: 120 + Math.min(i, 30) * 30, fill: 'backwards' })));
      once('wrapped', room.querySelector('.wrapped'), card =>
        play(card, [{ transform: 'perspective(900px) rotateY(-70deg)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...bouncy, delay: 150, fill: 'backwards' }));
    };
    new MutationObserver(draw).observe(room, { childList: true });
    draw();
    // The year card flips over to the next fact.
    room.addEventListener('click', event => {
      const card = event.target.closest('.wrapped');
      if (!card) return;
      play(card, [{ transform: 'perspective(900px) rotateY(95deg)' }, { transform: 'none' }], bouncy);
      play(card.querySelector('strong'), [{ transform: 'scale(.6)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...bouncy, delay: 90, fill: 'backwards' });
    });
    return;
  }

  // ================= Home =================
  const grid = document.querySelector('.apps');
  if (!grid) return;
  const apps = [...grid.querySelectorAll('.app')];
  const say = document.getElementById('say');
  const entering = !store.get('glance-entered') && performance.getEntriesByType('navigation')[0]?.type !== 'back_forward';
  store.set('glance-entered');

  // ---------- The headline, one letter at a time ----------
  let headline = '';
  const sayWatch = new MutationObserver(() => letters(true));
  function letters(animate) {
    const text = say.textContent;
    if (say.querySelector('.sr')) return;
    // The page rewrites the sentence on every check; only a new one moves.
    if (text === headline) animate = false;
    const before = headline;
    headline = text;
    sayWatch.disconnect();
    const visible = el('span', { 'aria-hidden': 'true' });
    const glyphs = [];
    text.split(' ').forEach((word, i) => {
      if (i) visible.append(' ');
      const w = el('span', { class: 'word' });
      for (const c of word) { const g = el('span', { class: 'glyph' }, c); glyphs.push(g); w.append(g); }
      visible.append(w);
    });
    say.replaceChildren(el('span', { class: 'sr' }, text), visible);
    sayWatch.observe(say, { childList: true, characterData: true, subtree: true });
    if (!animate) return;
    glyphs.forEach((g, i) => play(g, [
      { transform: 'translateY(.55em) rotate(8deg) scale(.6)', opacity: 0, filter: 'blur(6px)' },
      { transform: 'none', opacity: 1, filter: 'blur(0)' },
    ], { ...bouncy, delay: Math.min(i * 22, 500), fill: 'backwards' }));
    if (/ down\.$/.test(text)) play(say, [{ translate: '0' }, { translate: '-8px' }, { translate: '7px' }, { translate: '-4px' }, { translate: '0' }], { duration: 420, delay: 200 });
    if (text === 'Everything is up.' && before && before !== text && !entering) setTimeout(() => burst(...centre(say), 90, 1.5), 250);
  }
  const el = (tag, attrs = {}, ...kids) => { const n = document.createElement(tag); for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v); n.append(...kids); return n; };
  letters(entering);

  // Pressing the headline when all is well makes the tiles do a wave.
  say.addEventListener('click', () => {
    if (headline !== 'Everything is up.') return;
    const [sx] = centre(say);
    for (const app of apps) {
      const [x, y] = centre(app);
      play(app, [{ translate: '0 0' }, { translate: '0 -18px' }, { translate: '0 0' }], { duration: 520, easing: 'cubic-bezier(.3, 0, .3, 1)', delay: Math.hypot(x - sx, y) * .45 });
    }
  });

  // ---------- Arrival: the tiles fall into place, once a session ----------
  if (entering) {
    const placed = apps.map(app => ({ app, at: app.getBoundingClientRect() })).sort((a, b) => (a.at.top + a.at.left * .6) - (b.at.top + b.at.left * .6));
    placed.forEach(({ app }, i) => play(app, [
      { transform: 'translateY(40px) scale(.8) rotate(-4deg)', opacity: 0 },
      { transform: 'none', opacity: 1 },
    ], { ...bouncy, delay: 120 + Math.min(i * 45, 700), fill: 'backwards' }));
    play(document.querySelector('.tools'), [{ transform: 'translateX(40px)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...bouncy, delay: 300, fill: 'backwards' });
  }

  // ---------- Numbers roll from the old value to the new one ----------
  const counts = new Map();
  const number = text => /^[\d,]+$/.test(text) ? Number(text.replaceAll(',', '')) : NaN;
  function roll(node, from, to) {
    const final = node.textContent, start = performance.now(), time = 1100;
    const frame = now => {
      const p = Math.min(1, (now - start) / time), eased = 1 - 2 ** (-10 * p);
      node.textContent = p < 1 ? Math.round(from + (to - from) * eased).toLocaleString('en-US') : final;
      if (p < 1 && node.isConnected) requestAnimationFrame(frame);
    };
    requestAnimationFrame(frame);
  }
  for (const big of grid.querySelectorAll('.big')) {
    const n = number(big.textContent), app = big.closest('.app');
    counts.set(app, n);
    if (entering && n > 0) roll(big, 0, n);
  }

  // ---------- Tiles change: flood, shake, pop and confetti ----------
  const stateOf = app => app.classList.contains('down') ? 'down' : app.classList.contains('starting') ? 'starting' : 'ok';
  const states = new Map(apps.map(app => [app, stateOf(app)]));
  const colourAs = (app, state) => {
    const had = stateOf(app);
    app.classList.toggle('down', state === 'down');
    app.classList.toggle('starting', state === 'starting');
    const colour = getComputedStyle(app).backgroundColor;
    app.classList.toggle('down', had === 'down');
    app.classList.toggle('starting', had === 'starting');
    return colour;
  };
  // The new colour pours out of the app's logo.
  function flood(app, from, to) {
    const tile = app.getBoundingClientRect(), logo = (app.querySelector('.logo') || app).getBoundingClientRect();
    const fx = logo.left - tile.left + logo.width / 2, fy = logo.top - tile.top + logo.height / 2;
    const reach = Math.hypot(Math.max(fx, tile.width - fx), Math.max(fy, tile.height - fy)) + 2;
    app.style.setProperty('--fx', `${fx}px`);
    app.style.setProperty('--fy', `${fy}px`);
    app.style.setProperty('--was', from);
    app.style.setProperty('--paint', to);
    app.classList.add('flood');
    const pour = play(app, [{ '--flood': '0px' }, { '--flood': `${reach}px` }], { duration: 700, easing: 'cubic-bezier(.2, .7, .2, 1)' });
    const done = () => app.classList.remove('flood');
    pour ? pour.finished.then(done, done) : done();
  }
  const watch = new MutationObserver(records => {
    for (const app of new Set(records.map(r => r.target))) {
      const was = states.get(app), now = stateOf(app);
      if (!was || was === now) continue;
      states.set(app, now);
      const from = colourAs(app, was), to = getComputedStyle(app).backgroundColor;
      if (from !== to) flood(app, from, to);
      if (now === 'down') {
        play(app, [{ translate: '0' }, { translate: '-9px', rotate: '-1.5deg' }, { translate: '8px', rotate: '1.5deg' }, { translate: '-5px', rotate: '-.5deg' }, { translate: '3px' }, { translate: '0', rotate: '0deg' }], { duration: 520, easing: 'ease-out' });
      } else {
        play(app, [{ scale: now === 'ok' ? .86 : .94 }, { scale: 1 }], bouncy);
        if (now === 'ok') burst(...centre(app), 40);
      }
    }
    watch.takeRecords();
  });
  for (const app of apps) watch.observe(app, { attributes: true, attributeFilter: ['class'] });

  // New things inside a tile: numbers roll, bars fill, photos and books slide in.
  new MutationObserver(records => {
    for (const r of records) for (const node of r.addedNodes) {
      if (node.nodeType !== 1) continue;
      const app = node.closest('.app');
      if (node.matches('.big')) {
        const n = number(node.textContent), was = counts.get(app);
        counts.set(app, n);
        if (n >= 0 && was >= 0 && n !== was) roll(node, was, n);
        else play(node, [{ transform: 'translateY(30%)', opacity: 0 }, { transform: 'none', opacity: 1 }], bouncy);
      }
      if (node.matches('.open > .bar')) play(node.firstChild, [{ transform: 'scaleX(0)' }, { transform: 'none' }], { ...firm, duration: 900 });
      if (node.matches('.photo')) play(node, [{ opacity: 0, transform: 'scale(1.3)' }, { opacity: 1, transform: 'scale(1.12)' }], { duration: 700, easing: 'ease-out' });
      if (node.matches('.book')) play(node, [{ transform: 'translateX(-24px)', opacity: 0 }, { transform: 'none', opacity: 1 }], bouncy);
    }
  }).observe(grid, { childList: true, subtree: true });

  // ---------- The server panel unfolds and its bars fill ----------
  const panel = document.getElementById('panel');
  new MutationObserver(() => {
    if (panel.hidden) return;
    play(panel, [{ clipPath: 'inset(0 0 100% 0 round 18px)', transform: 'translateY(-12px)' }, { clipPath: 'inset(0 0 0 0 round 18px)', transform: 'none' }], firm);
    panel.querySelectorAll('.bar i').forEach((bar, i) => play(bar, [{ transform: 'scaleX(0)' }, { transform: 'none' }], { ...bouncy, delay: 80 + i * 45, fill: 'backwards' }));
  }).observe(panel, { attributes: true, attributeFilter: ['hidden'] });

  // ---------- Tilt toward the pointer, with a glint ----------
  if (matchMedia('(hover: hover) and (pointer: fine)').matches) {
    let target = null, frame = 0, px = 0, py = 0;
    const rest = app => { if (app) { app.style.transform = ''; app.classList.remove('tilting'); } };
    const tilt = () => {
      frame = 0;
      if (!target) return;
      const r = target.getBoundingClientRect(), x = (px - r.left) / r.width, y = (py - r.top) / r.height;
      const strength = 340 / Math.max(r.width, r.height); // big tiles lean less
      target.style.transform = `perspective(800px) rotateX(${((.5 - y) * 10 * strength).toFixed(2)}deg) rotateY(${((x - .5) * 12 * strength).toFixed(2)}deg)`;
      target.style.setProperty('--gx', `${(x * 100).toFixed(1)}%`);
      target.style.setProperty('--gy', `${(y * 100).toFixed(1)}%`);
      target.classList.add('tilting');
    };
    grid.addEventListener('pointermove', event => {
      const app = event.target.closest('.app');
      if (app !== target) { rest(target); target = app; }
      px = event.clientX;
      py = event.clientY;
      frame ||= requestAnimationFrame(tilt);
    });
    grid.addEventListener('pointerleave', () => { rest(target); target = null; });
  }

  // ---------- Holding a tile presses it down until the details open ----------
  grid.addEventListener('pointerdown', event => {
    if (event.pointerType !== 'touch') return;
    const app = event.target.closest('.app[data-name]');
    if (!app) return;
    app.classList.add('holding');
    const up = () => {
      app.classList.remove('holding');
      for (const name of ['pointerup', 'pointercancel', 'pointerleave']) app.removeEventListener(name, up);
    };
    for (const name of ['pointerup', 'pointercancel', 'pointerleave']) app.addEventListener(name, up);
  });

  // ---------- Opening an app: the tile grows to fill the screen ----------
  function launch(app, href) {
    const tile = app.getBoundingClientRect(), look = getComputedStyle(app);
    const logo = app.querySelector('.logo img, .logo b'), name = app.dataset.name;
    const splash = el('div', { class: 'launch', 'aria-hidden': 'true' });
    splash.style.background = look.backgroundColor;
    splash.style.color = look.color;
    const mark = logo ? logo.cloneNode(true) : el('span');
    mark.classList.add('mark');
    splash.append(mark, el('span', { class: 'label' }, name));
    document.body.append(splash);
    const w = innerWidth, h = innerHeight, radius = parseFloat(look.borderTopLeftRadius) || 18;
    const from = `inset(${tile.top}px ${w - tile.right}px ${h - tile.bottom}px ${tile.left}px round ${radius}px)`;
    play(splash, [{ clipPath: from }, { clipPath: 'inset(0 0 0 0 round 0px)' }], { duration: 420, easing: 'cubic-bezier(.2, .8, .2, 1)', fill: 'forwards' });
    if (logo) {
      const at = logo.getBoundingClientRect(), [cx, cy] = [w / 2, h / 2 - 20];
      play(mark, [
        { transform: `translate(${at.left + at.width / 2 - cx}px, ${at.top + at.height / 2 - cy}px) scale(${at.width / 96})` },
        { transform: 'none' },
      ], { ...bouncy, fill: 'forwards' });
    }
    play(splash.querySelector('.label'), [{ opacity: 0, transform: 'translateY(10px)' }, { opacity: 1, transform: 'none' }], { duration: 300, delay: 220, fill: 'backwards' });
    setTimeout(() => location.assign(href), 240);
    setTimeout(() => splash.remove(), 7000); // a download, or a link that never loads
  }
  document.addEventListener('click', event => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const link = event.target.closest('.app a.open[href]');
    if (!link || new URL(link.href, location.href).origin === location.origin) return; // same site: the browser morphs it
    event.preventDefault();
    launch(link.closest('.app'), link.href);
  });
  addEventListener('pageshow', event => { if (event.persisted) document.querySelectorAll('.launch, .confetti').forEach(n => n.remove()); });
})();
