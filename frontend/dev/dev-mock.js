// Fake Go backend for working on the UI in a normal browser:
//   ./scripts/ui-preview.sh   (serves dist/ + this file on :8765)
// Query parameters pick a scenario: ?unplugged ?fresh ?nochanges ?blocked ?fail ?nospace

const q = new URLSearchParams(location.search);
const listeners = {};
const emit = (name, data) => (listeners[name] ?? []).forEach((cb) => cb(data));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const vol = {
  root: '/run/media/sam/HIBY', label: 'HIBY', fsType: 'exfat', removable: true,
  totalBytes: 31_900_000_000, freeBytes: 18_400_000_000, looksHiBy: true,
  marker: q.has('fresh') ? null : { id: 'dev1', name: "Sam's HiBy" },
};
const other = { root: '/run/media/sam/KINGSTON', label: 'KINGSTON', fsType: 'vfat', removable: true, totalBytes: 16e9, freeBytes: 9e9, looksHiBy: false };

let config = {
  source_type: 'folder', folder_path: '/mnt/media/youtube/playlist', pinchflat_url: '', pinchflat_username: '', pinchflat_password: '',
  pinchflat_source_id: 0, pinchflat_source_name: '', device_id: q.has('fresh') ? '' : 'dev1', device_name: q.has('fresh') ? '' : "Sam's HiBy",
  music_folder: 'YouTube Music', playlist_enabled: true, playlist_name: 'YouTube Music', playlist_path_style: 'relative', playlist_order: 'newest_first',
};

function state() {
  const vols = q.has('unplugged') ? [] : [vol, other];
  const connected = vols.find((v) => v.marker && v.marker.id === config.device_id) ?? null;
  const problems = [];
  if (!config.folder_path) problems.push('Choose the music folder to sync from.');
  if (!config.device_id) problems.push('Plug in the HiBy and set it up.');
  return { config, problems, volumes: vols, connected, syncing: false, configPath: '/home/sam/.config/hiby-sync/config.json', version: 'dev' };
}

const songs = (titles) => titles.map((t) => ({ title: t, path: t + '.m4a', size: (3 + Math.random() * 5).toFixed(1) + ' MB' }));

window.runtime = {
  EventsOn(name, cb) { (listeners[name] ??= []).push(cb); return () => {}; },
};

window.go = { main: { GUI: {
  async GetState() { return state(); },
  async SaveSettings(c) { config = { ...c }; return state(); },
  async ChooseFolder() { return '/mnt/nas/media/playlist'; },
  async TestPinchflat(url) {
    await sleep(600);
    if (!url) throw new Error('Enter the Pinchflat server address');
    return [{ id: 3, name: 'Sam', url: 'https://music.youtube.com/playlist?list=PL1' }, { id: 4, name: 'Lofi Beats' }];
  },
  async SetupDevice(root, name) {
    vol.marker = { id: 'dev1', name }; vol.root = root; config.device_id = 'dev1'; config.device_name = name; return state();
  },
  async Preview() {
    await sleep(900);
    if (q.has('nochanges')) return { deviceName: "Sam's HiBy", add: [], update: [], remove: [], keepCount: 128, hasChanges: false, enoughSpace: true, copySize: '0 B', freeSpace: '18.4 GB' };
    return {
      deviceName: "Sam's HiBy", deviceRoot: vol.root, musicDir: vol.root + '/YouTube Music', source: config.folder_path,
      add: songs(['Espresso - Sabrina Carpenter', 'Golden - HUNTR/X, EJAE, AUDREY NUNA, REI AMI', 'Good Luck, Babe! - Chappell Roan', 'Birds of a Feather - Billie Eilish', 'Feather - Sabrina Carpenter']),
      update: [],
      remove: q.has('noremove') ? [] : songs(['Old Song I Got Tired Of', 'Baby Shark (Remix)']),
      keepCount: 121,
      removalsBlocked: q.has('blocked'),
      blockedReason: q.has('blocked') ? "The music source is empty. This usually means the server or network folder isn't connected, so nothing will be removed from the device." : '',
      warnings: [], copySize: '31.2 MB', freeSpace: '18.4 GB', enoughSpace: !q.has('nospace'), hasChanges: true,
    };
  },
  async StartSync(applyRemovals) {
    (async () => {
      const n = 5;
      if (applyRemovals) for (let i = 1; i <= 2; i++) { emit('sync:progress', { stage: 'removing', current: 'Old song', index: i, count: 2 }); await sleep(300); }
      for (let i = 1; i <= n; i++) {
        for (let b = 0; b <= 4; b++) {
          emit('sync:progress', { stage: 'copying', current: ['Espresso', 'Golden', 'Good Luck, Babe!', 'Birds of a Feather', 'Feather'][i - 1], index: i, count: n, bytesDone: ((i - 1) * 4 + b) * 1.5e6, bytesTotal: n * 4 * 1.5e6 });
          await sleep(120);
        }
      }
      emit('sync:progress', { stage: 'playlist', current: 'YouTube Music' });
      await sleep(300);
      if (q.has('fail')) {
        emit('sync:done', { result: { added: 2, updated: 0, removed: 0, totalSongs: 123, failed: [] }, error: "Couldn't copy to the HiBy. Was it unplugged? Plug it back in and try again.", detail: 'write /run/media/sam/HIBY/YouTube Music/Golden.m4a: no such device' });
      } else {
        emit('sync:done', { result: { added: 4, updated: 0, removed: applyRemovals ? 2 : 0, kept: 121, totalSongs: applyRemovals ? 125 : 127, failed: [{ title: 'Feather', error: 'could not read from source: connection reset by peer' }] } });
      }
    })();
  },
  CancelSync() {},
} } };
