const fs = require('node:fs');
const path = require('node:path');

function normalizeAddress(input) {
  let value = String(input || '').trim().replace(/\/+$/, '');
  if (!value) return '';
  const bare = !/^[a-z][a-z0-9+.-]*:\/\//i.test(value);
  try {
    const u = new URL(bare ? 'https://' + value : value);
    if (!['https:', 'http:'].includes(u.protocol) || u.username || u.password) return '';
    if (bare && !u.port) u.port = '8443';
    return u.origin;
  } catch {
    return '';
  }
}

function loadProfile(file) {
  let saved = {};
  for (const name of [file, file + '.bak']) {
    try {
      const parsed = JSON.parse(fs.readFileSync(name, 'utf8'));
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) continue;
      saved = parsed;
      break;
    } catch {} // New profile or interrupted write. Try the last good copy.
  }
  const servers = Array.isArray(saved.servers)
    ? saved.servers.filter(x => x && typeof x.origin === 'string' && normalizeAddress(x.origin) === x.origin)
        .map(x => ({ origin: x.origin, name: String(x.name || ''), partition: typeof x.partition === 'string' ? x.partition : '' }))
    : [];
  // The first single-server client kept its cookies in the default partition.
  const legacy = normalizeAddress(saved.server);
  if (!servers.length && legacy) servers.push({ origin: legacy, name: '', partition: '' });
  return {
    servers,
    active: servers.some(s => s.origin === saved.active) ? saved.active : servers[0]?.origin ?? '',
    pins: saved.pins && typeof saved.pins === 'object' && !Array.isArray(saved.pins) ? saved.pins : {},
    keybinds: { mute: '', deafen: '', ptt: '', pushToTalk: false, ...saved.keybinds },
  };
}

function saveProfile(file, profile) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  const tmp = file + '.tmp';
  fs.writeFileSync(tmp, JSON.stringify(profile, null, 2), { flush: true });
  fs.renameSync(tmp, file);
  // Keep the same generation so removing a server removes it from both copies.
  try {
    fs.copyFileSync(file, tmp);
    fs.renameSync(tmp, file + '.bak');
  } catch (err) {
    console.warn('Could not save fallback settings', err.message);
  }
}

// Portable and installed copies share an invite scheme. Preserve a working
// installed handler even when the portable program is launched afterwards.
async function registerProtocol(app, protocol, portable, exists = fs.existsSync) {
  if (!app.isPackaged) return;
  if (!portable) return app.setAsDefaultProtocolClient(protocol);
  const current = await app.getApplicationInfoForProtocol(protocol + '://join').catch(() => null);
  if (current?.path && path.win32.basename(current.path).toLowerCase() === 'hearth.exe' && exists(current.path)) return;
  return app.setAsDefaultProtocolClient(protocol, portable, []);
}

module.exports = { normalizeAddress, loadProfile, saveProfile, registerProtocol };
