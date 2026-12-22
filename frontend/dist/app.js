// Music Sync frontend. No build step: plain ES modules talking to the Go
// side through Wails (window.go.main.GUI and window.runtime events).

// Wails injects window.go/window.runtime before our module runs; give it a
// moment just in case. In a plain browser (design/testing) load a fake
// backend from frontend/dev/ (not shipped in the app).
for (let i = 0; i < 20 && !window.go; i++) await new Promise((r) => setTimeout(r, 50));
if (!window.go) await import('./dev-mock.js');

const api = window.go.main.GUI;
const on = (name, cb) => window.runtime.EventsOn(name, cb);
const $main = document.getElementById('main');

const ICONS = {
  player: '<svg viewBox="0 0 24 24"><path d="M7 2h10a2 2 0 0 1 2 2v16a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2zm0 2v7h10V4zm5 9a3.5 3.5 0 1 0 0 7 3.5 3.5 0 0 0 0-7zm0 2a1.5 1.5 0 1 1 0 3 1.5 1.5 0 0 1 0-3z"/></svg>',
  check: '<svg viewBox="0 0 24 24"><path d="M9.5 16.2 5.3 12l-1.4 1.4 5.6 5.6L20.1 8.4 18.7 7z"/></svg>',
  cross: '<svg viewBox="0 0 24 24"><path d="M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm1 15h-2v-2h2zm0-4h-2V7h2z"/></svg>',
  sync: '<svg viewBox="0 0 24 24"><path d="M12 4V1L8 5l4 4V6a6 6 0 0 1 5.7 7.9l1.5 1.5A8 8 0 0 0 12 4zm0 14a6 6 0 0 1-5.7-7.9L4.8 8.6A8 8 0 0 0 12 20v3l4-4-4-4z"/></svg>',
  music: '<svg viewBox="0 0 24 24"><path d="M9 18.5a3 3 0 1 1-2-2.83V5.5l12-2.5v12.5a3 3 0 1 1-2-2.83V7.06L9 8.72z"/></svg>',
};

let state = null;      // State from Go
let view = 'home';     // home | checking | preview | syncing | done | settings
let plan = null;       // PlanView from the last preview
let progress = null;   // last sync:progress
let done = null;       // last sync:done
let draft = null;      // settings being edited
let pfSources = null;  // Pinchflat sources from "Connect"

// ---------- helpers ----------
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const plural = (n, one, many = one + 's') => `${n} ${n === 1 ? one : many}`;
function bytes(n) {
  if (!n) return '0 B';
  const u = ['B', 'kB', 'MB', 'GB', 'TB']; let i = 0;
  while (n >= 1000 && i < u.length - 1) { n /= 1000; i++; }
  return `${n.toFixed(i ? 1 : 0)} ${u[i]}`;
}
function errText(e) { return String(e?.message ?? e ?? 'Something went wrong').replace(/^Error: /, ''); }
// Go sends "friendly message\n\ntechnical detail".
function splitErr(e) { const [msg, ...rest] = errText(e).split('\n\n'); return { error: msg, detail: rest.join('\n\n') }; }
let toastTimer;
function toast(msg, bad = false) {
  const t = document.getElementById('toast');
  t.textContent = msg; t.className = bad ? 'bad' : ''; t.hidden = false;
  clearTimeout(toastTimer); toastTimer = setTimeout(() => (t.hidden = true), bad ? 6000 : 3000);
}
function go(v) { view = v; render(); $main.scrollTop = 0; }
const deviceName = () => state?.config?.device_name || 'your HiBy';

// ---------- views ----------
function render() {
  document.getElementById('btn-settings').classList.toggle('invisible', view === 'settings' || view === 'syncing');
  const r = { home: renderHome, checking: renderChecking, preview: renderPreview, syncing: renderSyncing, done: renderDone, settings: renderSettings }[view];
  r();
}

function deviceCard() {
  const c = state?.connected;
  if (c) {
    const used = c.totalBytes ? Math.round(((c.totalBytes - c.freeBytes) / c.totalBytes) * 100) : 0;
    return `<div class="card device">
      <div class="device-icon">${ICONS.player}<span class="dot"></span></div>
      <div class="device-body">
        <h2>${esc(deviceName())} is connected</h2>
        <p>${bytes(c.freeBytes)} free of ${bytes(c.totalBytes)}</p>
        <div class="usage" title="${used}% used"><div style="width:${used}%"></div></div>
      </div></div>`;
  }
  const configured = !!state?.config?.device_id;
  return `<div class="card device waiting">
      <div class="device-icon">${ICONS.player}<span class="dot"></span></div>
      <div class="device-body">
        <h2>Plug in ${configured ? esc(deviceName()) : 'your HiBy'}</h2>
        <p>Connect it with the USB cable. If nothing happens, pick <b>USB storage</b> on the HiBy's screen.</p>
      </div></div>`;
}

function renderHome() {
  const problems = (state?.problems ?? []).filter((p) => !(state?.connected && p.includes('HiBy')));
  const ready = state?.connected && problems.length === 0;
  let setup = '';
  if (state?.startupError) {
    setup += `<div class="notice bad">${esc(state.startupError)}</div>`;
  }
  if (problems.length) {
    setup += `<div class="card"><h3 style="margin:0 0 6px">Almost ready!</h3>
      <p class="explain" style="margin:0 0 12px">A grown-up needs to finish setting things up:</p>
      <ul style="margin:0 0 14px;padding-left:20px">${problems.map((p) => `<li>${esc(p)}</li>`).join('')}</ul>
      <button class="btn" data-act="settings">Open settings</button></div>`;
  }
  $main.innerHTML = `<div class="view">
    ${deviceCard()}
    ${setup}
    <button class="btn primary big" data-act="check" ${ready ? '' : 'disabled'}>${ICONS.sync.replace('<svg', '<svg width="22" height="22" fill="currentColor"')} Sync my music</button>
    ${ready ? '<p class="home-hint">Copies the songs from your playlist to your HiBy.</p>' : ''}
  </div>`;
}

function renderChecking() {
  $main.innerHTML = `<div class="view"><div class="card hero">
    <div class="badge busy"><span class="spin" style="display:grid">${ICONS.sync}</span></div>
    <h2>Checking for new songs…</h2><p>Looking at your playlist and ${esc(deviceName())}.</p>
    <div class="progress indeterminate"><div></div></div></div></div>`;
}

function songList(items, kind, mark) {
  return `<ul class="songs ${kind}">${items.map((s) => `<li><span class="mark">${mark}</span>
    <span class="title" title="${esc(s.path)}">${esc(s.title || s.path)}</span>
    <span class="meta">${esc(s.reason || s.size || '')}</span></li>`).join('')}</ul>`;
}

function renderPreview() {
  const p = plan;
  const removing = p.remove.length > 0 && !p.removalsBlocked;
  const copying = p.add.length + p.update.length;

  if (!p.hasChanges) {
    $main.innerHTML = `<div class="view"><div class="card hero">
      <div class="badge">${ICONS.check}</div>
      <h2>You're all up to date!</h2>
      <p>${plural(p.keepCount, 'song')} on ${esc(p.deviceName)}. Add songs to your playlist and they'll show up here.</p>
      ${p.removalsBlocked && p.remove.length ? `<div class="notice warn" style="margin-top:16px;text-align:left">${esc(p.blockedReason)}</div>` : ''}
      </div>
      <div class="actions"><button class="btn primary big" data-act="sync-keep">OK</button></div></div>`;
    return;
  }

  const notices = [];
  if (!p.enoughSpace) notices.push(`<div class="notice bad">There isn't enough space on ${esc(p.deviceName)}: ${esc(p.copySize)} needed, ${esc(p.freeSpace)} free. Remove some songs from the playlist first.</div>`);
  for (const w of p.warnings ?? []) notices.push(`<div class="notice warn">${esc(w)}</div>`);

  let buttons;
  if (removing) {
    buttons = `<button class="btn ghost" data-act="home">Back</button>
      <button class="btn" data-act="sync-keep" ${p.enoughSpace ? '' : 'disabled'}>Keep them${copying ? ' & sync' : ''}</button>
      <button class="btn primary" data-act="sync-remove" ${p.enoughSpace ? '' : 'disabled'}>Remove ${plural(p.remove.length, 'song')}${copying ? ' & sync' : ''}</button>`;
  } else {
    buttons = `<button class="btn ghost" data-act="home">Back</button>
      <button class="btn primary" data-act="sync-keep" ${p.enoughSpace ? '' : 'disabled'}>Sync ${plural(copying, 'song')}</button>`;
  }

  $main.innerHTML = `<div class="view">
    <div class="summary">
      <div class="chip add"><b>${p.add.length}</b><span>new ${p.add.length === 1 ? 'song' : 'songs'}</span></div>
      ${p.update.length ? `<div class="chip update"><b>${p.update.length}</b><span>to refresh</span></div>` : ''}
      ${p.remove.length ? `<div class="chip ${p.removalsBlocked ? '' : 'remove'}"><b>${p.remove.length}</b><span>${p.removalsBlocked ? 'not in playlist' : 'to remove'}</span></div>` : ''}
      <div class="chip"><b>${p.keepCount}</b><span>already there</span></div>
    </div>
    ${notices.join('')}
    ${p.add.length ? `<div class="card"><h3 class="section-title">New songs <small>${esc(p.copySize)} to copy · ${esc(p.freeSpace)} free</small></h3>${songList(p.add, 'add', '+')}</div>` : ''}
    ${p.update.length ? `<div class="card"><h3 class="section-title">Songs to copy again</h3>${songList(p.update, 'update', '↻')}</div>` : ''}
    ${p.remove.length ? `<div class="card"><h3 class="section-title">${p.removalsBlocked ? 'Not in the playlist anymore' : 'Songs that will be removed'}</h3>
        <p class="explain">${p.removalsBlocked ? esc(p.blockedReason) : `These songs aren't in your playlist anymore, so they'll come off ${esc(p.deviceName)}. Want to keep them? Choose <b>Keep them</b>.`}</p>
        ${songList(p.remove, 'remove', '−')}</div>` : ''}
    <div class="actions sticky-actions">${buttons}</div>
  </div>`;
}

function renderSyncing() {
  const p = progress;
  let pct = 0, line = 'Getting ready…', sub = '';
  if (p?.stage === 'copying') {
    pct = p.bytesTotal ? Math.min(100, Math.round((p.bytesDone / p.bytesTotal) * 100)) : Math.round(((p.index - 1) / p.count) * 100);
    line = `Copying song ${p.index} of ${p.count}`;
    sub = p.current;
  } else if (p?.stage === 'removing') {
    line = `Removing song ${p.index} of ${p.count}`; sub = p.current;
  } else if (p?.stage === 'playlist') {
    pct = 100; line = 'Updating the playlist…';
  }
  $main.innerHTML = `<div class="view"><div class="card hero">
    <div class="badge busy">${ICONS.music}</div>
    <h2>${esc(line)}</h2>
    <p class="now-playing">${esc(sub)}</p>
    <div class="progress ${p ? '' : 'indeterminate'}"><div style="width:${p ? pct : 35}%"></div></div>
    <p>Don't unplug ${esc(deviceName())} yet!</p></div>
    <div class="actions"><button class="btn ghost" data-act="cancel">Stop</button></div></div>`;
}

function renderDone() {
  const r = done?.result;
  const failed = r?.failed ?? [];
  if (done?.error) {
    $main.innerHTML = `<div class="view"><div class="card hero">
      <div class="badge bad">${ICONS.cross}</div>
      <h2>That didn't work</h2><p>${esc(done.error)}</p>
      ${r && (r.added || r.removed) ? `<p style="margin-top:8px">${plural(r.added, 'song')} copied before it stopped.</p>` : ''}
      ${done.detail ? `<p class="detail">${esc(done.detail)}</p>` : ''}</div>
      <div class="actions"><button class="btn ghost" data-act="home">Close</button><button class="btn primary" data-act="check">Try again</button></div></div>`;
    return;
  }
  const bits = [];
  if (r.added) bits.push(`${plural(r.added, 'new song')} added`);
  if (r.updated) bits.push(`${plural(r.updated, 'song')} refreshed`);
  if (r.removed) bits.push(`${plural(r.removed, 'song')} removed`);
  $main.innerHTML = `<div class="view"><div class="card hero">
    <div class="badge">${ICONS.check}</div>
    <h2>All done!</h2>
    <p>${bits.length ? esc(bits.join(' · ')) : 'Everything was already up to date'}. ${plural(r.totalSongs, 'song')} on ${esc(deviceName())}.</p>
    <p class="unplug">You can unplug your HiBy now.</p></div>
    ${failed.length ? `<div class="notice warn"><div><b>${plural(failed.length, 'song')} couldn't be copied.</b> They'll be tried again next time.
      <ul>${failed.map((f) => `<li>${esc(f.title)}: ${esc(f.error)}</li>`).join('')}</ul></div></div>` : ''}
    <div class="actions"><button class="btn primary big" data-act="home">OK</button></div></div>`;
}

// ---------- settings ----------
function renderSettings() {
  const c = draft;
  const pf = c.source_type === 'pinchflat';
  let sourceOpts = '';
  if (pfSources) {
    sourceOpts = pfSources.map((s) => `<option value="${s.id}" ${s.id === c.pinchflat_source_id ? 'selected' : ''}>${esc(s.name)}</option>`).join('');
  } else if (c.pinchflat_source_id) {
    sourceOpts = `<option value="${c.pinchflat_source_id}" selected>${esc(c.pinchflat_source_name || 'Source #' + c.pinchflat_source_id)}</option>`;
  }

  $main.innerHTML = `<div class="view settings">
    <div class="card">
      <h3>Where the music comes from</h3>
      <p class="lead">Pinchflat downloads the YouTube Music playlist. This app copies those songs to the HiBy.</p>
      <div class="segmented" role="tablist">
        <button data-src="folder" class="${pf ? '' : 'on'}">Folder or network share</button>
        <button data-src="pinchflat" class="${pf ? 'on' : ''}">Pinchflat server</button>
      </div>
      ${pf ? `
      <div class="field"><label for="pf-url">Pinchflat address</label>
        <input id="pf-url" type="url" placeholder="http://nas.local:8945" value="${esc(c.pinchflat_url)}" data-bind="pinchflat_url"></div>
      <div class="grid2">
        <div class="field"><label for="pf-user">Username</label><input id="pf-user" type="text" autocomplete="off" value="${esc(c.pinchflat_username)}" data-bind="pinchflat_username"></div>
        <div class="field"><label for="pf-pass">Password</label><input id="pf-pass" type="password" value="${esc(c.pinchflat_password)}" data-bind="pinchflat_password"></div>
      </div>
      <div class="field"><span class="hint">The Basic Auth login (BASIC_AUTH_USERNAME / PASSWORD). Leave blank if Pinchflat has no login. OIDC/SSO logins don't work for the API.</span></div>
      <div class="field"><label for="pf-source">Playlist</label>
        <div class="row"><select id="pf-source" ${sourceOpts ? '' : 'disabled'}>${sourceOpts || '<option>Connect to see playlists</option>'}</select>
        <button class="btn" data-act="pf-connect">Connect</button></div>
        <span class="hint">Only the newest 500 songs can be synced this way. For bigger playlists, use a folder.</span></div>
      ` : `
      <div class="field"><label for="folder">Music folder</label>
        <div class="row"><input id="folder" type="text" placeholder="\\\\nas\\media\\playlist  or  /mnt/media/playlist" value="${esc(c.folder_path)}" data-bind="folder_path">
        <button class="btn" data-act="browse">Browse…</button></div>
        <span class="hint">The folder Pinchflat saves the playlist into: a network share (SMB/NFS), a Syncthing folder or a local folder.</span></div>
      `}
    </div>

    <div class="card">
      <h3>The HiBy</h3>
      <p class="lead">Plug the HiBy in (USB storage mode) and choose it below. This only has to be done once.</p>
      <div id="drives"></div>
      <div class="field"><label for="dev-name">Name</label>
        <input id="dev-name" type="text" placeholder="Sam's HiBy" value="${esc(c.device_name)}">
        <span class="hint">Shown on the main screen, e.g. "Sam's HiBy".</span></div>
    </div>

    <div class="card">
      <h3>On the HiBy</h3>
      <p class="lead">Songs go into their own folder. Nothing else on the card is ever touched.</p>
      <div class="field"><label for="music-folder">Music folder on the HiBy</label>
        <input id="music-folder" type="text" value="${esc(c.music_folder)}" data-bind="music_folder"></div>
      <label class="check"><input type="checkbox" id="pl-on" ${c.playlist_enabled ? 'checked' : ''}> Also make a playlist</label>
      <div class="grid2" ${c.playlist_enabled ? '' : 'hidden'}>
        <div class="field"><label for="pl-name">Playlist name</label><input id="pl-name" type="text" value="${esc(c.playlist_name)}" data-bind="playlist_name"></div>
        <div class="field"><label for="pl-order">Order</label>
          <select id="pl-order" data-bind="playlist_order">
            <option value="newest_first" ${c.playlist_order === 'newest_first' ? 'selected' : ''}>Newest first</option>
            <option value="oldest_first" ${c.playlist_order === 'oldest_first' ? 'selected' : ''}>Oldest first</option>
            <option value="title" ${c.playlist_order === 'title' ? 'selected' : ''}>A to Z</option>
          </select></div>
        <div class="field" style="grid-column:1/-1"><label for="pl-style">Song paths in the playlist</label>
          <select id="pl-style" data-bind="playlist_path_style">
            <option value="relative" ${c.playlist_path_style === 'relative' ? 'selected' : ''}>Relative (../Folder/song.m4a)</option>
            <option value="root" ${c.playlist_path_style === 'root' ? 'selected' : ''}>From the card root (/Folder/song.m4a)</option>
          </select>
          <span class="hint">Saved to playlist_data/ on the card. If the HiBy shows the playlist as empty, try the other option.</span></div>
      </div>
    </div>

    <p class="footer-note">Settings file: ${esc(state.configPath)} · version ${esc(state.version)}</p>
    <div class="actions sticky-actions">
      <button class="btn ghost" data-act="settings-cancel">Cancel</button>
      <button class="btn primary" data-act="settings-save">Save</button>
    </div>
  </div>`;
  renderDrives();
}

function renderDrives() {
  const el = document.getElementById('drives');
  if (!el) return;
  const vols = state.volumes ?? [];
  if (!vols.length) {
    el.innerHTML = `<div class="notice info" style="margin-bottom:12px">No USB drives found. Plug in the HiBy and choose “USB storage” on its screen.</div>`;
    return;
  }
  el.innerHTML = `<ul class="drives">${vols.map((v) => {
    const current = v.marker && v.marker.id === state.config.device_id;
    const tags = [];
    if (current) tags.push('<span class="tag">in use</span>');
    else if (v.marker) tags.push(`<span class="tag">set up as ${esc(v.marker.name)}</span>`);
    if (v.looksHiBy && !v.marker) tags.push('<span class="tag">looks like a HiBy</span>');
    return `<li class="${current ? 'current' : ''}">
      <div class="device-icon" style="width:40px;height:40px;border-radius:12px">${ICONS.player.replace('<svg', '<svg style="width:22px;height:22px"')}</div>
      <div class="info"><b>${esc(v.label || v.root)}${tags.join('')}</b>
        <span>${esc(v.root)} · ${esc(v.fsType || '')} · ${bytes(v.freeBytes)} free of ${bytes(v.totalBytes)}</span></div>
      ${current ? '' : `<button class="btn small" data-act="use-drive" data-root="${esc(v.root)}">Use this one</button>`}
    </li>`;
  }).join('')}</ul>`;
}

function readSettingsForm() {
  for (const el of $main.querySelectorAll('[data-bind]')) draft[el.dataset.bind] = el.value.trim();
  const sel = document.getElementById('pf-source');
  if (sel && !sel.disabled) {
    draft.pinchflat_source_id = parseInt(sel.value, 10) || 0;
    draft.pinchflat_source_name = sel.selectedOptions[0]?.textContent ?? '';
  }
  const on = document.getElementById('pl-on');
  if (on) draft.playlist_enabled = on.checked;
  const name = document.getElementById('dev-name');
  if (name) draft.device_name = name.value.trim();
}

// ---------- actions ----------
async function check() {
  go('checking');
  try {
    plan = await api.Preview();
    go('preview');
  } catch (e) {
    done = splitErr(e);
    go('done');
  }
}

async function startSync(applyRemovals) {
  if (!plan.hasChanges) { go('home'); return; }
  progress = null;
  go('syncing');
  try {
    await api.StartSync(applyRemovals);
  } catch (e) {
    done = splitErr(e);
    go('done');
  }
}

const actions = {
  home: () => go('home'),
  check,
  'sync-keep': () => startSync(false),
  'sync-remove': () => startSync(true),
  cancel: () => api.CancelSync(),
  settings: () => { draft = structuredClone(state.config); pfSources = null; go('settings'); },
  'settings-cancel': () => { draft = null; go('home'); },
  'settings-save': async () => {
    readSettingsForm();
    try {
      state = await api.SaveSettings(draft);
      draft = null;
      toast('Settings saved');
      go('home');
    } catch (e) { toast(errText(e), true); }
  },
  browse: async () => {
    readSettingsForm();
    const dir = await api.ChooseFolder(draft.folder_path || '');
    if (dir) { draft.folder_path = dir; renderSettings(); }
  },
  'pf-connect': async (btn) => {
    readSettingsForm();
    btn.disabled = true; btn.textContent = 'Connecting…';
    try {
      pfSources = await api.TestPinchflat(draft.pinchflat_url, draft.pinchflat_username, draft.pinchflat_password);
      if (!pfSources.length) toast('Connected, but Pinchflat has no sources yet', true);
      else {
        toast(`Connected! Found ${plural(pfSources.length, 'playlist')}.`);
        if (!pfSources.some((s) => s.id === draft.pinchflat_source_id)) {
          draft.pinchflat_source_id = pfSources[0].id; draft.pinchflat_source_name = pfSources[0].name;
        }
      }
      renderSettings();
    } catch (e) {
      const { error, detail } = splitErr(e);
      toast(detail ? `${error} (${detail})` : error, true);
      btn.disabled = false; btn.textContent = 'Connect';
    }
  },
  'use-drive': async (btn) => {
    readSettingsForm();
    const name = draft.device_name || 'My HiBy';
    try {
      state = await api.SetupDevice(btn.dataset.root, name);
      draft.device_id = state.config.device_id;
      draft.device_name = state.config.device_name;
      toast(`${name} is ready`);
      renderDrives();
    } catch (e) { toast(errText(e), true); }
  },
};

document.addEventListener('click', (ev) => {
  const btn = ev.target.closest('[data-act], [data-src], #btn-settings');
  if (!btn || btn.disabled) return;
  if (btn.id === 'btn-settings') return actions.settings();
  if (btn.dataset.src) {
    readSettingsForm();
    draft.source_type = btn.dataset.src;
    return renderSettings();
  }
  actions[btn.dataset.act]?.(btn);
});

document.addEventListener('change', (ev) => {
  if (ev.target.id === 'pl-on') { readSettingsForm(); renderSettings(); }
});

// ---------- events from Go ----------
on('state', (s) => {
  state = s;
  if (view === 'home') renderHome();
  else if (view === 'settings') renderDrives();
});
on('sync:progress', (p) => {
  progress = p;
  if (view === 'syncing') renderSyncing();
});
on('sync:done', (d) => {
  done = d;
  plan = null;
  go('done');
});

state = await api.GetState();
if (state.syncing) go('syncing'); else go('home');
