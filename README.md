# Hearth — a light voice + chat prototype

Text channels with file sharing, drop-in/drop-out voice channels, and screen
sharing. Go backend, Svelte frontend, Electron desktop shell, LiveKit for media.

```
backend/   Go server: REST API, WebSocket hub, SQLite, attachment uploads, LiveKit tokens
web/       Svelte 5 + Vite frontend (also what Electron loads)
desktop/   Electron shell with a native screen/window picker (+ system audio on Windows)
tools/     local LiveKit dependency (v1.14.1, Windows, ignored by Git)
build.ps1  makes the release files in release/
```

## Host it for real (release build)

After [installing the prerequisites](#run-it-development), run `.\build.ps1` to create these files in `release/`. The examples use version 0.2.5.

| File | What |
|---|---|
| `hearth-server.exe` | The whole server in one file: web app, chat, accounts **and LiveKit** built in |
| `Hearth-Setup-0.2.5.exe` | Desktop app installer: one click, installs for the current user, no admin rights |
| `Hearth-Portable-0.2.5.exe` | Desktop app that runs without installing |

**Hosting:** copy `hearth-server.exe` to a folder of its own and double-click it. It keeps everything next to
itself: `hearth.json` (settings, written on first run with freshly generated LiveKit keys) and `data/`
(database, uploads, its HTTPS certificate). The window shows the addresses, the certificate fingerprint, the
ports to open and, while there are no accounts, the setup code for the first (admin) account. Windows
Firewall asks about `hearth-server` and `livekit-server` the first time: allow both.

**Ports** to forward on the router to this computer (and allow in the firewall):

| Port | For |
|---|---|
| **TCP 8443** | The app: pages, sign-in, chat, uploads, voice/video setup (LiveKit is reached through here at `/livekit`), and voice/video itself on networks that block the other two |
| **TCP 7881** | Voice/video media when UDP is blocked |
| **UDP 7882** | Voice/video media (the normal route) |

LiveKit's own port 7880 stays internal: don't forward it.

**Joining:** the easiest way is an **invite link** (below). Otherwise people install the desktop app and
enter the server address (`<public IP>:8443`; port 8443 is assumed if left out). The first time, the app shows
the server's certificate fingerprint and asks to trust it; it should match the one in the server window. It
remembers the server and warns if the certificate ever changes. Then they sign up with an invite code
(Settings → Invites). On the server's own computer, use `localhost:8443`. Alt shows the app menu (Add a
server…, Reload this server, Developer tools).

**Invite links:** in Server settings → Invites, fill in *Server address for invite links* once (your public
IP plus `:8443`; it's remembered, and `publicAddress` in hearth.json pre-fills it). Each invite then has
**Copy link** next to **Copy code**. The link looks like
`hearth://join?server=203.0.113.7:8443&code=ABCD-1234&fp=sha256/…`. Clicking it opens the desktop app (or
the copy that's already running), which asks once whether to add the server, trusts the certificate the
link names (so nobody compares fingerprints by hand), and opens sign-up with the code filled in. A link to a
server you already have just switches to it. The installer registers `hearth://`; the portable exe registers
it the first time it runs. Some chat apps don't make `hearth://` clickable: then paste the link into the
browser's address bar, or just send the code. The settings page warns if the address is only reachable on
your own network (`localhost`, `192.168.…`, `10.…`).

**Several servers (desktop app):** the rail on the left lists your servers (initials; hover for the name).
**+** adds one. A server's page loads the first time you open it in a session and then **stays live in the
background**, so you can be in voice on one server while reading and sending messages on another. A green
dot marks the server you're in voice on, a small white mark on the left edge means it has an unread
channel, and a red number counts unread mentions of you (servers not opened yet this session aren't connected, so they don't show it until you open them); you're in one call at a time, so joining voice on one server leaves
it on the others. Each server has its own sign-in (its own storage). Right-click a server to reload or
remove it (removing signs you out of it and forgets it). Keybinds (Settings → Voice) are shared by every
server: mute/deafen shortcuts and push to talk go to the server you're in voice on, even while you're
looking at another one. While you're in voice they also work when another program, like a game, has focus
(side mouse buttons too), and that program still gets the key. If a game runs as administrator, Windows hides its
keys from Hearth unless Hearth does too. The app remembers certificates per host name, so two servers on the same host but
different ports would conflict.

**Browsers** also work at `https://<address>:8443`, but warn about the self-signed certificate; use a real
certificate (`"tls": "files"`) if browsers matter.

**hearth.json:**

| Key | Default | |
|---|---|---|
| `listen` | `:8443` | address and port to serve on |
| `publicAddress` | `""` | your public IP or domain; added to a newly made certificate and shown in the window |
| `tls` | `self-signed` | `self-signed` (made on first run, in data/tls), `files` (use `tlsCert` + `tlsKey`, e.g. from Let's Encrypt), or `off` (only behind an HTTPS proxy: mic and screen sharing need HTTPS) |
| `dataDir` | `data` | |
| `retentionDays` | `30` | unpinned messages older than this are deleted; `0` keeps everything |
| `maxUploadMB` | `10` | images, documents and archives |
| `maxVideoMB` | `100` | videos |
| `backupEveryHours` | `24` | how often to back up automatically; `0` turns it off |
| `backupKeep` | `7` | how many backups to keep (oldest are deleted) |
| `backupCopyDir` | `""` | a second folder, ideally on another drive or synced to the cloud, that every backup is copied to (`backupKeep` applies there too, so give each server its own folder) |
| `checkForUpdates` | `true` | ask GitHub for a newer version at startup and once a day (released builds only) |
| `livekit.mode` | `bundled` | `bundled` runs the built-in LiveKit; `external` uses yours (`livekit.url`, plus `apiKey`/`apiSecret`). Point an external one's webhooks at `https://<this server>/api/livekit/webhook` (signed with that key); until it calls, who's in voice is what the apps report |
| `livekit.rtcTcpPort` / `rtcUdpPort` | `7881` / `7882` | media ports to forward |
| `livekit.nodeIp` | `""` | public IP to give callers; empty finds it automatically (via STUN) |

The bundled LiveKit is unpacked to `data/bin` and runs as a child process; closing the server closes it.
LiveKit is Apache-2.0 licensed (`LICENSE-livekit.txt`).

**Health and backups:** admins get a **Health** tab in Server settings: uptime and version, whether LiveKit
answers (and who's in which call), people online, storage used and free disk space, and the backups. A backup
is a zip of a consistent copy of the database plus every upload, written to `data/backups` a minute after the
first start and then every `backupEveryHours`; **Back up now** makes one on demand and each can be downloaded
from there. Backups in `data/` share a disk with the server: set `backupCopyDir` to have each copied somewhere else
(one made while that drive was away is copied when it's back; the Health tab says if copying fails).
To restore, stop the server and run:

```powershell
.\hearth-server.exe --restore data\backups\hearth-backup-20260101-120000.zip
```

The server first extracts to a temporary folder in the data directory. It checks the archive, SQLite database and referenced uploads before moving the old database and uploads to `data/before-restore-<time>-<suffix>`. A failed swap attempts to put the previous files back. Start the server after a successful restore. Everyone must sign in again because the restore clears old sessions.

### Recovery drill

1. Set `backupCopyDir` to this server's own folder on a second drive. Back up `hearth.json` and `data/tls` (or your configured certificate and key) separately. Restrict access to these and the backup ZIPs. They contain private data. Check Health for the latest successful backup and any creation or copy errors.
2. Click **Back up now** and confirm the new ZIP exists on the second drive. Record its timestamp and server version. Use a clean, isolated test host with enough free space for both the original and restored data.
3. Stop the test server. Check that its `dataDir`, TLS paths and backup destination point to test locations. Run the restore command above with the copied ZIP. Keep the previous files until verification is complete. If rollback fails, keep the server stopped and recover the matching database, WAL, SHM (when present) and uploads together from the reported folder.
4. Start the test server. Confirm sign-in, admin and member roles, DM history, pins, attachment downloads and voice. Check Health and record the elapsed time and any missing data. Retention runs at startup, so use recent or pinned test messages.

## Run it (development)

Use the Go version in [go.mod](backend/go.mod), Node.js 24 or newer, and Chrome or Edge for the browser tests. For Windows x64, extract [LiveKit server 1.14.1](https://github.com/livekit/livekit/releases/download/v1.14.1/livekit_1.14.1_windows_amd64.zip) into `tools/livekit` so it contains `livekit-server.exe` and `LICENSE`. This folder is ignored by Git. Run `npm ci --prefix web` and `npm ci --prefix desktop` from the project root.

```powershell
.\start-dev.ps1
```

That builds everything, then starts LiveKit (`--dev` mode: key `devkey`, secret `secret`)
and the backend with `HEARTH_DEV=1` (plain HTTP on :8080, that separate LiveKit, the web app from `web/dist`).
Don't run it at the same time as a release `hearth-server.exe`: both use ports 7880–7882. Open **http://localhost:8080** in Chrome or Edge. To test with two
users on one machine, use `http://localhost:8080` in one tab and `http://127.0.0.1:8080`
in another (different origins, so they get separate saved names).

Desktop app:

```powershell
cd desktop; npm start          # asks for a server; HEARTH_URL=http://localhost:8080 skips that
cd desktop; npm run icons                    # redraw build/icon.ico + icon.png after changing web/public/favicon.svg
cd backend; go run winres/gen.go ../desktop/build/icon.ico rsrc_windows_amd64.syso   # then put the new icon in hearth-server.exe
```

Frontend hot reload while developing: run the backend, then `cd web; npm run dev`
and open http://localhost:5173 (Vite proxies `/api`, `/ws`, `/uploads` to :8080).

## How it works

| Piece | How |
|---|---|
| Accounts | **Username** (for signing in; fixed) + password (PBKDF2-SHA256, 300k rounds), plus a **display name** that everyone sees and that can be changed any time (it defaults to the username). Display names needn't be unique: people are told apart by a permanent **account id** everywhere (`backend/account_ids.go`), and when two share a name the app shows the id after it, like `Ada#12`. Signing in sets an HttpOnly session cookie (30 days); every API call and the WebSocket use it, so identity comes from the server, never the client. **Sign-up is invite-only**: an admin (or anyone with *Create invites*) makes a code in Settings → Invites (expiry 1 h–30 days or never; 1–25 uses or unlimited; revocable), the newcomer enters it, the server checks it, then they pick a name and password; the code is spent when the account is created and Members shows who invited whom. A server with no accounts prints a one-time **setup code** in its console at startup; the account made with it is the admin. Ten wrong codes or passwords from one address (an IPv6 /64 counts as one) in 10 minutes locks that address out for a while; 50 wrong passwords for one account in an hour locks that account for addresses it hasn't been used from. Both survive a restart. Click your name (bottom left) to change your display name: messages, reactions, pins, roles and volume settings all move to the new name, everyone's screen updates live, and an open call reconnects under the new name |
| Passwords | Click your name (bottom left) → **Change password** (needs the current one; your other devices are signed out). There's no email, so everyone gets a **recovery code** at sign-up, shown once and stored hashed; My account → **Make a new recovery code** replaces it (needs the password). Without one, an admin can help: Server settings → Members → **Reset password** makes a one-time code, valid 24 hours (a newer one replaces it). If no admin can sign in either, run `hearth-server.exe --reset-password <username>` on the server's computer for the same kind of code. The person clicks **Forgot your password?** on the sign-in screen and enters either code with a new password; every old session is signed out, and a used recovery code is replaced by a new one. Wrong codes count toward the same lockout as wrong passwords |
| Moderation | **Kick members**: Server settings → Members → Kick, or right-click someone in a voice channel. The account is removed (their messages stay), they're signed out at once, and they'd need a new invite to come back. **Mute & move members**: right-click someone for **Server mute** (no microphone in any voice channel until unmuted, enforced by LiveKit; a red mic shows by their name) and **Move to** another voice channel, or drag them in the sidebar onto another voice channel. Only admins can do these to admins; nobody can do them to themselves |
| Roles | Server settings (gear, top left; needs Manage roles or Manage channels). `@everyone` is the baseline every member gets; other roles add permissions on top: Administrator, Manage roles, Manage channels, Create invites, Kick members, Send messages, Post attachments, Add reactions, Pin messages, Manage messages (delete anyone's, pin), Connect, Speak, Video (screen share and webcam), Mute & move members, Use the soundboard. Names show in their highest colored role's color. Non-admins with Manage roles can only create/edit/assign roles that grant nothing they lack, and never Administrator. Nobody can remove the last admin |
| Channel order and categories | Channels sit in **categories** (an existing server's are moved into "Text channels" and "Voice channels", so it looks as before) or above them with no category. With *Manage channels* you drag channels within and between categories, and drag categories to reorder them; hover a category for rename, delete (its channels stay) and **+** (a new channel in it); **+ Channel** and **+ Category** sit under the list. Anyone can collapse a category with its header (remembered on that device); a collapsed one still shows the open channel and your voice channel. Saved with `PUT /api/layout`; everyone's sidebar updates |
| Private channels | Settings → Channels: mark a channel private and tick the roles that may see it (admins always can). Others don't get it in the channel list, its messages, typing, pins or who's in its call, and the server refuses reads/sends/joins. Losing access mid-call removes you from the LiveKit room server-side. Speak / Share screen are enforced in the LiveKit token and updated live if your roles change |
| Drafts and retries | Switching conversations keeps separate drafts. Sends wait for a server confirmation. If confirmation is lost, press Enter to retry the unchanged draft. Hearth uses the same request ID to prevent a second copy. Attempted sends are kept in this tab's session storage until cleared. Local files may need to be attached again after a reload. |
| Chat | WebSocket `/ws` broadcasts messages; history from `GET /api/channels/{id}/messages` (SQLite, pure-Go driver, no cgo) |
| File attachments | Click the paperclip, paste or drop one file per message. Documents and archives (PDF, TXT, MD, CSV, DOCX, XLSX, PPTX, ZIP) download with their filename and show their size. Search includes filenames. They share the image size limit and the **Post attachments** permission. The server checks the extension and leading bytes, stores the file under a random name and serves it as a download. It does not scan for malware or inspect archive contents. Open files only from sources you trust. |
| Images and videos | `POST /api/upload` sniffs the real bytes: images (png/jpeg/gif/webp, `maxUploadMB`, 10 MB) and videos (MP4 and QuickTime `.mov`, saved as `.mp4`, or WebM; `maxVideoMB`, 100 MB), stored in `data/uploads`. Paste, drag-drop or the attach button; big uploads show a progress bar. GIFs animate, videos play inline with controls (seeking works: uploads are served with range requests). Browsers play H.264/AAC MP4s and VP8/VP9 WebMs; an iPhone HEVC `.mov` may only play its sound. Messages may only reference `/uploads/…` URLs. Opening a file needs a sign-in and access to a message it's in (`backend/uploads.go`); profile pictures and soundboard clips open for every member |
| Voice | Each voice channel is a LiveKit room `voice-<id>`. Clicking the channel fetches a token from `POST /api/voice/token` and connects; hang up disconnects. Mute, deafen, speaking rings |
| Who's in voice | LiveKit reports joins, leaves and screen shares to the server (signed webhooks on a loopback port), which also asks it for the full list every 30 seconds; the hub broadcasts a `state` snapshot. Joining on a second device hangs up the first and says why |
| Strict networks | With the bundled LiveKit, the app's own port also accepts media over TCP (`backend/voice_port.go` looks at the first byte of each connection and passes ICE-TCP on to LiveKit), and the app offers that route as a last resort. So whoever can open Hearth can normally talk; a server on port 443 gets through the most networks. A network that only allows web traffic through an inspecting proxy still blocks voice |
| Direct messages | Click someone in the member list, or **+** next to *Direct messages*. Only the two people can see one, administrators included; whoever runs the server could still read them in its database, as nothing is end-to-end encrypted. Every message counts as a mention; the bell in the header mutes just that person. Otherwise a text channel (`channels.dm`, `dm_members`): images, replies, reactions, pins, search and the 30-day clean-up work the same; there are no threads or calls. `POST /api/dms` |
| Markdown | `**bold**`, `*italic*` or `_italic_`, `__underline__`, `~~strike~~`, `` `code` ``, ```` ``` ```` code blocks, `> quotes`, `#`/`##`/`###` headings and `||spoilers||` (click to show). A backslash escapes a mark. Parsed into a small tree and rendered as Svelte elements, never as HTML (`web/src/lib/markdown.js`). Reply previews, pins, search results and notifications show the text without the marks |
| Edit / delete | Hover your own message → pencil / trash (or ↑ in an empty box to edit your last one). Server checks you're the author, broadcasts `message_updated` / `message_deleted`; deleting also removes the image file. Shift-click trash skips the confirm |
| Replies | Hover → reply arrow; the composer shows "Replying to X" (Esc cancels). Replies show a one-line preview of the original; click it to jump there (older pages load as needed). Stored as `messages.reply_to`; if the original is deleted the preview says so |
| Reactions | Hover → smiley for a picker (search, recently used, categories), or click an existing chip to add/remove yours. Hover a chip to see who reacted. `reactions` table; the server only accepts emoji-like strings, max 20 different emoji per message |
| Search | Search box in the channel header (Ctrl+F). Searches the open channel or all channels you can see; every word must appear; `from:name` limits to people of that name (`from:Ada#12` to one of them). Results highlight the words; clicking one opens its channel and jumps to the message. `GET /api/search?q=&channel=` (newest 50) |
| Mentions | Type `@` in the message box for people and roles (arrows + Enter/Tab, or click). Mentions are stored by permanent id, `<@12>` for a person and `<@&3>` for a role, so they always show the current name; authors are looked up by account id too, so a rename shows everywhere at once. `@everyone` needs *Manage messages* (otherwise it's sent as plain text). Mentions of you or one of your roles, and replies to your messages, highlight the message and count as mentions: a red count on the channel (and on the server in the desktop app's rail) until you read it |
| Notifications | Bell in the sidebar header, per person per server: **Notify me for** all messages, only @mentions (default) or nothing, and **Mute** the server. The bell above a channel's messages mutes just that channel. A muted channel shows no unread mark and makes no sound for ordinary messages, but mentions still ping; a muted server is silent (mention counts still show). Alerts are a sound (two notes for a mention, one soft note for other messages) plus a Windows notification in the desktop app (click opens the channel; the taskbar button flashes), or a browser notification if you allow it from the bell menu. Nothing plays for the channel you're looking at. Stored on the server (`notify_prefs`, `PUT /api/me/notify`) |
| Unread | A text channel someone else posted in since you last looked shows a bright name and a small white mark at the left edge. Opening it (or coming back to the window) puts a red **New** line above the first message you hadn't seen; while that line is scrolled out of view a bar at the top says how many are new, with **Jump** (loads older pages if needed) and **Mark as read**. The open channel counts as read while the window has focus. The server keeps each person's read position per channel (`channel_reads`, `PUT /api/channels/{id}/read`), so it carries across restarts, and your other devices update at once |
| Pins | Hover → pin icon (anyone can pin; max 50 per channel). The pin button in the channel header lists them with Jump and Unpin. `GET /api/channels/{id}/pins` |
| 30-day retention | Every hour (and at startup) the backend **hard-deletes unpinned messages older than `RETENTION_DAYS`** (default 30) with their reactions, then deletes any upload no remaining message uses (uploads under an hour old are spared, as they may be about to be sent). Open clients drop the deleted messages live. Unpinning a message that's already past the window asks first, since it will be gone within the hour. `RETENTION_DAYS=0` keeps everything |
| Microphone | Voice settings (keyboard icon, bottom left) → **Microphone**: input device, **noise suppression**, **echo cancellation** and **automatic gain** (Chromium's built-in WebRTC processing; all on by default), and **Test mic** with a level meter. Saved on that device; changes apply to a call in progress |
| Phones | Under 700 px wide the channel list becomes a drawer (☰ in the header; picking a channel closes it), the member list hides, threads and Server settings go full screen, the search box shrinks to an icon, and on touch screens tapping a message shows its actions. Works in a phone's browser; there's no mobile app |
| Loading | The app's own code is ~230 kB (80 kB compressed). LiveKit (~600 kB) is a separate file fetched when the page is idle or you first join voice. Built files in `assets/` have content hashes in their names and are cached by browsers for a year; `index.html` is always revalidated |
| Threads | Hover a message → speech-bubble button (**Create thread**) to start a side conversation on it; it opens in a panel beside the channel, starting with the message it came from. The message gets a "🧵 name · N messages" line that opens it. The channel header's **Threads** button lists the channel's threads; threads with unread messages (and the open one) show under their channel in the sidebar. A thread is a text channel with a parent (`channels.parent_id`, `root_message`), so replies, reactions, uploads, pins, search, mentions and unread all work in it, and only people who can see the channel can see its threads. Whoever wrote a thread's first message, or anyone with Manage channels, can rename it; deleting a channel deletes its threads; a thread whose starting message and replies have all expired is removed. `POST /api/messages/{id}/thread`, `PATCH /api/channels/{id}/thread` |
| Soundboard | The music-note button in a call (or the voice panel at the bottom of the sidebar). Click a sound and everyone in your voice channel hears it: the server tells each of their apps to play the file, so nothing goes through your mic. People's user volume applies to their sounds (mute someone and you won't hear their soundboard either), deafen silences it, and there's a soundboard volume slider of your own. **Add sound** takes mp3, wav, ogg, m4a or webm up to 5 seconds; a longer file gets a slider to choose which 5 seconds to keep (cut in the app and uploaded as WAV). Whoever added a sound, or an admin, can delete it. Account → **Entrance sound** / **Exit sound** replaces the join and leave chime everyone hears for you. Needs the **Use the soundboard** permission (on for @everyone); you can't play sounds while server-muted or in the AFK channel. Up to 60 sounds, 1 MB each |
| AFK channel | Server settings → Overview: pick a voice channel and a time (1–60 minutes). Anyone in voice who hasn't talked for that long is moved there (their app watches for it and moves itself), and nobody can talk in it (enforced by LiveKit); leaving it unmutes you again if it was what muted you |
| Volume | Right-click anyone (sidebar or call tile) for **user volume** and **stream volume**, 0–200%; each stream also has its own slider. Saved per listener per person (`user_volumes` table, `/api/users/{you}/volumes`), so it follows that person to any channel. Uses LiveKit `webAudioMix` so >100% works; deafen = volume 0 |
| LIVE badge | Shown next to anyone screen sharing (sidebar and tiles); clicking it joins that channel and opens their stream large |
| Screen share | `getDisplayMedia` published as a LiveKit screen-share track (1080p30, simulcast). Click a share to focus it; fullscreen button on hover. **Hide participants** under a focused stream folds the people tiles away (remembered). The **pop out** button opens the stream in a separate, resizable window you can drag to another monitor (double-click or F11 for full screen); it keeps playing while the main window shows something else, its sound still comes from the main window, and an invisible stand-in on the main page tells LiveKit how big to send it. In Electron, `setDisplayMediaRequestHandler` shows `picker.html` (screens/windows with thumbnails, optional system-audio loopback on Windows) |

## Dev config (env vars, with HEARTH_DEV=1)

`ADDR` (`:8080`), `DATA_DIR` (`data`), `WEB_DIR` (`../web/dist`),
`LIVEKIT_URL` (`ws://localhost:7880`, the address *clients* use),
`LIVEKIT_API_KEY` / `LIVEKIT_API_SECRET` (`devkey` / `secret`),
`RETENTION_DAYS` (`30`; `0` turns off deleting old messages),
`BACKUP_HOURS` (`0`, off) and `BACKUP_KEEP` (`7`).

`LIVEKIT_API_URL` (derived from `LIVEKIT_URL`: where the backend calls LiveKit to remove people / change their rights).

Tests: `cd backend; go test ./...` (accounts, invites, passwords and reset codes, backups and restore, categories and channel order, kick / server mute / move, unread channels, mentions, notification settings, usernames, duplicate names and the switch to account ids, roles and escalation rules, private channels, rename, search, retention purge, emoji check, sign-in limits, recovery codes, direct messages, voice presence, WebSocket origins).

Browser tests: `cd web; npm run build; npm run test:e2e`. They build and start throwaway servers (empty data)
and drive the Chrome, Chromium or Edge you already have, headless, as two people: setup code and invite sign-up,
recovery codes, live messages with Markdown, edit and delete, threads, search, direct messages, file downloads, channel changes during uploads, failed sends, retries and the phone drawer.
If LiveKit is in `tools/livekit` (or `LIVEKIT_BIN`) they also test voice: who's in a call, a second device, a network where
only the app's own port works, logout during a call and recovery from a copied backup. No extra packages (Node's own
test runner and the Chrome DevTools Protocol). `GO` and `CHROME_PATH` point them at Go or a browser that isn't
on PATH. A failing test leaves screenshots in `web/e2e/artifacts/`.

Desktop app tests (keybinds, updates): `cd desktop; npm test` (the keyboard hook and updater are faked, so nothing needs installing).

The [CI workflow](.github/workflows/ci.yml) runs on Ubuntu and Windows. Windows provisions LiveKit and rejects skipped tests. The [release workflow](.github/workflows/release.yml) requires both jobs, matches the tag to the desktop version, verifies the installer checksum and tests the packaged server before publishing the seven expected files.

**Desktop updates:** apps built by `release.yml` look for a newer GitHub release at startup and every 6 hours. The installed
app downloads it in the background and shows a green arrow button in the server list: click to restart into it, or it
installs when you quit. The portable exe can't replace itself, so its button opens the download page. Alt → Hearth →
*Check for updates…* checks right away. The repo has to be public. Apps you build yourself don't update unless `UPDATE_REPO`
(`owner/name`) is set for `build.ps1`. 
A released server looks for a newer release at startup and once a day, says so in its window, and puts a green dot on admins'
Server settings button. **Update** there downloads the new `hearth-server.exe`, checks it against the SHA-256 GitHub gives
for it and that it runs, makes a backup, swaps the programs (the old one stays as `hearth-server.old.exe`) and restarts;
open pages reload themselves. If something else keeps the server running (a service manager), update by hand instead. Turn the check off with `checkForUpdates` in `hearth.json`.

## Known limits

- The desktop app isn't code-signed, so Windows SmartScreen warns the first time ("More info" → "Run anyway").
  Options: [docs/code-signing.md](docs/code-signing.md).
- Somebody who is removed and comes back is a new account: their old messages stay, but aren't theirs to edit any more.
- Nothing is end-to-end encrypted: whoever runs the server could read its database.

## Testing notes

See the [longer-term testing checklist](docs/testing-readiness.md) for the v0.2.4 findings, pilot prerequisites and six-week test plan.

Notes on global push to talk and auto-update: [docs/desktop-research.md](docs/desktop-research.md).


### Windows candidate checks

Run these in PowerShell from a normal clone with the v0.2.4 tag available. Use a Windows test account. The installer test uses a random app name, separate profile and temporary installation directory. It runs the per-user NSIS installers silently, checks the installed versions and Start menu shortcut, then uninstalls the test copy.

```powershell
npm run build --prefix web
npm run test:smoke --prefix desktop
npm run test:install --prefix desktop
$output = "release/check-0.2.5-$(Get-Date -Format yyyyMMdd-HHmmss)"
.\build.ps1 -OutputDirectory $output
$env:HEARTH_TEST_SERVER = (Resolve-Path "$output/hearth-server.exe").Path
npm run test:smoke --prefix desktop
Remove-Item Env:HEARTH_TEST_SERVER
```

The smoke test checks invite handling, changed certificate warnings and notification content in the Electron shell using simulated dialog responses. It then signs up two accounts on a temporary server. It uses a generated tone and canvas, checks received audio and screen frames in Electron, then reopens both sessions. Setting `HEARTH_TEST_SERVER` selects a copy of the packaged server with its embedded web app and LiveKit. Leave it unset for source checks.

For a manual upgrade, quit Hearth, save a private copy of `%APPDATA%\Hearth` and keep the previous installer. Run `Hearth-Setup-0.2.5.exe` as the same Windows user. Check saved servers, account sessions, certificate trust, shortcuts and notifications. To roll back on a test PC, quit Hearth and rerun the previous installer. Check the profile before restoring a copy. Treat profile copies as sign-in credentials. Use disposable accounts for rollback testing because 0.2.4 has the upload privacy issue described in the checklist.

### Unattended stability checks

Run from the repository root after [setup](#run-it-development). Keep Windows awake and signed in. The tests use temporary accounts and local data. They never change power settings. Run the two commands in separate terminals to overlap them.

```powershell
npm run build --prefix web
npm run test:overnight --prefix web
```

The eight-hour check copies the web build into a temporary server directory. A writer sends six messages per minute. The same reader tab checks IDs, rendered row count, DOM nodes and JavaScript heap after garbage collection. It goes offline on minute one and every 30 minutes thereafter, catches up on pins and read state, survives a server restart halfway through and compares the latest 50 messages with a separate login at the end. The test fails if a sample gap reaches 150 seconds or the median heap in the final fifth exceeds the first fifth by over 32 MiB. This is a pilot threshold for the reader's JS heap. Process memory and operating system resources are outside this measurement.

```powershell
$env:HEARTH_TEST_SERVER = (Resolve-Path release/0.2.5/hearth-server.exe).Path
npm run test:call --prefix desktop
```

Use your build's actual server path or leave the variable unset for source testing. The two-hour call checks both clients' connection indicators, the received tone and silence after push-to-talk release about once per minute. It fails on missing audio, continued sound after release or a gap of 90 seconds. The shorter `npm run test:smoke --prefix desktop` covers recovery, attachment download, delayed microphone access, mute, screen audio, video and relaunch. Use `npm run test:install --prefix desktop -- --smoke` to run the packaged shell scripts from the isolated Windows installation before rollback.

Run `npm run test:status --prefix web` to see the latest long tests and their local report paths. Exit codes are 0 for both passed, 2 while running and 1 for failed, missing or stale results. Reports under `web/e2e/artifacts` stay out of Git. Review `status.json` and `samples.jsonl` for chat, and the final `passed` event in `events.jsonl` for voice. Create an empty file named `STOP` in the individual report directory to end that run at its next check. Stopping early counts as an incomplete test and returns a failure exit code.

## License

Hearth is available under the [MIT License](LICENSE). Each Windows release includes `LICENSE-Hearth.txt`. Choose **Hearth → Hearth license** in either desktop client, run `.\hearth-server.exe --license` or open `/LICENSE-Hearth.txt` on the server to read it.

Third-party components retain their own licenses. The bundled LiveKit server is distributed with `LICENSE-livekit.txt`, also served at `/LICENSE-livekit.txt`. Electron and Chromium notices stay with the desktop runtime.
