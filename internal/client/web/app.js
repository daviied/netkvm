'use strict';
const $ = id => document.getElementById(id);
let S = null, loaded = false;

function el(tag, attrs = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k.startsWith('on')) e.addEventListener(k.slice(2), v); else e.setAttribute(k, v);
  }
  for (const c of kids) if (c != null) e.append(c);
  return e;
}
async function post(path, body) {
  const r = await fetch('/api/' + path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  if (!r.ok) throw new Error((await r.text()).trim());
  return r.json();
}
const req = (action, device) => post('request', { action, device }).then(refresh).catch(e => alert(e.message));

function render() {
  $('ver').textContent = 'v' + S.version + ' · ' + S.os;
  $('dot').className = 'dot' + (S.connected ? ' on' : '');
  $('status').textContent = S.status;
  $('link').textContent = S.connected ? (S.link === 'wifi' ? '· Wi-Fi mode' + (S.udp_active ? ' (UDP active)' : ' (UDP not active yet)') : '· Ethernet mode') : '';
  $('err').textContent = S.error || '';
  $('inErr').textContent = S.input_error ? 'Input injection: ' + S.input_error : '';
  $('fp').textContent = S.pinned_fp || '(not yet pinned)';
  $('fpBox').hidden = !S.fp_mismatch;
  $('newFp').textContent = S.server_fp;
  $('usbNote').textContent = S.usb_supported ? '' : 'USB/IP: ' + S.usb_reason;
  $('usbipRow').hidden = S.os !== 'windows';
  const st = S.state || {}, me = st.you;
  const devs = st.devices || [];
  $('devices').replaceChildren(...devs.map(d => {
    const mine = d.owner === me && me;
    let where = d.owner || '(none)';
    if (d.kind === 'usb' && mine) where += d.attached_to === me ? ' · attached' : ' · attaching…';
    const err = S.usb_errors && S.usb_errors[d.id];
    const canTake = d.kind === 'input' || d.kind === 'gdb' || S.usb_supported;
    const hostIP = (S.settings && S.settings.host || '').replace(/:\d+$/, '');
    const gdb = d.kind === 'gdb' ? el('div', { class: 'mut' }, 'GDB ' + hostIP + ':' + d.gdb_port + (d.serial_port ? ' · serial ' + hostIP + ':' + d.serial_port : '') + (d.status ? ' · ' + d.status : '')) : null;
    return el('tr', {},
      el('td', {}, el('div', {}, d.name), el('div', { class: 'mut' }, d.id), gdb),
      el('td', { 'data-l': 'Type' }, d.kind === 'input' ? 'keyboard/mouse' : d.kind === 'gdb' ? 'GDB server' : 'USB/IP'),
      el('td', { 'data-l': 'Now on' }, el('b', {}, mine ? 'this computer' : where), err ? el('div', { class: 'err' }, err) : null),
      el('td', {}, mine ? el('button', { onclick: () => req('release', d.id) }, 'Release')
        : canTake ? el('button', { class: 'pri', onclick: () => req('take', d.id) }, 'Take') : el('span', { class: 'mut' }, 'n/a')),
    );
  }));
  if (!devs.length) $('devices').append(el('tr', {}, el('td', { colspan: 4, class: 'mut' }, S.connected ? 'Host has no devices.' : 'Not connected.')));
  if (!loaded) {
    loaded = true;
    const s = S.settings;
    $('host').value = s.host; $('name').value = s.name; $('sens').value = s.sensitivity;
    $('updAuto').checked = s.auto_update;
    $('swap').checked = s.swap_alt_cmd; $('net').value = s.net_mode || 'auto'; $('usbip').value = s.usbip_path;
    $('pw').placeholder = s.has_password ? '(unchanged)' : 'Host password';
  }
}
function renderUpdate(u) {
  if (!u) return;
  $('updInstall').hidden = !u.available || u.installing;
  $('updAutoLbl').textContent = u.auto_silent ? 'Install updates automatically' : 'Check for updates automatically (installing asks for your password)';
  let m = u.installing ? 'Installing ' + u.latest + '...' : u.available ? 'Update available: ' + u.latest : u.latest ? 'Up to date (' + u.current + ')' : 'Version ' + u.current + ' - not checked yet';
  if (u.error) m += ' - ' + u.error;
  $('updMsg').textContent = m;
}
async function refreshUpdate() {
  const r = await fetch('/api/update'); if (r.ok) renderUpdate(await r.json());
}
$('updCheck').onclick = () => post('update', { action: 'check' }).then(renderUpdate);
$('updInstall').onclick = () => post('update', { action: 'install' }).then(refreshUpdate);
$('updAuto').onchange = e => post('settings', { auto_update: e.target.checked });
async function refresh() {
  const r = await fetch('/api/status');
  if (!r.ok) return;
  S = await r.json(); render();
}
$('takeAll').onclick = () => req('take_all');
$('releaseAll').onclick = () => req('release_all');
$('trust').onclick = () => post('trust', {}).then(refresh);
$('save').onclick = async () => {
  const body = { host: $('host').value, name: $('name').value, sensitivity: parseFloat($('sens').value) || 1,
    swap_alt_cmd: $('swap').checked, net_mode: $('net').value, usbip_path: $('usbip').value };
  if ($('pw').value) body.password = $('pw').value;
  try { await post('settings', body); $('pw').value = ''; $('saveMsg').textContent = 'Saved.'; loaded = false; refresh(); }
  catch (e) { $('saveMsg').textContent = e.message; }
};
refresh(); setInterval(refresh, 1500);
refreshUpdate(); setInterval(refreshUpdate, 5000);
