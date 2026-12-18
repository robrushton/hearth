# Desktop research: global push to talk and auto-update

## Global push to talk without a helper program

**Today:** mute and deafen shortcuts work anywhere through Electron's `globalShortcut`. Push to talk works only
while a Hearth window has focus, because `globalShortcut` can't do push to talk:

- It reports key presses, never releases, so there is no way to know when to stop talking.
- It takes the key away from other programs. Push to talk on a game key would break the game.
- It can't bind mouse buttons, and side mouse buttons are the most common push-to-talk keys.

Everything that does better runs native code inside the Electron main process. No separate helper program is needed:

| Option | How | Notes |
|---|---|---|
| **koffi + `GetAsyncKeyState` (recommended)** | koffi is an FFI library: it calls Windows functions straight from JavaScript, with no compiler needed. Every ~15 ms while in voice, poll `user32.GetAsyncKeyState(vk)` for the bound key and send press/release to the page on a change. | About 30 lines. Sees keys and mouse buttons (`VK_XBUTTON1/2`) without taking them from the game. Polling one key costs nothing measurable, and it runs only while push to talk is on and you're in voice. Windows only, the platform we ship. One npm package with prebuilt binaries. |
| uiohook-napi | Native module wrapping a low-level keyboard/mouse hook; gives keydown/keyup events for everything | Event-driven and cross-platform. Heavier, it sees every key typed system-wide, and antivirus tools sometimes flag low-level hooks. Native binaries must match the Electron version. |
| koffi + `SetWindowsHookEx(WH_KEYBOARD_LL)` | Same hook, written by hand | Same as uiohook-napi with more code to own. A hook that answers slowly is silently removed by Windows. |
| `globalShortcut` with a timer | Treat the press as "talk for N ms", refreshed by key repeat | Key repeat doesn't reach `globalShortcut` reliably. It still takes the key and has no mouse buttons. Not worth it. |

The web side already handles press and release (`ptt:press` → `voice.setTalking`). Only the main process needs a
source of press and release events, so the change is small. Next step: add koffi to `desktop/package.json`.
This needs your OK to download it.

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
