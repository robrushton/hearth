// Updates from GitHub releases (electron-updater).
//
// The release build writes resources/app-update.yml, naming the repo that has
// the releases; a build without it never looks for updates. The installed app
// downloads a new version in the background and installs it when you restart or
// quit. The portable exe can't replace itself, so it only says there is one.
const fs = require('node:fs');

const CHECK_EVERY = 6 * 60 * 60 * 1000;

/** The releases page named by app-update.yml, or '' if it isn't a GitHub one. */
function releasesPage(yml) {
  const field = (name) => new RegExp(`^${name}:\\s*['"]?([\\w.-]+)['"]?\\s*$`, 'm').exec(yml)?.[1];
  const owner = field('owner'), repo = field('repo');
  return field('provider') === 'github' && owner && repo ? `https://github.com/${owner}/${repo}/releases/latest` : '';
}

/**
 * load(): electron-updater's autoUpdater. onChange(state): an update turned up.
 * state: { status: '' | 'ready' | 'available', version }; 'ready' is downloaded.
 */
function createUpdater({ load, configFile, portable, onChange, log = console.error }) {
  const state = { status: '', version: '' };
  let yml = '';
  try {
    yml = fs.readFileSync(configFile, 'utf8');
  } catch {
    return { enabled: false, state, page: '', async check() {}, start() {}, install() {} };
  }
  const page = releasesPage(yml);
  if (!page) return { enabled: false, state, page: '', async check() {}, start() {}, install() {} };
  const updater = load();
  let installing = false;
  updater.autoDownload = !portable;
  updater.autoInstallOnAppQuit = !portable;
  const found = (status) => (info) => {
    Object.assign(state, { status, version: String(info.version) });
    onChange(state);
  };
  if (portable) updater.on('update-available', found('available'));
  else updater.on('update-downloaded', found('ready'));
  updater.on('error', (e) => {
    installing = false;
    log('update check failed:', e?.message ?? e);
  });

  return {
    enabled: true,
    state,
    page,
    /** The newer version's number, or '' if this is the newest. Throws if it can't tell. */
    async check() {
      const r = await updater.checkForUpdates();
      r?.downloadPromise?.catch(() => {}); // reported by 'error'
      return r?.isUpdateAvailable ? String(r.updateInfo.version) : '';
    },
    start() {
      const check = () => this.check().catch(() => {}); // offline: try again later
      check();
      setInterval(check, CHECK_EVERY).unref?.();
    },
    /** Quit, install without questions and open again. */
    install() {
      if (state.status !== 'ready' || installing) return;
      installing = true;
      try {
        updater.quitAndInstall(true, true);
      } catch (e) {
        installing = false;
        log('update install failed:', e.message);
      }
    },
  };
}

module.exports = { createUpdater, releasesPage };
