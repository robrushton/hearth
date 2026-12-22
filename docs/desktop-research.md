# Desktop research: global push to talk and auto-update

## Global push to talk without a helper program (done)

Built with **uiohook-napi**, a system-wide keyboard and mouse hook that runs inside the Electron main process, the
approach Discord is generally understood to take. See `desktop/global-keys.js`. It handles push to talk, mute and deafen:

- It reports presses and releases, and side mouse buttons, without taking the key from the game.
- It runs only while you're in voice with a keybind set. Keys that aren't bound are dropped, never stored or sent.
- While a Hearth page has focus the page handles the keys, so typing in chat doesn't open the mic.
- The mic stays open 20 ms after release (`RELEASE_DELAY` in `web/src/lib/voice.svelte.js`).
- If the hook can't start, mute and deafen fall back to Electron's `globalShortcut`, and push to talk needs focus.

Known limits: Windows hides keys pressed in a program running as administrator unless Hearth runs as administrator
too. If the release is missed that way, the mic stays open until the key is pressed and released again. Antivirus
tools sometimes flag keyboard hooks.

Considered instead: polling `GetAsyncKeyState` through koffi (lighter, Windows only), and `globalShortcut` alone (no
key release, takes the key from games, no mouse buttons).

## Auto-update from GitHub releases (done)

Built with **electron-updater**; see `desktop/updater.js`. `release.yml` passes the repo's name to `build.ps1`
(`UPDATE_REPO`), which bakes it into the app and produces `latest.yml` (version and SHA-512 of the installer). The app
reads that file from the newest release, and refuses a download that doesn't match.

- The repo has to be public. With a private one, every copy of the app would have to carry a token that can read it.
- The builds aren't code-signed, so trust rests on HTTPS and on who can publish releases in the repo. Signing would
  add a publisher check and remove the SmartScreen warning on the first install.
- The portable exe only links to the download.
- Not built: a "newer server available" note on the server's Health page.
