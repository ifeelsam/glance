// This device: pairing, passkeys and the Devices sheet. The control center calls
// Devices.call() for anything that changes something; it opens pairing or asks
// for the passkey when the server says it needs one, then tries again.
(() => {
  const { el, icon, span } = Home;
  const $ = id => document.getElementById(id);
  const listeners = [];
  let me = { paired: false };

  // ---------- Small helpers ----------
  const enc = buf => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  const dec = s => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0));
  const ago = t => { const s = Date.now() / 1000 - t; return s < 60 ? 'just now' : `${span(s)} ago`; };
  const day = t => new Date(t * 1000).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: new Date(t * 1000).getFullYear() === new Date().getFullYear() ? undefined : 'numeric' });

  function toast(text, kind = 'good') {
    const t = el('div', { class: `toast ${kind}` }, icon(kind === 'bad' ? 'close' : 'check'), el('span', {}, text));
    $('toasts').append(t);
    setTimeout(() => { t.classList.add('leaving'); setTimeout(() => t.remove(), 300); }, kind === 'bad' ? 7000 : 3500);
  }

  // reason reads the message out of a refusal, JSON or text.
  async function reason(res, fallback = 'Glance refused.') {
    if (!res) return 'Glance did not answer. Try again.';
    const text = await res.text().catch(() => '');
    try { return JSON.parse(text).message || fallback; } catch { return text.trim() || fallback; }
  }

  async function request(method, path, body) {
    const raw = body instanceof Blob; // a file goes up as it is
    return fetch(path, {
      method,
      headers: body === undefined || raw ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined || raw ? body : JSON.stringify(body),
    }).catch(() => null);
  }

  // guessName names a device from its browser, as a starting point.
  function guessName() {
    const ua = navigator.userAgent;
    const os = /iPhone/.test(ua) ? 'iPhone' : /iPad/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android phone'
      : /Mac OS X/.test(ua) ? (navigator.maxTouchPoints > 1 ? 'iPad' : 'Mac') : /Windows/.test(ua) ? 'Windows PC' : /CrOS/.test(ua) ? 'Chromebook' : /Linux/.test(ua) ? 'Linux PC' : 'This device';
    const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : '';
    return browser ? `${os}, ${browser}` : os;
  }

  // ---------- Who this device is ----------
  async function refreshMe() {
    const res = await fetch('/api/me', { cache: 'no-store' }).catch(() => null);
    if (!res?.ok) return me;
    const was = me.requests || 0;
    me = await res.json();
    if (me.requests > was && !$('devices').open) toast(me.requests === 1 ? 'A device is waiting to pair' : `${me.requests} devices are waiting to pair`);
    drawButton();
    listeners.forEach(f => f(me));
    return me;
  }

  function drawButton() {
    const b = $('device');
    if (!b) return;
    b.hidden = false;
    b.classList.toggle('solid', !me.paired);
    b.classList.toggle('checked', !!me.checkedUntil);
    const label = me.paired ? me.device.name : 'Pair this device';
    b.replaceChildren(icon(me.paired ? 'device' : 'lock'), el('span', { class: 'name' }, label),
      ...(me.requests ? [el('span', { class: 'count', 'aria-label': `${me.requests} waiting` }, String(me.requests))] : []));
    b.title = me.paired ? (me.checkedUntil ? 'Paired, passkey confirmed' : 'Paired') : 'Pair this device to control containers';
  }

  // ---------- Calls that may need pairing or the passkey ----------
  // call sends a request; when the server needs this device paired or the
  // passkey confirmed it takes care of that and tries once more. It returns the
  // response, or null when the person backed out.
  async function call(method, path, body) {
    let res = await request(method, path, body);
    if (res?.status !== 401) return res;
    const why = await res.clone().json().catch(() => ({}));
    if (why.need === 'pair') {
      if (!(await pair(why.message))) return null;
    } else if (why.need === 'passkey') {
      if (!(await confirmPasskey())) return null;
    } else return res;
    return request(method, path, body);
  }

  // ensurePaired is for things that need a paired device before asking anything.
  async function ensurePaired() { return me.paired || pair(); }

  // ---------- Passkeys ----------
  const supported = () => !!window.PublicKeyCredential;

  async function confirmPasskey() {
    if (!supported()) { toast('This browser cannot use passkeys.', 'bad'); return false; }
    const o = await request('POST', '/api/passkeys/options', { purpose: 'check' });
    if (!o?.ok) { toast(await reason(o), 'bad'); return false; }
    const opts = await o.json();
    let cred;
    try {
      cred = await navigator.credentials.get({ publicKey: {
        challenge: dec(opts.challenge), rpId: opts.rpId, userVerification: 'required', timeout: 60000,
        allowCredentials: opts.allow.map(id => ({ type: 'public-key', id: dec(id) })),
      } });
    } catch (error) {
      toast(error.name === 'NotAllowedError' ? 'Passkey check cancelled' : `Passkey check failed: ${error.message}`, 'bad');
      return false;
    }
    const r = cred.response;
    const res = await request('POST', '/api/passkeys/check', { id: cred.id, clientData: enc(r.clientDataJSON), authData: enc(r.authenticatorData), signature: enc(r.signature) });
    if (!res?.ok) { toast(await reason(res), 'bad'); return false; }
    toast('Confirmed. Glance won’t ask again for 10 minutes.');
    await refreshMe();
    return true;
  }

  async function addPasskey() {
    if (!supported()) { toast('This browser cannot make passkeys.', 'bad'); return false; }
    const o = await request('POST', '/api/passkeys/options', { purpose: 'add' });
    if (!o?.ok) { toast(await reason(o), 'bad'); return false; }
    const opts = await o.json();
    let cred;
    try {
      cred = await navigator.credentials.create({ publicKey: {
        challenge: dec(opts.challenge), rp: opts.rp, timeout: 60000, attestation: 'none',
        user: { id: dec(opts.user.id), name: opts.user.name, displayName: opts.user.displayName },
        pubKeyCredParams: [-7, -8, -257].map(alg => ({ type: 'public-key', alg })),
        authenticatorSelection: { userVerification: 'required', residentKey: 'preferred' },
        excludeCredentials: opts.exclude.map(id => ({ type: 'public-key', id: dec(id) })),
      } });
    } catch (error) {
      toast(error.name === 'InvalidStateError' ? 'This passkey is already added.' : error.name === 'NotAllowedError' ? 'No passkey was made' : `Could not make a passkey: ${error.message}`, 'bad');
      return false;
    }
    const r = cred.response, key = r.getPublicKey?.();
    if (!key) { toast('This browser cannot hand over the passkey’s public key. Try a current Chrome, Edge, Safari or Firefox.', 'bad'); return false; }
    const res = await request('POST', '/api/passkeys', { id: cred.id, clientData: enc(r.clientDataJSON), authData: enc(r.getAuthenticatorData()), publicKey: enc(key), alg: r.getPublicKeyAlgorithm(), name: '' });
    if (!res?.ok) { toast(await reason(res), 'bad'); return false; }
    toast('Passkey added');
    await refreshMe();
    return true;
  }

  // ---------- Pairing ----------
  let pairing = null; // { resolve, timer, until }

  function step(name) {
    for (const s of $('pair').querySelectorAll('[data-step]')) s.hidden = s.dataset.step !== name;
    $('pair').dataset.at = name;
    const focus = $('pair').querySelector(`[data-step="${name}"] [autofocus], [data-step="${name}"] .solid`);
    focus?.focus();
  }

  // pair opens the pairing sheet and resolves true once this device is paired.
  async function pair(why) {
    await refreshMe();
    if (pairing) return new Promise(resolve => { const prev = pairing.resolve; pairing.resolve = v => { prev(v); resolve(v); }; });
    const promise = new Promise(resolve => { pairing = { resolve, timer: null }; });
    const dialog = $('pair');
    $('pair-why').textContent = why && !/^Pair this device/.test(why) ? why : 'A paired device can start, stop and update containers. You pair it once, and it stays paired until you remove it.';
    $('pair-problem').textContent = '';
    if (me.asking) waitFor(me.asking);
    else if (me.pairProblem) { $('pair-refused').textContent = me.pairProblem; step('refused'); }
    else { $('pair-name').value = me.device?.name || guessName(); step('name'); }
    dialog.showModal();
    return promise;
  }

  function finish(ok) {
    if (!pairing) return;
    clearInterval(pairing.timer);
    const { resolve } = pairing;
    pairing = null;
    resolve(ok);
  }

  $('pair').addEventListener('close', () => {
    if ($('pair').dataset.at === 'code' && pairing) request('DELETE', '/api/pair');
    finish(me.paired && $('pair').dataset.at === 'done');
  });
  for (const b of $('pair').querySelectorAll('[data-close]')) b.addEventListener('click', () => $('pair').close());

  $('pair-ask').addEventListener('submit', async event => {
    event.preventDefault();
    const go = $('pair-start');
    go.disabled = true;
    const res = await request('POST', '/api/pair', { name: $('pair-name').value });
    go.disabled = false;
    if (!res?.ok) { $('pair-problem').textContent = await reason(res); return; }
    waitFor(await res.json());
  });

  // waitFor shows the code step and watches for approval from another device.
  function waitFor(q) {
    $('pair-match').textContent = q.match;
    $('pair-code').value = '';
    $('pair-code-problem').textContent = '';
    step('code');
    const tick = async () => {
      const left = q.until - Date.now() / 1000;
      $('pair-left').textContent = left > 0 ? `This request ends in ${Math.floor(left / 60)}:${String(Math.floor(left % 60)).padStart(2, '0')}.` : '';
      if (left <= 0) { $('pair-refused').textContent = 'The request ran out of time. Close this and start again.'; step('refused'); clearInterval(pairing?.timer); return; }
      if (Math.floor(left) % 2) return; // ask the server every other second
      const res = await fetch('/api/pair', { cache: 'no-store' }).catch(() => null);
      const s = res?.ok ? await res.json() : null;
      if (s?.state === 'approved') done(s.name);
      else if (s?.state === 'gone' && $('pair').dataset.at === 'code') { $('pair-refused').textContent = 'The request was turned down or ended. Close this and start again.'; step('refused'); clearInterval(pairing?.timer); }
    };
    pairing ??= { resolve: () => {}, timer: null };
    clearInterval(pairing.timer);
    pairing.timer = setInterval(tick, 1000);
    tick();
  }

  let tried = ''; // the code last refused, so a second Enter doesn't spend a try on it
  $('pair-enter').addEventListener('submit', async event => {
    event.preventDefault();
    const code = $('pair-code').value.replace(/\D/g, '');
    if (code.length !== 6) { $('pair-code-problem').textContent = 'The code has 6 digits.'; return; }
    const go = $('pair-go');
    if (go.disabled || code === tried) return;
    go.disabled = true;
    const res = await request('POST', '/api/pair/code', { code });
    go.disabled = false;
    tried = res?.status === 400 ? code : '';
    if (res?.ok) { done((await res.json()).name); return; }
    const body = await res?.json().catch(() => ({})) || {};
    if (res?.status === 400 && body.left) {
      $('pair-code-problem').textContent = `${body.message} ${body.left === 1 ? 'One try' : `${body.left} tries`} left.`;
      $('pair-code').select();
      return;
    }
    $('pair-refused').textContent = body.message || 'Glance did not answer. Try again.';
    step('refused');
    clearInterval(pairing?.timer);
  });
  $('pair-code').addEventListener('input', event => {
    const digits = event.target.value.replace(/\D/g, '').slice(0, 6);
    event.target.value = digits.length > 3 ? `${digits.slice(0, 3)} ${digits.slice(3)}` : digits;
    if (digits.length === 6) $('pair-enter').requestSubmit();
  });

  async function done(name) {
    clearInterval(pairing?.timer);
    await refreshMe();
    $('pair-done-title').textContent = `${name} is paired`;
    const offer = $('pair-add-key');
    if (me.passkeys === 0 && !me.passkeyProblem && me.canAddPasskey && supported()) {
      $('pair-done-text').textContent = 'It can now start, stop and update containers. Add a passkey next: updates, new devices and anything done away from home will then ask for your fingerprint, face or PIN, so a copied cookie alone can’t do them.';
      offer.hidden = false;
    } else {
      $('pair-done-text').textContent = me.passkeys ? 'It can now start and stop containers. Updates and new devices ask for your passkey.' : 'It can now start, stop and update containers.';
      offer.hidden = true;
    }
    $('pair').querySelector('[data-step="done"] [data-close]').classList.toggle('solid', offer.hidden);
    step('done');
  }
  $('pair-add-key').addEventListener('click', async () => { if (await addPasskey()) $('pair').close(); });

  // ---------- The Devices sheet ----------
  let listTimer = null;
  $('device')?.addEventListener('click', async () => {
    if (!me.paired) { pair(); return; }
    $('devices').showModal();
    await drawDevices();
    clearInterval(listTimer);
    listTimer = setInterval(drawDevices, 3000);
  });
  $('devices').addEventListener('close', () => { clearInterval(listTimer); listTimer = null; });
  $('devices-close').addEventListener('click', () => $('devices').close());

  function where(home, ip) { return home ? 'at home' : `away from home${ip ? `, ${ip}` : ''}`; }

  async function drawDevices() {
    const res = await fetch('/api/devices', { cache: 'no-store' }).catch(() => null);
    if (res?.status === 401) { $('devices').close(); await refreshMe(); return; }
    if (!res?.ok) return;
    const data = await res.json();
    await refreshMe();

    // Waiting to pair
    $('requests').hidden = !data.requests.length;
    $('request-list').replaceChildren(...data.requests.map(q => {
      const approve = el('button', { type: 'button', class: 'btn solid' }, q.approved ? 'Approved' : 'Approve');
      const deny = el('button', { type: 'button', class: 'btn' }, 'Deny');
      approve.disabled = q.approved;
      approve.addEventListener('click', async () => {
        approve.disabled = true;
        const r = await call('POST', `/api/devices/requests/${q.id}/approve`);
        if (r?.ok) toast(`${q.name} is paired`); else if (r) toast(await reason(r), 'bad');
        drawDevices();
      });
      deny.addEventListener('click', async () => {
        const r = await call('POST', `/api/devices/requests/${q.id}/deny`);
        if (r && !r.ok) toast(await reason(r), 'bad');
        drawDevices();
      });
      return el('li', {},
        el('div', { class: 'who' }, el('b', {}, q.name), el('span', { class: 'match', title: 'Check that the other screen shows the same letters' }, q.match),
          el('small', {}, `Asked ${ago(q.at)}, ${where(q.home, q.ip)}`)),
        el('div', { class: 'acts' }, ...(q.approved ? [el('span', { class: 'note' }, 'Waiting for it to finish')] : [deny, approve])));
    }));

    // Paired devices
    $('device-list').replaceChildren(...data.devices.map(d => {
      const remove = el('button', { type: 'button', class: 'btn' }, d.this ? 'Forget' : 'Remove');
      remove.addEventListener('click', async () => {
        if (remove.dataset.armed !== '1') {
          remove.dataset.armed = '1';
          remove.textContent = d.this ? 'Forget this device?' : `Remove ${d.name}?`;
          remove.classList.add('alarm');
          setTimeout(() => { remove.dataset.armed = ''; remove.textContent = d.this ? 'Forget' : 'Remove'; remove.classList.remove('alarm'); }, 3000);
          return;
        }
        const r = await call('DELETE', `/api/devices/${d.id}`);
        if (r?.ok) {
          toast(d.this ? 'This device is no longer paired' : `${d.name} is no longer paired`);
          if (d.this) { $('devices').close(); await refreshMe(); return; }
        } else if (r) toast(await reason(r), 'bad');
        drawDevices();
      });
      return el('li', {},
        el('div', { class: 'who' }, el('b', {}, d.name), ...(d.this ? [el('span', { class: 'tag' }, 'This device')] : []),
          el('small', {}, `Paired ${day(d.created)}. Last used ${ago(d.seen)}, ${where(d.home)}.`)),
        el('div', { class: 'acts' }, remove));
    }));

    // Passkeys
    $('passkey-why').textContent = data.passkeys.length
      ? 'Updates, approving new devices and anything done away from home ask for one of these.'
      : 'Add one so that updates, approving new devices and anything done away from home ask for your fingerprint, face or PIN. A copied cookie alone then can’t do them.';
    $('passkey-list').replaceChildren(...data.passkeys.map(p => {
      const remove = el('button', { type: 'button', class: 'btn' }, 'Remove');
      remove.addEventListener('click', async () => {
        const r = await call('DELETE', `/api/passkeys/${encodeURIComponent(p.id)}`);
        if (r?.ok) toast(`${p.name} removed`); else if (r) toast(await reason(r), 'bad');
        drawDevices();
      });
      const here = p.rp === location.hostname;
      return el('li', {},
        el('div', { class: 'who' }, el('b', {}, p.name),
          el('small', {}, `Added ${day(p.created)} on ${p.device}. ${p.used ? `Last used ${ago(p.used)}.` : 'Not used yet.'}${here ? '' : ` Works at ${p.rp} only.`}`)),
        el('div', { class: 'acts' }, remove));
    }));
    const add = $('passkey-add'), note = $('passkey-note');
    const blocked = me.passkeyProblem || (!supported() && 'This browser cannot make passkeys.') || (!me.canAddPasskey && me.addProblem);
    add.hidden = !!blocked;
    note.textContent = blocked || '';
    if (me.passkeys && !me.canAddPasskey && !me.passkeyProblem) {
      add.hidden = false; // the server asks for the existing passkey first
      note.textContent = '';
    }

    // The passkey check
    const status = $('checked');
    if (me.checkedUntil) {
      const left = Math.max(1, Math.round((me.checkedUntil - Date.now() / 1000) / 60));
      status.hidden = false;
      $('checked-text').textContent = `Confirmed with your passkey for ${left} more minute${left === 1 ? '' : 's'}.`;
    } else status.hidden = true;
  }

  $('passkey-add').addEventListener('click', async () => {
    if (me.passkeys && !me.checkedUntil && !(await confirmPasskey())) return;
    await addPasskey();
    drawDevices();
  });
  $('checked-end').addEventListener('click', async () => {
    await request('POST', '/api/passkeys/done');
    toast('Glance will ask for the passkey again');
    drawDevices();
  });

  // Keep the button honest: new requests, the check wearing off.
  setInterval(() => { if (!document.hidden) refreshMe(); }, 15000);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) refreshMe(); });

  window.Devices = {
    get me() { return me; },
    call, ensurePaired, pair, confirmPasskey, reason, toast, refreshMe,
    onChange: f => listeners.push(f),
  };
  refreshMe();
})();
