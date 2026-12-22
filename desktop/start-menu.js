// Windows wants apps that show notifications to have a Start menu shortcut
// carrying their app id; the name and icon on the notification come from it.
// (Some versions show notifications without one, but it isn't promised.) The
// installer makes one; the portable exe makes its own here, and corrects it if
// the exe is moved.

const path = require('node:path').win32; // only used on Windows; the tests also run on Linux

/** Returns true if it wrote the shortcut. deps: { shell, existsSync, log } */
function ensureStartMenuShortcut({ exe, appId, programsDir }, { shell, existsSync, log = () => {} }) {
  const lnk = path.join(programsDir, 'Hearth.lnk');
  let old = null;
  try {
    if (existsSync(lnk)) old = shell.readShortcutLink(lnk);
  } catch {
    // unreadable: replace it
  }
  if (old) {
    const same = old.target?.toLowerCase() === exe.toLowerCase();
    if (same && old.appUserModelId === appId) return false;
    // An installed Hearth's shortcut works for the portable one too (same app id).
    if (!same && old.appUserModelId === appId && existsSync(old.target)) return false;
  }
  const ok = shell.writeShortcutLink(lnk, old ? 'replace' : 'create', {
    target: exe,
    cwd: path.dirname(exe),
    description: 'Hearth',
    appUserModelId: appId,
  });
  if (!ok) log(`couldn't write ${lnk}; Windows may not show notifications`);
  return ok;
}

module.exports = { ensureStartMenuShortcut };
