// The page's colours. They come from one hue, made into the greys, tiles and text
// the page uses, in OKLCH so the text keeps its contrast whatever the hue is:
//   - "auto" follows the background (a picture, gradient or colour you chose),
//   - a named palette, or a colour of your own,
//   - and Teal, the original look, when nothing is chosen.
// It runs before the page is drawn, from what was saved last time, so there is no
// flash of the wrong colours. Home.theme.refresh() redraws after a change.
(() => {
  const { store } = Home;
  const root = document.documentElement;

  // hue and chroma. Chroma is how colourful the greys are: about 0.045 is the original teal.
  const PRESETS = {
    ocean: [245, .05], violet: [295, .06], rose: [355, .055], amber: [70, .05], forest: [150, .045], graphite: [265, .009],
  };
  const NAMES = { auto: 'Match the background', teal: 'Teal', ocean: 'Ocean', violet: 'Violet', rose: 'Rose', amber: 'Amber', forest: 'Forest', graphite: 'Graphite', custom: 'Your colour' };

  // ---------- Colour maths (sRGB <-> OKLCH) ----------
  const lin = v => { v /= 255; return v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4; };
  const gamma = v => { v = Math.min(1, Math.max(0, v)); return 255 * (v <= .0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - .055); };
  const fromRgb = (r, g, b) => {
    const R = lin(r), G = lin(g), B = lin(b);
    const l = Math.cbrt(.4122214708 * R + .5363325363 * G + .0514459929 * B);
    const m = Math.cbrt(.2119034982 * R + .6806995451 * G + .1073969566 * B);
    const s = Math.cbrt(.0883024619 * R + .2817188376 * G + .6299787005 * B);
    const a = 1.9779984951 * l - 2.4285922050 * m + .4505937099 * s;
    const c = .0259040371 * l + .7827717662 * m - .8086757660 * s;
    return { L: .2104542553 * l + .7936177850 * m - .0040720468 * s, C: Math.hypot(a, c), h: (Math.atan2(c, a) * 180 / Math.PI + 360) % 360 };
  };
  const fromHex = hex => {
    const n = parseInt(/^#[0-9a-f]{6}$/i.test(hex) ? hex.slice(1) : '2b5560', 16);
    return fromRgb(n >> 16, (n >> 8) & 255, n & 255);
  };
  const toHex = (L, C, h) => {
    const a = C * Math.cos(h * Math.PI / 180), b = C * Math.sin(h * Math.PI / 180);
    const l = (L + .3963377774 * a + .2158037573 * b) ** 3, m = (L - .1055613458 * a - .0638541728 * b) ** 3, s = (L - .0894841775 * a - 1.2914855480 * b) ** 3;
    const rgb = [4.0767416621 * l - 3.3077115913 * m + .2309699292 * s, -1.2684380046 * l + 2.6097574011 * m - .3413193965 * s, -.0041960863 * l - .7034186147 * m + 1.7076147010 * s];
    return `#${rgb.map(v => Math.round(gamma(v)).toString(16).padStart(2, '0')).join('')}`;
  };
  const calm = c => Math.min(.07, Math.max(.012, c)); // never grey as stone, never loud

  // What a picture, gradient or colour says about the hue: a vivid-weighted average.
  const fromPixels = data => {
    let r = 0, g = 0, b = 0, total = 0;
    for (let i = 0; i < data.length; i += 4) {
      const weight = (Math.max(data[i], data[i + 1], data[i + 2]) - Math.min(data[i], data[i + 1], data[i + 2])) ** 2 + 40;
      r += data[i] * weight; g += data[i + 1] * weight; b += data[i + 2] * weight; total += weight;
    }
    const o = fromRgb(r / total, g / total, b / total);
    return [Math.round(o.h), +calm(o.C * .55).toFixed(3)];
  };
  const fromColour = hex => { const o = fromHex(hex); return [Math.round(o.h), +calm(o.C * .55).toFixed(3)]; };

  // ---------- The palette ----------
  // Tuned against the original teal: same lightness steps, any hue.
  function vars([h, c], glass) {
    const o = (L, k, alpha = 1, fixed) => `oklch(${L} ${(fixed ?? c * k).toFixed(4)} ${h}${alpha < 1 ? ` / ${alpha}` : ''})`;
    const ld = (light, dark) => `light-dark(${light}, ${dark})`;
    return {
      '--bg': ld(o(.891, .4), o(.30, .8)),
      '--tile': ld(o(.965, .16, glass ? .6 : 1), o(.378, 1, glass ? .5 : 1)),
      '--tile-up': ld(o(.99, .1, glass ? .78 : 1), o(.424, 1.1, glass ? .62 : 1)),
      '--field': ld(o(.965, .16, glass ? .7 : 1), o(.253, .7, glass ? .55 : 1)),
      '--text': ld(o(.267, .8), o(.964, 0, 1, .008)),
      '--dim': ld(o(.454, .8), o(.824, .55)),
      '--track': ld(o(.857, .4), o(.47, 1.05)),
      // The control center is a step quieter, with its own tokens built the same way.
      '--c-bg': ld(o(.936, .22), o(.246, .63)),
      '--c-tile': ld(o(.985, .1, glass ? .6 : 1), o(.292, .74, glass ? .5 : 1)),
      '--c-tile-up': ld(o(.995, .05, glass ? .8 : 1), o(.34, .85, glass ? .62 : 1)),
      '--c-field': ld(o(.894, .29, glass ? .7 : 1), o(.202, .49, glass ? .55 : 1)),
      '--c-track': ld(o(.88, .34), o(.392, .87)),
    };
  }

  const read = () => { try { return JSON.parse(store.get('bg')) || {}; } catch { return {}; } };
  const cached = () => { try { return JSON.parse(store.get('bg-hue')); } catch { return null; } };

  // The hue to use now, or null for the original colours.
  function choose(cfg) {
    const palette = cfg.palette || 'auto';
    if (palette === 'teal') return null;
    if (PRESETS[palette]) return PRESETS[palette];
    if (palette === 'custom') return fromColour(cfg.custom || '#4a7fb5');
    // auto: only when there is something to match
    if (cfg.source === 'solid') return fromColour(cfg.colour || '#2b5560');
    if (cfg.source === 'gradient') return fromColour(cfg.from || '#1e3c72');
    if (['upload', 'immich', 'unsplash'].includes(cfg.source)) { const k = cached(); return k && k.source === cfg.source ? [k.h, k.c] : null; }
    return null;
  }

  const KEYS = ['--bg', '--tile', '--tile-up', '--field', '--text', '--dim', '--track', '--c-bg', '--c-tile', '--c-tile-up', '--c-field', '--c-track'];
  function apply() {
    const cfg = read(), hc = choose(cfg);
    const glass = cfg.glass !== false && (cfg.source || 'default') !== 'default';
    document.body?.classList.toggle('glass', glass);
    root.style.colorScheme = cfg.scheme === 'light' || cfg.scheme === 'dark' ? cfg.scheme : '';
    for (const k of KEYS) root.style.removeProperty(k);
    if (hc) for (const [k, v] of Object.entries(vars(hc, glass))) root.style.setProperty(k, v);
    else if (glass) for (const [k, v] of Object.entries(vars([217, .045], true))) if (/^--(c-)?(tile|tile-up|field)$/.test(k)) root.style.setProperty(k, v);
    // The phone's address bar follows.
    const [h, c] = hc || [217, .045];
    for (const meta of document.querySelectorAll('meta[name="theme-color"]')) {
      const dark = meta.media.includes('dark');
      meta.content = hc ? toHex(dark ? .30 : .891, c * (dark ? .8 : .4), h) : (dark ? '#17323a' : '#cfdfde');
    }
  }

  Home.theme = {
    NAMES, PRESETS,
    // measured: the hue and chroma of the picture now shown, if there is one.
    refresh(measured, source) {
      if (measured) store.set('bg-hue', JSON.stringify({ h: measured[0], c: measured[1], source }));
      apply();
    },
    fromPixels, fromColour, toHex, swatch: name => { const [h, c] = PRESETS[name] || [217, .045]; return toHex(.30, c * .8, h); },
  };
  apply();
})();
