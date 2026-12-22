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

## Auto-update from GitHub releases

`release.yml` already publishes the installer and portable exe to a GitHub release when a tag is pushed. Two ways to
use that:

1. **electron-updater (recommended for the installed app).** Add `"publish": { "provider": "github", "owner": …, "repo": … }`
   to the electron-builder config. The build then also writes `latest.yml`, which `release.yml` already uploads.
   At startup the app checks it, downloads the new installer in the background, and installs on the next restart
   (or on "Restart now"). The NSIS installer supports this; the portable exe doesn't (nothing installs it).
   Needs the `electron-updater` npm package and the GitHub owner/repo. The repo must be public, or the app would
   need a token.
2. **No new package.** On startup, ask `https://api.github.com/repos/<owner>/<repo>/releases/latest` for the
   newest tag. If it's newer than `app.getVersion()`, show a "Hearth x.y is out — Download" note that opens the
   release page. Covers the portable exe too, but people install by hand.

The plan: (1) for installed copies, (2) for the portable exe. The server can do (2) as well: its Health page can
show "a newer hearth-server.exe is available". Unsigned builds still get the SmartScreen warning on a manual
install. electron-updater checks the signature of a new update against the one installed, so code signing can
be added later without breaking updates.
