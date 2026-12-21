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
  const store = { get: k => { try { return sessionStorage.getItem(k); } catch { return '1'; } }, set: k => { try { sessionStorage.setItem(k, '1'); } catch {} } };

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
        play(cell, [{ transform: 'scale(0)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...firm, delay: Math.floor(i / 7) * 9 + (i % 7) * 6, fill: 'backwards' })));
      once('petals', room.querySelector('.rhythm'), wheel => wheel.querySelectorAll('.petal').forEach((petal, i) =>
        play(petal, [{ transform: 'scale(.3)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...firm, delay: 150 + i * 45, fill: 'backwards' })));
      once('shelf', room.querySelector('.shelf'), shelf => [...shelf.children].forEach((book, i) =>
        play(book, [{ transform: 'translateY(-24px)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...firm, delay: 100 + Math.min(i, 30) * 25, fill: 'backwards' })));
      once('wrapped', room.querySelector('.wrapped'), card =>
        play(card, [{ transform: 'translateY(16px)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...firm, delay: 120, fill: 'backwards' }));
    };
    new MutationObserver(draw).observe(room, { childList: true });
    draw();
    // The year card flips over to the next fact.
    room.addEventListener('click', event => {
      const card = event.target.closest('.wrapped');
      if (!card) return;
      play(card, [{ transform: 'perspective(900px) rotateY(60deg)', opacity: .5 }, { transform: 'none', opacity: 1 }], firm);
      play(card.querySelector('strong'), [{ transform: 'scale(.6)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...bouncy, delay: 90, fill: 'backwards' });
    });
    return;
  }

  // ================= Home =================
  const grid = document.querySelector('.apps');
  if (!grid) return;
  const apps = [...grid.querySelectorAll('.app')];
  const say = document.getElementById('say');
  const centre = node => { const r = node.getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; };
  const el = (tag, attrs = {}, ...kids) => { const n = document.createElement(tag); for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v); n.append(...kids); return n; };
  const entering = !store.get('glance-entered') && performance.getEntriesByType('navigation')[0]?.type !== 'back_forward';
  store.set('glance-entered');

  // ---------- Arrival: a quick settle, once a session ----------
  if (entering) {
    const placed = apps.map(app => ({ app, at: app.getBoundingClientRect() })).sort((a, b) => (a.at.top + a.at.left * .5) - (b.at.top + b.at.left * .5));
    placed.forEach(({ app }, i) => play(app, [{ transform: 'translateY(14px)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...firm, delay: 40 + Math.min(i * 22, 360), fill: 'backwards' }));
    play(say, [{ transform: 'translateY(8px)', opacity: 0 }, { transform: 'none', opacity: 1 }], { ...firm, fill: 'backwards' });
  }

  // ---------- A new sentence slides in ----------
  let sentence = say.textContent;
  new MutationObserver(() => {
    if (say.textContent === sentence) return;
    sentence = say.textContent;
    play(say, [{ transform: 'translateY(10px)', opacity: 0 }, { transform: 'none', opacity: 1 }], firm);
  }).observe(say, { childList: true, characterData: true, subtree: true });

  // ---------- Numbers roll from the old value to the new one ----------
  const counts = new Map();
  const number = text => /^[\d,]+$/.test(text) ? Number(text.replaceAll(',', '')) : NaN;
  function roll(node, from, to) {
    const final = node.textContent, start = performance.now(), time = 900;
    const frame = now => {
      const p = Math.min(1, (now - start) / time), eased = 1 - 2 ** (-10 * p);
      node.textContent = p < 1 ? Math.round(from + (to - from) * eased).toLocaleString('en-US') : final;
      if (p < 1 && node.isConnected) requestAnimationFrame(frame);
    };
    requestAnimationFrame(frame);
  }
  for (const big of grid.querySelectorAll('.big')) counts.set(big.closest('.app'), number(big.textContent));

  // ---------- Tiles change: colour pours from the logo ----------
  const stateOf = app => app.classList.contains('down') ? 'down' : app.classList.contains('starting') ? 'starting' : 'ok';
  const states = new Map(apps.map(app => [app, stateOf(app)]));
  const colourAs = (app, state) => {
    const had = stateOf(app);
    app.classList.toggle('down', state === 'down');
    app.classList.toggle('starting', state === 'starting');
    const look = getComputedStyle(app), colour = `${look.backgroundImage === 'none' ? '' : look.backgroundImage + ', '}${look.backgroundColor}`;
    app.classList.toggle('down', had === 'down');
    app.classList.toggle('starting', had === 'starting');
    return colour;
  };
  function flood(app, from) {
    const tile = app.getBoundingClientRect(), logo = (app.querySelector('.logo') || app).getBoundingClientRect();
    const fx = logo.left - tile.left + logo.width / 2, fy = logo.top - tile.top + logo.height / 2;
    const reach = Math.hypot(Math.max(fx, tile.width - fx), Math.max(fy, tile.height - fy)) + 2;
    const old = el('span', { class: 'was', 'aria-hidden': 'true' });
    old.style.background = from;
    app.prepend(old);
    const pour = play(old, [
      { clipPath: `circle(${reach}px at ${fx}px ${fy}px)` },
      { clipPath: `circle(0px at ${fx}px ${fy}px)` },
    ], { duration: 600, easing: 'cubic-bezier(.4, 0, .2, 1)', fill: 'forwards' });
    // The old colour drains back into the logo as the new one shows from under it.
    old.style.clipPath = `circle(${reach}px at ${fx}px ${fy}px)`;
    pour ? pour.finished.then(() => old.remove(), () => old.remove()) : old.remove();
  }
  const watch = new MutationObserver(records => {
    for (const app of new Set(records.map(r => r.target))) {
      const was = states.get(app), now = stateOf(app);
      if (!was || was === now) continue;
      states.set(app, now);
      const from = colourAs(app, was);
      if (from !== colourAs(app, now)) flood(app, from);
      if (now === 'down') play(app, [{ translate: '0' }, { translate: '-5px' }, { translate: '4px' }, { translate: '-2px' }, { translate: '0' }], { duration: 380, easing: 'ease-out' });
      else if (now === 'ok') {
        play(app, [{ scale: .94 }, { scale: 1 }], bouncy);
        play(app, [{ boxShadow: '0 0 0 0 rgb(95 212 154 / .7)' }, { boxShadow: '0 0 0 14px rgb(95 212 154 / 0)' }], { duration: 900, easing: 'ease-out' });
      }
    }
    watch.takeRecords();
  });
  for (const app of apps) watch.observe(app, { attributes: true, attributeFilter: ['class'] });

  // New things inside a tile: numbers roll, bars fill, pictures fade in.
  new MutationObserver(records => {
    for (const r of records) for (const node of r.addedNodes) {
      if (node.nodeType !== 1) continue;
      const app = node.closest('.app');
      if (node.matches('.big')) {
        const n = number(node.textContent), was = counts.get(app);
        counts.set(app, n);
        if (n >= 0 && was >= 0 && n !== was) roll(node, was, n);
        else if (!entering) play(node, [{ opacity: 0 }, { opacity: 1 }], { duration: 300 });
      }
      if (node.matches('.open > .bar')) play(node.firstChild, [{ transform: 'scaleX(0)' }, { transform: 'none' }], { ...firm, duration: 800 });
      if (node.matches('.photo, .backdrop')) {
        node.style.opacity = 0;
        node.addEventListener('load', () => play(node, [{ opacity: 0 }, { opacity: 1 }], { duration: 500, easing: 'ease-out', fill: 'forwards' }), { once: true });
        if (node.complete) play(node, [{ opacity: 0 }, { opacity: 1 }], { duration: 1, fill: 'forwards' });
      }
    }
  }).observe(grid, { childList: true, subtree: true });

  // ---------- Holding a tile presses it in until the details open ----------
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

  // ---------- Opening an app: its tile grows to fill the screen ----------
  function launch(app, href) {
    const tile = app.getBoundingClientRect(), look = getComputedStyle(app);
    const logo = app.querySelector('.logo img, .logo b');
    const splash = el('div', { class: 'launch', 'aria-hidden': 'true' });
    splash.style.backgroundColor = look.backgroundColor;
    splash.style.backgroundImage = look.backgroundImage.replace(/130% 100% at 0% 0%/, '120% 90% at 50% 40%');
    splash.style.color = look.color;
    const mark = logo ? logo.cloneNode(true) : el('span');
    mark.classList.add('mark-big');
    splash.append(mark, el('span', { class: 'label' }, app.dataset.name));
    document.body.append(splash);
    const w = innerWidth, h = innerHeight, radius = parseFloat(look.borderTopLeftRadius) || 18;
    play(splash, [
      { clipPath: `inset(${tile.top}px ${w - tile.right}px ${h - tile.bottom}px ${tile.left}px round ${radius}px)` },
      { clipPath: `inset(0 0 0 0 round 0px)` },
    ], { duration: 460, easing: 'cubic-bezier(.3, 0, .1, 1)', fill: 'forwards' });
    if (logo) {
      const at = logo.getBoundingClientRect(), cx = w / 2, cy = h / 2 - 22;
      play(mark, [
        { transform: `translate(${at.left + at.width / 2 - cx}px, ${at.top + at.height / 2 - cy}px) scale(${at.width / 104})` },
        { transform: 'none' },
      ], { duration: 520, easing: 'cubic-bezier(.3, 0, .1, 1)', fill: 'forwards' });
    }
    play(splash.querySelector('.label'), [{ opacity: 0, transform: 'translateY(8px)' }, { opacity: 1, transform: 'none' }], { duration: 260, delay: 260, fill: 'backwards' });
    setTimeout(() => location.assign(href), 300);
    setTimeout(() => splash.remove(), 7000); // a download, or a link that never loads
  }
  document.addEventListener('click', event => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const link = event.target.closest('.app[data-name] a.open[href]');
    if (!link || new URL(link.href, location.href).origin === location.origin) return; // same site: the browser morphs it
    event.preventDefault();
    launch(link.closest('.app'), link.href);
  });
  addEventListener('pageshow', event => { if (event.persisted) document.querySelectorAll('.launch').forEach(n => n.remove()); });
})();
