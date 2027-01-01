# Hearth readiness for longer-term testing

**Decision for v0.2.4 · 2026-12-31 · `1ea5e47`** — Version 0.2.4 can send a DM upload to the wrong channel. Use a build containing the fixes below. Before inviting daily users, complete the off-drive recovery drill and smoke-test the candidate on two machines.

**Proposed scope** — One self-hosted Windows server, the installed Windows client and a Chromium browser. Start with 3–5 invited testers and run for six weeks. That crosses both the default 30-day session lifetime and the first 30-day message cleanup. Use mobile web and the portable client for spot checks. Revisit broader distribution, signing and new features after the pilot.

## Working tree verification

The Go/SQLite server, Svelte app, Electron shell and LiveKit integration cover the main daily workflows. Existing tests exercise account setup and recovery, roles and private channels, messages, DMs, threads, attachment access, voice presence, backups and server updates.

| Local Windows check | Result | Scope |
|---|---|---|
| `backend` · `go vet ./...` and `go test -count=1 ./...` | Vet clean, 48 top-level tests passed | Includes retention, restore, backup copies and permissions |
| `desktop` · `npm test` | 23 passed | MIT packaging, key handling, shortcuts, profile migration, updater and release metadata |
| `web` · `npm run build` and `npm run test:e2e` | Built, 36 passed, 0 skipped | 13 general, 9 delivery, 9 LiveKit, 3 stability and 2 Windows update checks, using temporary servers and simulated media |
| `desktop` · `npm run test:smoke` | Passed against source and rebuilt 0.2.5 server | Includes release before microphone access, restored sessions, real download bytes and synthetic media |

The browser regressions below now run with the [existing harness](../web/e2e/harness.mjs) on disposable data. The unsigned 0.2.5 files in `release/0.2.5` were built locally. The release build verified the updater repository and the installer size and SHA-512 against `latest.yml`. The desktop license dialog, HTTP license file and server `--license` output matched the repository's MIT license. The isolated installer test uses a temporary Windows app ID. The actual desktop installer still needs a pilot-PC check.

## Before inviting daily users

### 1. Keep drafts and uploads in their original conversation

**Fixed in v0.2.5.** [Browser regressions](../web/e2e/delivery.test.mjs) failed on the original code and passed after isolating draft state and capturing the send destination. Sign-out and channel removal dispose of pending work.

**Original defect in v0.2.4.** With Ada in a DM with Bob, attach a sample PNG, type a caption, press Enter and open `#general` while the upload is pending. The server recorded the post in `#general`. On a repeat with a 1.2-second upload delay, Cam, a third member outside the DM, saw the caption and loaded the image. Switching away from an unsent DM also carried its text into the public composer without posting it.

[Chat.svelte](../web/src/components/Chat.svelte) now submits the original reply and recipient after uploading. [App.svelte](../web/src/App.svelte) keeps separate [drafts](../web/src/lib/draft.svelte.js) and cancels uploads on account or access changes.

- [x] Add a three-person browser regression test with a delayed upload. Check both stored history and what the third person can see. Cover DM, private channel and thread navigation.
- [x] Capture the sender, destination, reply and attachment at submission. Scope drafts by account and conversation. Clear only the submitted draft after success. Cancel safely if the user signs out or loses access.
- [x] **Pass when** the intended conversation alone receives the post once, or the sender gets a recoverable failure. Switching conversations never exposes or overwrites another draft.

### 2. Make failed sends recoverable

**Verified.** Browser tests cover UTF-8 limits on sends and edits, a permission change mid-send and a lost acknowledgement followed by a reload and retry. The server stores one copy. Unconfirmed attempted sends use tab session storage. An interrupted upload may require selecting the local file again.

Previously a rejected 4,001-byte message emptied the composer. [api.js](../web/src/lib/api.js) now waits for [hub.go](../backend/hub.go) to confirm a write. Retrying the same request reuses its original message.

- [x] Validate encoded UTF-8 size for sends and edits, including mentions and emoji. Preserve rejected text. Correlate a pending send with a server acknowledgement or rejection and make retries safe against duplicates.
- [x] **Pass when** an oversized message, a permission change or a connection drop during send leaves one saved copy or a visible, editable failed send. Verify after reload and from a second client.

### 3. End live sessions consistently

**Verified.** [Connection tests](../backend/session_test.go) cover shared credentials and an independent device through logout, expiry, password change, reset and account removal. The [LiveKit browser suite](../web/e2e/voice.test.mjs) also verifies that logout closes the active call and returns both clients to sign-in.

[auth.go](../backend/auth.go) closes the sockets associated with a logged-out session. The server enforces the session deadline on open sockets and checks the session associated with LiveKit participants on join, revocation and reconciliation.

- [x] Add a two-tab test sharing a session, plus an independent device. Exercise logout, shortened expiry, password reset and removal while chat and voice are open. Close affected connections, leave calls and clear account-specific state.
- [x] **Pass when** affected tabs stop sending and receiving and clearly prompt for sign-in. A normal single-session logout leaves the independent device signed in.

### 4. Prove the host can recover

**Verified in disposable folders on one Windows machine.** [Backup tests](../backend/backups_test.go) restored accounts, roles, DM membership, a pin and attachment bytes from a second copy. [backups.go](../backend/backups.go) checks referenced uploads against the snapshot and refuses incomplete backups. The Health panel reports errors. A second server process restored a copied ZIP through `--restore` and passed sign-in, history, admin and LiveKit checks. This used a separate temporary directory on the same drive.

- [x] Stage and check the ZIP, SQLite database and upload references before touching the live files. Roll back failed swaps. Tests cover corrupt contents, a missing file, an invalid database, a failed copy target and simulated disk-full errors. Restoring clears old login sessions while leaving the source server and archive unchanged.
- [ ] Configure a second backup location on a separate drive. Preserve config and certificate material separately. Restore a copy on an isolated host, including a backup taken during upload deletion or retention. Check accounts, roles, pins, DMs, attachment contents and voice.
- [ ] Record the last good backup time, elapsed restore time, server version, operator and result from the independent host. Follow the [recovery procedure](../README.md#recovery-drill).
- [ ] **Pass when** a second operator can recover from the off-drive copy, identify missing files or a failed backup, and return to working data after a failed restore. Target at most 24 hours of lost changes and one hour to recover for this pilot.

### File sharing

- [x] Keep existing image and video previews. Add download-only PDF, TXT, MD, CSV, DOCX, XLSX, PPTX and ZIP attachments under the existing upload permission and image limit. Test a private file's name, bytes, download headers, search visibility, access and deletion.
- [ ] Verify the native Windows save dialog and user-selected destination. Electron already saved the expected attachment name and exact bytes to a temporary path using `will-download`.

## Before expanding the group

Run `npm run test:status --prefix web` from the project root for the [unattended checks](../README.md#unattended-stability-checks). Both long runs passed. Times below are local to the test PC. Reports use UTC.

5. [ ] **Test the Windows release.** Release 0.2.5 upgrades from v0.2.4. Keep the old installer and back up the profile before a manual downgrade.
   - [x] Desktop regressions for a clean profile, legacy cookie partitions, damaged settings recovery, portable invite registration and failed or repeated updates.
   - [x] `npm run test:install` verified NSIS install, upgrade, rollback and uninstall on Windows under a disposable app identity. Existing profile settings survived both changes.
   - [x] `npm run test:smoke` verified two isolated Electron clients, a decoded test tone, mute indication, decoded synthetic screen frames and both sessions after restart.
   - [x] [Shell regression](../desktop/shell-smoke.js) loaded the desktop main and preload scripts with a disposable profile. An invite prefilled the code and pinned the server fingerprint. With an intentionally stale pin, the changed-certificate prompt defaulted to cancel and kept the prior pin. A simulated background mention produced the expected notification title and body. Dialog responses and toast display were mocked.
   - [x] `npm run test:install -- --smoke` ran the upgraded NSIS archive's main and preload scripts in isolated development Electron before rollback. Against the packaged server, separate Electron clients verified password recovery, code rotation, session revocation, new login and saving a named attachment with exact bytes.
   - [ ] Check the Windows shell launching the actual installer identity from a link, visual prompts, notification delivery and save dialog on pilot PCs. Protocol registration and native UI interactions remain isolated or simulated in automation.
6. [ ] **Run media sessions on two networks.**
   - [x] With the packaged server, the listening Electron client decoded the tone on press, measured silence after release, simulated browser focus loss and mute, and decoded screen frames. The global keyboard test rejects held-key repeats after simulated lock. Reconnect clears push-to-talk and reapplies the mic state.
   - [x] Simulated screen sharing sends audio with the microphone muted and stops that audio when sharing ends. [Device regression](../web/e2e/voice.test.mjs) exercises input removal, a listen-only rejoin and recovery. Chrome reproduced a silent unmute after failed capture. Capturing before publishing restored the track at the listener.
   - [x] Two browser clients received each other's tracks again after restarting the server and its bundled LiveKit, explicitly disconnecting and rejoining. Electron also released push-to-talk before delayed microphone capture completed and verified that no audio track reached the listener.
   - [x] The [two-hour local call](../desktop/call-soak.mjs) passed. All 116 listener samples detected audio while transmitting and silence after key release. The longest sample interval was 62.228 seconds. Both sessions reopened. Started 2026-12-31 at 18:52 using synthetic audio, hidden Electron windows and the rebuilt 0.2.5 server. See `web/e2e/artifacts/call-OvJBRK/events.jsonl`. The earlier call was deliberately stopped to use the microphone fix.
   - [ ] Run two-hour calls across two networks with real headsets. Check global push-to-talk, lock and resume, device removal, screen audio and server restart. Record failures and recovery steps. Stop if the mic stays live.
7. [x] **Check reconnect and history under load.**
   - [x] The [hub](../backend/hub.go) disconnects a slow client on queue overflow. Go tests verify continued delivery to a healthy peer. [History](../web/src/App.svelte) keeps eight conversations and a 200-message live tail while following the latest messages. Readers can page back without losing their place.
   - [x] A [211-message regression](../web/e2e/delivery.test.mjs) checks paging, reconnect, a missed pin and message, the read marker and exact IDs against server history.
   - [x] [Short stability test](../web/e2e/soak.test.mjs) survived two simulated outages and an actual disposable server restart, then matched a fresh sign-in. Memory growth and sampling-gap failures have regression tests. An accelerated 288-message run also passed three outages, one server restart and a fresh login with an exact match on the latest 50 IDs.
   - [x] The eight-hour [overnight run](../web/e2e/soak.mjs) passed on an isolated snapshot taken before the microphone fix and licensing changes. Reviewed `web/e2e/artifacts/soak-CBxLTs/status.json` and all 481 samples in `samples.jsonl`. The longest sampling gap was 60.992 seconds, the live tail stayed at or below 200 rows and peak heap was 9.5 MiB.
8. [x] **Make release checks repeatable.** [CI](../.github/workflows/ci.yml) adds Windows with LiveKit, rejects skipped suites and exercises NSIS. [Publishing](../.github/workflows/release.yml) depends on CI, validates versions and tests the bundled server. [Setup](../README.md#windows-candidate-checks) includes Windows upgrade and rollback. Local Windows checks passed.
   - [x] [Hosted CI on main](https://github.com/robrushton/hearth/actions/runs/51245238844) passed Go vet and tests, desktop tests, web build and browser tests on Ubuntu for 0.2.4 (`1ea5e47`).
   - [x] [GitHub CI on the 0.2.5 pilot branch](https://github.com/robrushton/hearth/actions/runs/53072843600) passed on Ubuntu and Windows at `623e6a2`. Windows completed all no-skip suites and the NSIS install, upgrade, smoke, rollback and uninstall cycle.

The [initial branch run](https://github.com/robrushton/hearth/actions/runs/53068715417) passed Ubuntu and Windows Go tests. The combined Windows step stalled. The follow-up workflow separates browser, LiveKit, update, desktop and smoke suites with individual time limits.

The [split run](https://github.com/robrushton/hearth/actions/runs/53069810206) passed through LiveKit and timed out on the Windows server update test. Both update tests and the three stability checks passed on local Node 24. The fixture now closes its HTTP listener before cleanup, resolves the full temporary path and limits the replacement server shutdown wait.

The [updater rerun](https://github.com/robrushton/hearth/actions/runs/53071021865) passed both Windows server update regressions in 18 seconds. Electron failed on the hosted runner. Its synthetic test now uses a silent audio sink and software rendering in CI, with stage-specific failure diagnostics.

The [diagnostic run](https://github.com/robrushton/hearth/actions/runs/53071948854) identified a timeout during certificate rejection. The shell regression now copies settings to a separate temporary profile and confirms the fallback screen displays an error before closing. [Windows CI](https://github.com/robrushton/hearth/actions/runs/53072843600/job/164344132594) passed after this change.

The MIT packaging regression compares the license installed by NSIS with the repository copy. The licensed installer passed locally. After a hosted restart failure, restart checks now observe both clients go offline before relaunch and verify LiveKit health separately from chat connectivity.

[Licensed candidate CI](https://github.com/robrushton/hearth/actions/runs/53107589600) passed on Ubuntu and Windows at `b109692`, including installer license verification. After earlier installer and voice failures, the installer test reports the failing phase and allows more time for cold builds. The restart test waits for both clients to disconnect and LiveKit to report healthy before checking audio in both directions.

[Main CI](https://github.com/robrushton/hearth/actions/runs/53108642897), [tag CI](https://github.com/robrushton/hearth/actions/runs/53108643104) and the [release workflow](https://github.com/robrushton/hearth/actions/runs/53108643115) passed. [v0.2.5](https://github.com/robrushton/hearth/releases/tag/v0.2.5) has all seven assets. The published MIT text matched the repository, and the downloaded installer matched the size and SHA-512 in the published `latest.yml`. A local demo build with the same version requires manual replacement.

### Stability monitoring log

- 2026-12-31 19:16 local time — Chat completed 32 samples and recovered from two outages. The reader returned to 50 rows and 4.8 MiB of retained heap after the second outage. The rebuilt call completed 23 listener checks.
- 2026-12-31 20:09 local time — Chat completed 85 samples with three outages and voice passed 74 listener checks. Rendered messages reached the 200-row limit and the next simulated outage returned the reader to the 50-message tail.
- 2026-12-31 20:52 local time — The local call finished with a final pass. Chat was still running at 128 samples, 768 messages and five successful outage checks.
- 2026-12-31 22:48 local time — The same reader tab resumed after the halfway server restart and the ninth network outage. After 1,458 messages, the display had stayed within 200 rows and retained heap had peaked at 9.5 MiB.
- 2027-01-01 01:33 local time — The overnight tab had received 2,454 messages and recovered from 14 outages. The original run continues on its original source snapshot.
- 2027-01-01 02:45 local time — The eight-hour test passed after 2,886 messages, 17 simulated outages and one server restart. A fresh sign-in matched recent history. Heap grew 0.8 MiB against a 32 MiB limit.

## Pilot schedule and decision

| When | Check | Evidence to keep |
|---|---|---|
| Before day 1 | Close items 1–4 and smoke-test the candidate on two machines. Tell participants who can read stored messages, what expires and how to report a problem. | Build IDs, test results, recovery record and named operator |
| Days 1–7 | Have 3–5 people join from an invite without coaching, chat, use a DM and join a call. Complete items 5–8 before adding people. | Where help was needed, failed joins, missed notifications and open defects |
| Weeks 2–4 | If stable, expand to 8–12. Run one planned upgrade and a restore drill on a copy. Review Health weekly. | Backup age, copy errors, free space, memory trend, call drops and restart count |
| Days 30–42 | Recheck a continuously open session. Compare dated test messages, pins, shared attachments and DMs across retention. Ask what made people switch away from Hearth. | Expected vs actual deletions, reauthentication results and recurring usability issues |

**Report format** — Time and time zone, client and server versions, device, network, action, expected result, observed result, reproducibility and workaround. Use sample content and remove private messages, invite links and recovery codes from reports.

**Pause the pilot** for wrong-recipient delivery, unintended audio transmission, continued access after revocation, unexpected data loss or an unusable recovery path. Resume after reproducing the issue on test data and verifying the fix. Expand beyond the pilot after the 30-day checks, a successful upgrade and restore, and two consecutive weeks without a blocking incident or routine operator intervention.
