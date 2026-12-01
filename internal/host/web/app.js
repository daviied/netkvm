'use strict';
const $ = id => document.getElementById(id);
let S = null;          // last state
let hotkeys = [];      // editable copy
let recording = -1;    // hotkey index being recorded
let recKeys = new Set(), recHeld = new Set();

function el(tag, attrs = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k === 'checked' || k === 'disabled' || k === 'selected') e[k] = v;
    else e.setAttribute(k, v);
  }
  for (const c of kids) if (c != null) e.append(c);
  return e;
}

async function api(path, body) {
  const opt = body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
  const r = await fetch('/api/' + path, opt);
  if (r.status === 401) { showLogin(); throw new Error('unauthorized'); }
  if (!r.ok) throw new Error((await r.text()).trim());
  return r.json();
}

function showLogin() { $('app').hidden = true; $('login').hidden = false; $('pw').focus(); }

async function login() {
  $('loginErr').textContent = '';
  const r = await fetch('/api/login', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ password: $('pw').value }) });
  if (!r.ok) { $('loginErr').textContent = 'Wrong password'; return; }
  $('pw').value = '';
  $('login').hidden = true; $('app').hidden = false;
  refresh(true);
}

function clientOptions(sel, extra) {
  const opts = [...extra];
  for (const c of S.clients) opts.push([c.name, c.name + (c.online ? '' : ' (offline)')]);
  return opts.map(([v, t]) => el('option', { value: v, selected: v === sel }, t));
}

function render(resetHotkeys) {
  // switch-all selector
  $('switchSel').replaceChildren(el('option', { value: '' }, 'Switch all to…'), ...clientOptions(null, []));
  $('switchSel').value = '';

  $('clients').replaceChildren(...S.clients.map(c => el('tr', {},
    el('td', {}, el('span', { class: 'dot' + (c.online ? ' on' : '') }), c.name),
    el('td', { 'data-l': 'Address' }, c.addr || '—'),
    el('td', { 'data-l': 'OS' }, c.os || '—'),
    el('td', { 'data-l': 'USB/IP' }, c.online ? (c.usb ? 'yes' : 'no') : '—'),
    el('td', {}, c.online ? '' : el('button', { class: 'danger', onclick: () => api('forget', { name: c.name }).then(() => refresh()) }, 'Forget')),
  )));
  if (!S.clients.length) $('clients').append(el('tr', {}, el('td', { colspan: 5, class: 'mut' }, 'No clients yet.')));

  $('devices').replaceChildren(...S.devices.map(d => {
    const mode = el('select', { onchange: e => api('device', { id: d.id, mode: e.target.value }).then(() => refresh()) },
      ...[['auto', 'auto (' + d.mode + ')'], ['input', 'input'], ['usb', 'usb'], ['ignore', 'ignore']]
        .map(([v, t]) => el('option', { value: v, selected: v === d.cfg_mode }, t)));
    const owner = el('select', { onchange: e => api('device', { id: d.id, owner: e.target.value }).then(() => refresh()) },
      ...clientOptions(d.owner, [['', '(none)']]));
    const follow = el('input', { type: 'checkbox', checked: d.follow, onchange: e => api('device', { id: d.id, follow: e.target.checked }) });
    let status = d.mode === 'input' ? `${d.nodes} input node(s) grabbed` : d.mode === 'usb' ? (d.attached_to ? 'attached to ' + d.attached_to : 'exported, not attached') : d.mode;
    return el('tr', {},
      el('td', {}, el('div', {}, d.name), el('div', { class: 'mut' }, `${d.id} · ${d.vid}:${d.pid}`)),
      el('td', { 'data-l': 'Mode' }, mode),
      el('td', { 'data-l': 'Computer' }, owner),
      el('td', { 'data-l': 'Hotkey switch' }, follow),
      el('td', { 'data-l': 'Status' }, el('span', { class: 'mut' }, status), d.error ? el('div', { class: 'err' }, d.error) : null),
    );
  }));
  if (!S.devices.length) $('devices').append(el('tr', {}, el('td', { colspan: 5, class: 'mut' }, 'No USB devices found. Pass them through to this VM in Proxmox.')));

  if (resetHotkeys) hotkeys = (S.hotkeys || []).map(h => ({ keys: [...h.keys], target: h.target }));
  renderHotkeys();
  $('fp').textContent = S.fingerprint;
}

function renderHotkeys() {
  const targets = [['@next', 'Next computer'], ['@prev', 'Previous computer'], ['@none', 'No computer (disconnect)']];
  $('hotkeys').replaceChildren(...hotkeys.map((h, i) => {
    const combo = el('button', { class: recording === i ? 'rec' : '', onclick: () => startRec(i) },
      ...(recording === i ? [recKeys.size ? '' : 'Press keys…', ...sortCombo(recKeys).map(k => el('span', { class: 'kbd' }, keyLabel(k)))]
        : h.keys.length ? sortCombo(h.keys).map(k => el('span', { class: 'kbd' }, keyLabel(k))) : ['Set keys']));
    const tgt = el('select', { onchange: e => { h.target = e.target.value; saveHotkeys(); } },
      ...targets.map(([v, t]) => el('option', { value: v, selected: v === h.target }, t)),
      ...S.clients.map(c => el('option', { value: c.name, selected: c.name === h.target }, 'Switch to ' + c.name)));
    if (!h.target) h.target = tgt.value;
    return el('tr', {}, el('td', {}, combo), el('td', { 'data-l': 'Action' }, tgt),
      el('td', {}, el('button', { class: 'danger', onclick: () => { hotkeys.splice(i, 1); saveHotkeys(); renderHotkeys(); } }, 'Delete')));
  }));
}

function startRec(i) { recording = i; recKeys = new Set(); recHeld = new Set(); renderHotkeys(); }

document.addEventListener('keydown', e => {
  if (recording < 0) return;
  e.preventDefault(); e.stopPropagation();
  if (e.code === 'Escape' && !recKeys.size) { recording = -1; renderHotkeys(); return; }
  const k = CODE_TO_EVDEV[e.code];
  if (!k) return;
  const mods = [[e.ctrlKey, 29, 97], [e.shiftKey, 42, 54], [e.altKey, 56, 100], [e.metaKey, 125, 126]];
  for (const [on, l, r] of mods) if (on && !recKeys.has(l) && !recKeys.has(r)) recKeys.add(l);
  recKeys.add(k); recHeld.add(k);
  renderHotkeys();
}, true);
document.addEventListener('keyup', e => {
  if (recording < 0) return;
  e.preventDefault();
  const k = CODE_TO_EVDEV[e.code];
  recHeld.delete(k);
  if (!recHeld.size && recKeys.size) {
    hotkeys[recording].keys = sortCombo(recKeys);
    recording = -1;
    saveHotkeys(); renderHotkeys();
  }
}, true);

async function saveHotkeys() {
  await api('hotkeys', hotkeys.filter(h => h.keys.length && h.target));
}

async function refresh(resetHotkeys) {
  try { S = await api('state'); } catch { return; }
  if (document.activeElement && document.activeElement.tagName === 'SELECT' && !resetHotkeys) return; // don't disrupt open menus
  render(resetHotkeys);
}

$('loginBtn').onclick = login;
$('pw').addEventListener('keydown', e => { if (e.key === 'Enter') login(); });
$('logout').onclick = () => api('logout', {}).then(showLogin);
$('addHk').onclick = () => { hotkeys.push({ keys: [], target: '@next' }); startRec(hotkeys.length - 1); };
$('switchSel').onchange = e => { const t = e.target.value; if (t) api('switch', { target: t }).then(() => refresh()); };
$('pwBtn').onclick = async () => {
  try { await api('password', { current: $('curPw').value, new: $('newPw').value }); $('pwMsg').textContent = 'Password changed. Update it on each client.'; $('curPw').value = $('newPw').value = ''; }
  catch (err) { $('pwMsg').textContent = err.message; }
};

(async () => {
  const r = await fetch('/api/state');
  if (r.status === 401) showLogin();
  else { S = await r.json(); $('app').hidden = false; render(true); }
  setInterval(() => { if (!$('app').hidden && recording < 0) refresh(); }, 2000);
  if ('serviceWorker' in navigator) navigator.serviceWorker.register('sw.js').catch(() => {});
})();
