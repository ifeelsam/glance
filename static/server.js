// The server room (CPU, memory, disks, network) and the container memory map.
(() => {
  const { el, svg, bytes } = Home;
  const level = percent => percent >= 90 ? 'critical' : percent >= 75 ? 'high' : 'ok';
  const warning = percent => ({ ok: '', high: '▲ High · ', critical: '▲ Critical · ' })[level(percent)];

  function gauge(label, percent, detail) {
    const length = Math.PI * 80; // a half circle of radius 40, doubled stroke space
    const half = Math.PI * 42;
    const arc = 'M8,52 A42,42 0 0 1 92,52';
    return el('div', { class: 'gauge', 'data-level': level(percent), role: 'img', 'aria-label': `${label} ${Math.round(percent)}%. ${detail}` },
      svg('svg', { viewBox: '0 0 100 58', 'aria-hidden': 'true' },
        svg('path', { class: 'track', d: arc }),
        svg('path', { class: 'fill', d: arc, 'stroke-dasharray': `${(half * Math.min(100, percent) / 100).toFixed(1)} ${length}` }),
        svg('text', { x: 50, y: 48 }, `${Math.round(percent)}%`)),
      el('b', {}, label), el('p', { class: 'caption' }, warning(percent) + detail));
  }

  // One LED column per core.
  function equaliser(cores) {
    const caption = el('p', { class: 'caption' }, `${cores.length} cores`);
    return el('div', {}, caption, el('div', { class: 'eq' }, ...cores.map((c, i) => {
      const column = el('span', { role: 'img', tabindex: 0, 'aria-label': `Core ${i + 1}: ${Math.round(c)}%` });
      for (let led = 11; led >= 0; led--) column.append(el('i', { class: c > led * 100 / 12 + 1 ? `on ${led > 9 ? 'hot' : led > 7 ? 'warm' : ''}` : '' }));
      for (const on of ['pointerenter', 'focus']) column.addEventListener(on, () => { caption.textContent = `Core ${i + 1} · ${Math.round(c)}%`; });
      for (const off of ['pointerleave', 'blur']) column.addEventListener(off, () => { caption.textContent = `${cores.length} cores`; });
      return column;
    })));
  }

  // One small chart per direction, each with its own scale and label.
  function trace(label, history, series) {
    const width = 240, height = 46, peak = Math.max(1024, ...history);
    const x = i => history.length < 2 ? 0 : i * width / (history.length - 1);
    const points = history.map((v, i) => `${x(i).toFixed(1)},${(height - 2 - v / peak * (height - 4)).toFixed(1)}`);
    if (points.length === 1) points.push(`${width},${points[0].split(',')[1]}`);
    const text = () => `${label} ${bytes(history.at(-1))}/s · peak ${bytes(Math.max(...history))}/s`;
    const caption = el('p', { class: 'caption' }, text());
    const chart = svg('svg', { viewBox: `0 0 ${width} ${height}`, preserveAspectRatio: 'none', role: 'img', 'aria-label': text() },
      svg('path', { class: 'area', d: `M0,${height} L${points.join(' L')} L${width},${height}Z` }),
      svg('path', { class: 'line', d: `M${points.join(' L')}` }));
    chart.addEventListener('pointermove', event => {
      const box = chart.getBoundingClientRect();
      const i = Math.min(history.length - 1, Math.max(0, Math.round((event.clientX - box.left) / box.width * (history.length - 1))));
      caption.textContent = `${label} ${bytes(history[i])}/s · about ${(history.length - 1 - i) * 5}s ago`;
    });
    chart.addEventListener('pointerleave', () => { caption.textContent = text(); });
    return el('div', { class: `spark ${series}` }, caption, chart);
  }

  Home.render.server = (body, v, memory) => {
    memory.cpu = [...(memory.cpu || []), v.cpu].slice(-60);
    memory.rx = [...(memory.rx || []), v.rx].slice(-60);
    memory.tx = [...(memory.tx || []), v.tx].slice(-60);
    const up = v.uptime;
    const gauges = [
      gauge('CPU', v.cpu, v.load ? `load ${v.load.join(' ')}` : 'in use now'),
      gauge('Memory', v.memUsed / v.memTotal * 100, `${bytes(v.memUsed)} of ${bytes(v.memTotal)}`),
      ...v.disks.map(d => gauge(d.path === '/' ? 'Disk' : d.path, d.used / (d.total || 1) * 100, `${bytes(d.total - d.used)} free`)),
      v.swapTotal ? gauge('Swap', v.swapUsed / v.swapTotal * 100, `${bytes(v.swapUsed)} of ${bytes(v.swapTotal)}`) : null,
    ];
    const heat = v.temp >= 85 ? 'Hot' : v.temp >= 70 ? 'Warm' : 'Cool';
    body.replaceChildren(el('div', { class: 'rack' },
      el('div', { class: 'gauges' }, ...gauges),
      el('div', { class: 'stack' }, equaliser(v.cores), trace('CPU history', memory.cpu.map(c => c), 'cpu')),
      el('div', { class: 'stack' }, trace('↓ Download', memory.rx, 'rx'), trace('↑ Upload', memory.tx, 'tx')),
      el('dl', { class: 'tiles' },
        el('div', { class: 'tile' }, el('dt', {}, 'Uptime'), el('dd', {}, `${Math.floor(up / 86400)}d ${Math.floor(up % 86400 / 3600)}h`)),
        v.temp ? el('div', { class: 'tile' }, el('dt', {}, `Hottest sensor · ${heat}`), el('dd', {}, `${Math.round(v.temp)}°C`)) : null)));
    // The CPU chart reads in percent, not bytes.
    const cpu = body.querySelector('.spark.cpu .caption');
    cpu.textContent = `CPU now ${Math.round(v.cpu)}% · peak ${Math.round(Math.max(...memory.cpu))}%`;
    body.querySelector('.spark.cpu svg').addEventListener('pointermove', () => { cpu.textContent = `CPU peak ${Math.round(Math.max(...memory.cpu))}% since opening`; });
    body.querySelector('.spark.cpu svg').addEventListener('pointerleave', () => { cpu.textContent = `CPU now ${Math.round(v.cpu)}% · peak ${Math.round(Math.max(...memory.cpu))}%`; });
  };

  // Treemap: split the list into two halves of similar weight, cut the longer
  // side in proportion, and repeat inside each half.
  function layout(items, x, y, w, h, out) {
    if (items.length === 1) return out.push({ item: items[0], x, y, w, h });
    const total = items.reduce((s, i) => s + i.bytes, 0);
    let sum = 0, cut = 0;
    while (cut < items.length - 1 && sum + items[cut].bytes / 2 < total / 2) sum += items[cut++].bytes;
    if (!cut) sum = items[cut++].bytes;
    const share = sum / (total || 1);
    if (w >= h) {
      layout(items.slice(0, cut), x, y, w * share, h, out);
      layout(items.slice(cut), x + w * share, y, w * (1 - share), h, out);
    } else {
      layout(items.slice(0, cut), x, y, w, h * share, out);
      layout(items.slice(cut), x, y + h * share, w, h * (1 - share), out);
    }
    return out;
  }

  Home.render.memory = (body, list) => {
    const items = list.filter(c => c.bytes > 0);
    if (!items.length) return body.replaceChildren(el('div', { class: 'note' }, 'No running containers reported.'));
    const total = items.reduce((s, i) => s + i.bytes, 0), biggest = items[0].bytes;
    const rest = `${bytes(total)} across ${items.length} containers · largest ${items[0].name}`;
    const caption = el('p', { class: 'caption' }, rest);
    // Lay out in the box's own shape so tiles stay close to square.
    const width = Math.max(280, body.clientWidth || 900), height = width < 600 ? 360 : 300;
    const map = el('div', { class: 'treemap' });
    map.style.height = `${height}px`;
    for (const { item, x, y, w, h } of layout(items, 0, 0, width, height, [])) {
      const text = `${item.name}: ${bytes(item.bytes)}, ${Math.round(item.bytes / total * 100)}%`;
      const tile = el('div', { role: 'img', tabindex: 0, 'aria-label': text, title: text },
        w > 66 && h > 38 ? el('b', {}, item.name) : null,
        w > 66 && h > 56 ? el('span', {}, bytes(item.bytes)) : null);
      Object.assign(tile.style, { left: `${x / width * 100}%`, top: `${y}px`, width: `${w / width * 100}%`, height: `${h}px` });
      // One hue, stronger for more memory.
      tile.style.setProperty('--weight', `${Math.round(14 + Math.sqrt(item.bytes / biggest) * 46)}%`);
      for (const on of ['pointerenter', 'focus']) tile.addEventListener(on, () => { caption.textContent = text; });
      for (const off of ['pointerleave', 'blur']) tile.addEventListener(off, () => { caption.textContent = rest; });
      map.append(tile);
    }
    body.replaceChildren(caption, map);
  };
})();
