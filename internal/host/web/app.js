'use strict';
const $ = id => document.getElementById(id);
let S = null;          // last state
let hotkeys = [];      // editable copy
let recording = -1;    // hotkey index being recorded
let recKeys = new Set(), recHeld = new Set();
let recCb = null;      // key-combo capture for a Logitech button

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
  refresh(true); loadLogi();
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
    el('td', {}, el('span', { class: 'dot' + (c.online ? ' on' : '') }), c.name,
      c.online && c.power && c.power !== 'active' ? el('span', { class: 'mut' }, c.power === 'sleep' ? ' (going to sleep)' : ' (screen off)') : null),
    el('td', { 'data-l': 'Address' }, c.addr || '—'),
    el('td', { 'data-l': 'OS' }, c.os || '—'),
    el('td', { 'data-l': 'USB/IP' }, c.online ? (c.usb ? 'yes' : 'no') : '—'),
    el('td', { 'data-l': 'Wake-on-LAN' }, c.mac
      ? el('label', { title: c.mac }, el('input', { type: 'checkbox', checked: c.wol, onchange: e => api('client', { name: c.name, wol: e.target.checked }) }), ' ', el('span', { class: 'mut' }, c.mac))
      : el('span', { class: 'mut' }, 'reconnect client to read MAC')),
    el('td', {}, c.online ? '' : el('button', { class: 'danger', onclick: () => api('forget', { name: c.name }).then(() => refresh()) }, 'Forget')),
  )));
  if (!S.clients.length) $('clients').append(el('tr', {}, el('td', { colspan: 6, class: 'mut' }, 'No clients yet.')));

  $('devices').replaceChildren(...S.devices.map(d => {
    const mode = el('select', { onchange: e => api('device', { id: d.id, mode: e.target.value }).then(() => refresh()) },
      ...[['auto', 'auto (' + d.mode + ')'], ['input', 'input'], ['usb', 'usb'], ...(d.stlink ? [['gdb', 'gdb (debug over IP)']] : []), ['ignore', 'ignore']]
        .map(([v, t]) => el('option', { value: v, selected: v === d.cfg_mode }, t)));
    const owner = el('select', { onchange: e => api('device', { id: d.id, owner: e.target.value }).then(() => refresh()) },
      ...clientOptions(d.owner, [['', '(none)']]));
    const follow = el('input', { type: 'checkbox', checked: d.follow, onchange: e => api('device', { id: d.id, follow: e.target.checked }) });
    let status = d.mode === 'input' ? `${d.nodes} input node(s) grabbed` : d.mode === 'usb' ? (d.attached_to ? 'attached to ' + d.attached_to : 'exported, not attached') : d.mode;
    const gdb = d.gdb ? gdbPanel(d) : null;
    if (d.gdb) status = 'GDB: ' + d.gdb.status;
    return el('tr', {},
      el('td', {}, el('div', {}, d.name), el('div', { class: 'mut' }, `${d.id} · ${d.vid}:${d.pid}`)),
      el('td', { 'data-l': 'Mode' }, mode),
      el('td', { 'data-l': 'Computer' }, owner),
      el('td', { 'data-l': 'Hotkey switch' }, follow),
      el('td', { 'data-l': 'Status' }, el('span', { class: 'mut' }, d.cycling ? 'power cycling…' : status), d.error ? el('div', { class: 'err' }, d.error) : null,
        el('div', {}, el('button', {
          class: 'small', disabled: !!d.cycling, title: 'Turn its USB port off and on again (like unplugging it)',
          onclick: () => { if (confirm('Power cycle ' + d.name + '? It disconnects for a few seconds.')) api('powercycle', { id: d.id }).then(() => refresh()).catch(e => alert(e.message)); }
        }, 'Power cycle')), gdb),
    );
  }));
  if (!S.devices.length) $('devices').append(el('tr', {}, el('td', { colspan: 5, class: 'mut' }, 'No USB devices found. Pass them through to this VM in Proxmox.')));

  if (resetHotkeys) hotkeys = (S.hotkeys || []).map(h => ({ keys: [...h.keys], target: h.target }));
  renderHotkeys();
  $('fp').textContent = S.fingerprint;
  renderBacklight(S.backlight);
  renderUpdate(S.update);
}

const openLogs = new Set();
// GDB mode details for an ST-Link (in the Devices table).
function gdbPanel(d) {
  const g = d.gdb, host = location.hostname;
  const tgt = el('select', { onchange: e => api('gdb', { id: d.id, target: e.target.value }).then(() => refresh()) },
    el('option', { value: '', selected: !g.target }, 'Auto-detect' + (g.active && !g.target ? ' (' + g.active + ')' : '')),
    ...g.families.map(f => el('option', { value: f, selected: f === g.target }, f)));
  const baud = el('select', { onchange: e => api('gdb', { id: d.id, baud: +e.target.value }).then(() => refresh()) },
    ...[9600, 19200, 38400, 57600, 115200, 230400, 460800, 921600, 1000000, 2000000].map(b => el('option', { value: b, selected: b === g.baud }, b + ' baud')));
  const log = el('details', { ontoggle: e => e.target.open ? openLogs.add(d.id) : openLogs.delete(d.id), ...(openLogs.has(d.id) ? { open: '' } : {}) },
    el('summary', { class: 'mut' }, 'OpenOCD log'),
    el('pre', { class: 'log' }, (g.log || []).join('\n') || '(empty)'));
  return el('div', { class: 'gdb' },
    el('div', {}, 'GDB server: ', el('code', {}, host + ':' + g.gdb_port), g.chip ? el('span', { class: 'mut' }, ' · ' + g.chip) : null),
    el('div', {}, 'Serial port: ', g.serial ? el('code', {}, host + ':' + g.serial_port) : el('span', { class: 'mut' }, 'none on this ST-Link'),
      g.serial_busy ? el('span', { class: 'mut' }, ' (in use)') : null),
    el('div', { class: 'row' }, 'Chip', tgt, g.serial ? baud : null),
    el('div', { class: 'mut' }, 'Only the computer selected for this device can connect.'),
    log);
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
  if (recording < 0 && !recCb) return;
  e.preventDefault(); e.stopPropagation();
  if (e.code === 'Escape' && !recKeys.size) { if (recCb) { const cb = recCb; recCb = null; cb(null); } else { recording = -1; renderHotkeys(); } return; }
  const k = CODE_TO_EVDEV[e.code];
  if (!k) return;
  const mods = [[e.ctrlKey, 29, 97], [e.shiftKey, 42, 54], [e.altKey, 56, 100], [e.metaKey, 125, 126]];
  for (const [on, l, r] of mods) if (on && !recKeys.has(l) && !recKeys.has(r)) recKeys.add(l);
  recKeys.add(k); recHeld.add(k);
  if (recCb) recCb(sortCombo(recKeys), true); else renderHotkeys();
}, true);
document.addEventListener('keyup', e => {
  if (recording < 0 && !recCb) return;
  e.preventDefault();
  const k = CODE_TO_EVDEV[e.code];
  recHeld.delete(k);
  if (recCb) { if (!recHeld.size && recKeys.size) { const cb = recCb; recCb = null; cb(sortCombo(recKeys)); } return; }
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

const BL_OPTS = [[0, 'Never'], [15, '15 seconds'], [30, '30 seconds'], [60, '1 minute'], [120, '2 minutes'], [300, '5 minutes'],
  [600, '10 minutes'], [900, '15 minutes'], [1800, '30 minutes'], [3600, '1 hour']];
function renderBacklight(b) {
  if (!b) return;
  const opts = BL_OPTS.slice();
  if (!opts.some(o => o[0] === b.idle_sec)) opts.push([b.idle_sec, b.idle_sec + ' seconds']);
  $('blIdle').replaceChildren(...opts.map(([v, t]) => el('option', { value: v, selected: v === b.idle_sec }, t)));
  $('blSleep').checked = !b.keep_on_sleep;
  const kb = (S.devices || []).filter(d => d.keyboard && d.mode === 'input').map(d => d.name);
  $('blKbds').textContent = kb.length ? 'Keyboards: ' + kb.join(', ') : 'No keyboards in input mode.';
}
$('kbdSleepBtn').onclick = () => $('kbdSleep').scrollIntoView({ behavior: 'smooth' });
function saveBacklight() {
  api('backlight', { idle_sec: +$('blIdle').value, keep_on_sleep: !$('blSleep').checked }).then(() => refresh());
}
$('blIdle').onchange = saveBacklight;
$('blSleep').onchange = saveBacklight;

function renderUpdate(u) {
  $('ver').textContent = S.version || '?';
  if (!u) return;
  $('updAuto').checked = u.auto;
  $('updInstall').hidden = !u.available || u.installing;
  let m = u.installing ? 'Installing ' + u.latest + '… the page reconnects when done.'
    : u.available ? 'Update available: ' + u.latest
    : u.latest ? 'Up to date (latest ' + u.latest + ')' : 'Not checked yet';
  if (u.error) m += ' · ' + u.error;
  $('updMsg').textContent = m;
}
$('updCheck').onclick = () => api('update', { action: 'check' }).then(u => { S.update = u; renderUpdate(u); }).catch(e => $('updMsg').textContent = e.message);
$('updInstall').onclick = () => api('update', { action: 'install' }).then(() => refresh());
$('updAuto').onchange = e => api('update', { action: 'auto', auto: e.target.checked });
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
  setInterval(() => { if (!$('app').hidden && recording < 0 && !recCb) refresh(); }, 2000);
  if (!$('app').hidden) loadLogi();
  setInterval(() => { if (!$('app').hidden && !recCb && !$('logi').contains(document.activeElement)) loadLogi(); }, 30000);
  if ('serviceWorker' in navigator) navigator.serviceWorker.register('sw.js').catch(() => {});
})();

// ---- Logitech devices ----
let L = null;
const BTN = [['b:272', 'Left click'], ['b:273', 'Right click'], ['b:274', 'Middle click'], ['b:275', 'Back'], ['b:276', 'Forward']];
const GEST = [['gesture_tap', 'Gesture: press'], ['gesture_up', 'Gesture: hold + up'], ['gesture_down', 'Gesture: hold + down'],
  ['gesture_left', 'Gesture: hold + left'], ['gesture_right', 'Gesture: hold + right']];

async function loadLogi(fresh) {
  try { L = await api('logi' + (fresh ? '?fresh=1' : '')); } catch { return; }
  renderLogi();
}
$('logiRefresh').onclick = () => { $('logiMsg').textContent = 'Reading devices…'; loadLogi(true).then(() => $('logiMsg').textContent = ''); };

async function saveLogi(dev) {
  $('logiMsg').textContent = 'Saving…';
  try {
    const inf = await api('logi', { id: dev.id, settings: dev.settings });
    const i = L.devices.findIndex(d => d.id === dev.id);
    if (i >= 0) L.devices[i] = inf;
    $('logiMsg').textContent = inf.error ? 'Saved, but: ' + inf.error : inf.online ? 'Saved and applied.' : 'Saved. It is applied when the device connects.';
  } catch (e) { $('logiMsg').textContent = e.message; }
  renderLogi();
}

function actValue(a) {
  if (!a || !a.type) return '';
  if (a.type === 'button') return 'b:' + a.button;
  if (a.type === 'switch') return 's:' + a.target;
  return 'k';
}

function actionPicker(dev, key, defLabel) {
  const s = dev.settings;
  s.buttons = s.buttons || {};
  const a = s.buttons[key];
  const val = actValue(a);
  const opts = [['', defLabel], ...BTN, ['k', 'Key combo…'], ['s:@next', 'Switch to next computer'], ['s:@prev', 'Switch to previous computer'],
    ...(S ? S.clients.map(c => ['s:' + c.name, 'Switch to ' + c.name]) : [])];
  const combo = el('button', { onclick: () => recordCombo(dev, key, combo) },
    ...(a && a.keys ? sortCombo(a.keys).map(k => el('span', { class: 'kbd' }, keyLabel(k))) : ['Set keys']));
  combo.hidden = val !== 'k';
  const sel = el('select', {
    onchange: e => {
      const v = e.target.value;
      if (!v) delete s.buttons[key];
      else if (v.startsWith('b:')) s.buttons[key] = { type: 'button', button: +v.slice(2) };
      else if (v.startsWith('s:')) s.buttons[key] = { type: 'switch', target: v.slice(2) };
      else { recordCombo(dev, key, combo); return; }
      saveLogi(dev);
    }
  }, ...opts.map(([v, t]) => el('option', { value: v, selected: v === val }, t)));
  return el('div', { class: 'row' }, sel, combo);
}

function recordCombo(dev, key, btn) {
  recKeys = new Set(); recHeld = new Set();
  btn.hidden = false; btn.classList.add('rec'); btn.replaceChildren('Press keys…');
  recCb = (keys, partial) => {
    if (partial) { btn.replaceChildren(...keys.map(k => el('span', { class: 'kbd' }, keyLabel(k)))); return; }
    if (keys) { dev.settings.buttons[key] = { type: 'keys', keys }; saveLogi(dev); } else renderLogi();
  };
}

function check(label, on, set) {
  return el('label', {}, el('input', { type: 'checkbox', checked: !!on, onchange: e => set(e.target.checked) }), label);
}

function slider(min, max, step, val, fmt, set) {
  const out = el('span', { class: 'mut' }, fmt(val));
  const r = el('input', { type: 'range', min, max, step, value: val, oninput: e => out.textContent = fmt(+e.target.value), onchange: e => set(+e.target.value) });
  return [r, out];
}

function renderLogi() {
  if (!L) return;
  const cards = L.devices.map(dev => {
    const s = dev.settings || (dev.settings = {});
    const save = () => saveLogi(dev);
    const kids = [];
    const bat = dev.battery ? `Battery ${dev.battery.percent}%${dev.battery.charging ? ' (charging)' : ''}` : '';
    kids.push(el('h3', {}, el('span', { class: 'dot' + (dev.online ? ' on' : '') }), dev.name,
      el('span', { class: 'mut' }, [dev.kind, bat, dev.firmware ? 'FW ' + dev.firmware : ''].filter(Boolean).join(' · '))));
    if (!dev.online) kids.push(el('div', { class: 'mut' }, 'Offline or asleep. Move it or press a key to wake it, then press Refresh.'));
    if (dev.dark) kids.push(el('div', { class: 'mut' }, 'Backlight is off (computer asleep, screen off, or idle). Touch the keyboard or mouse, or wake the computer, to turn it on.'));
    if (dev.dpi && dev.dpi.choices && dev.dpi.choices.length) {
      const c = dev.dpi.choices, step = c.length > 1 ? c[1] - c[0] : 50;
      kids.push(el('h4', {}, 'Pointer'), el('div', { class: 'row' }, 'Speed',
        ...slider(c[0], c[c.length - 1], step, dev.dpi.current, v => v + ' DPI', v => { s.dpi = v; save(); })));
    }
    if (dev.smartshift || dev.wheel_invert !== undefined || dev.thumb_invert !== undefined) {
      kids.push(el('h4', {}, 'Scrolling'));
      if (dev.smartshift) {
        const ss = dev.smartshift;
        const mode = ss.mode === 1 ? 'free' : ss.threshold >= 255 || ss.threshold === 0 ? 'ratchet' : 'smart';
        const thr = ss.threshold > 0 && ss.threshold < 255 ? ss.threshold : 16;
        const sel = el('select', {
          onchange: e => {
            const v = e.target.value;
            if (v === 'free') { s.smartshift_mode = 1; s.smartshift_threshold = 0; }
            else if (v === 'ratchet') { s.smartshift_mode = 2; s.smartshift_threshold = 255; }
            else { s.smartshift_mode = 2; s.smartshift_threshold = thr; }
            save();
          }
        }, ...[['smart', 'SmartShift (auto free-spin)'], ['ratchet', 'Always ratchet'], ['free', 'Always free spin']]
          .map(([v, t]) => el('option', { value: v, selected: v === mode }, t)));
        const row = el('div', { class: 'row' }, 'Wheel mode', sel);
        if (mode === 'smart') row.append(...slider(1, 50, 1, thr, v => 'sensitivity ' + v, v => { s.smartshift_mode = 2; s.smartshift_threshold = v; save(); }));
        kids.push(row);
      }
      const r = el('div', { class: 'row' });
      if (dev.wheel_invert !== undefined) r.append(check('Natural scrolling (invert wheel)', dev.wheel_invert, v => { s.wheel_invert = v; save(); }));
      if (dev.thumb_invert !== undefined) r.append(check('Invert thumb wheel', dev.thumb_invert, v => { s.thumb_invert = v; save(); }));
      if (r.childNodes.length) kids.push(r);
    }
    if (dev.backlight || dev.fn_swap !== undefined) {
      kids.push(el('h4', {}, 'Keyboard'));
      if (dev.backlight) {
        const b = dev.backlight;
        const sel = el('select', { onchange: e => { s.backlight_mode = +e.target.value; s.backlight_level = b.level || 1; save(); } },
          ...[[255, 'Off'], [1, 'Automatic (light sensor)'], [3, 'Manual']].map(([v, t]) => el('option', { value: v, selected: v === b.mode }, t)));
        const row = el('div', { class: 'row' }, 'Backlight', sel);
        if (b.mode === 3 && b.levels > 1) row.append(...slider(0, b.levels - 1, 1, b.level, v => 'level ' + v, v => { s.backlight_mode = 3; s.backlight_level = v; save(); }));
        kids.push(row);
      }
      if (dev.fn_swap !== undefined) kids.push(el('div', { class: 'row' },
        check('F1–F12 are standard F-keys (hold Fn for media keys)', dev.fn_swap, v => { s.fn_swap = v; save(); })));
    }
    const ctl = (dev.controls || []).filter(c => c.cid !== 0x50 && c.cid !== 0x51 && c.cid !== 0xD7);
    if (ctl.length) {
      const grid = el('div', { class: 'btnmap' });
      for (const c of ctl) {
        if (c.cid === 0xC3 && dev.gestures) {
          for (const [k, t] of GEST) grid.append(el('span', {}, t), actionPicker(dev, k, 'Nothing'));
        } else {
          grid.append(el('span', {}, c.name), actionPicker(dev, c.cid.toString(16).toUpperCase().padStart(4, '0'), 'Default'));
        }
      }
      kids.push(el('h4', {}, 'Buttons'), grid);
    }
    return el('div', { class: 'card' }, ...kids);
  });
  if (!cards.length) cards.push(el('div', { class: 'mut' }, 'No Logitech HID++ devices found. Their receiver must be in "input" mode.'));
  if (L.asleep) cards.push(el('div', { class: 'mut' }, `${L.asleep} paired device(s) asleep or connected to another computer. Press a key on it to wake it, then press Refresh.`));
  $('logi').replaceChildren(...cards);
}
