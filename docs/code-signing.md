# Code signing the desktop app (looked up December 2026)

Unsigned, Windows SmartScreen says "unrecognized app" the first time Hearth is run after a download.

**Signing doesn't make that go away by itself.** Microsoft's page on [SmartScreen reputation][smartscreen] says a signed
new file still warns until it has built up a reputation, which "can take several weeks and hundreds of clean installs",
and that the expensive EV certificates no longer skip this. What signing changes at once is that the warning names a
verified publisher, and that the auto-updater can check who made an update.

| Option | Cost | Needs |
|---|---|---|
| Leave it unsigned | nothing | People click "More info" → "Run anyway" once |
| [Azure Artifact Signing][quickstart] | from $9.99 a month ([source][smartscreen]) | A paid Azure subscription and an ID check (1 to 30 business days). Individuals: US and Canada only |
| [SignPath Foundation][signpath] | free | An OSI-approved open source license for the whole project, two-factor sign-in, a published signing policy. The publisher shown is SignPath Foundation |
| Microsoft Store | not looked into | The one route that avoids the warning entirely, according to Microsoft |

For a group of friends, leaving it unsigned is reasonable: a small group won't reach the download counts that quiet
SmartScreen. If Hearth is ever offered to strangers, SignPath fits best once the repo has a license.

Nothing is set up for signing in `build.ps1` or `release.yml`; electron-builder supports it once there is a certificate or account.

[smartscreen]: https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/smartscreen-reputation
[quickstart]: https://learn.microsoft.com/en-us/azure/artifact-signing/quickstart
[signpath]: https://signpath.org/terms
