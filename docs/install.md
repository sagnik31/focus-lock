# Installing, updating and building

## Download

Get `FocusLock-Setup.exe` from
**[Releases → latest](https://github.com/sagnik31/focus-lock/releases/latest)**. Each release
also publishes `SHA256SUMS.txt` and its signature, `SHA256SUMS.txt.sig`. The installer
isn't code-signed with a certificate, so Windows SmartScreen
warns the first time you run a copy downloaded in a browser (**More info → Run anyway**).
In-app updates don't trigger that warning.

## Install

Run the installer and approve the single UAC prompt. It installs to `Program Files` (there
is no folder choice, because the elevated tasks run the exe from there) and does the
one-time elevated setup:

- adds a Defender exclusion for the install folder,
- registers the `FocusLock Enforcer` scheduled task, which runs the installed exe with
  `--enforce` at logon and starts it again within a minute if it stops,
- registers the on-demand `FocusLock Updater` task, which installs in-app updates without
  another UAC prompt,
- stores the tamper-protection secret in `HKLM` and creates the admin-only
  `%ProgramData%\FocusLock` folder.

It then starts the enforcer, with no reboot needed. If setup fails, Setup says so. On a first
install the app then runs in reduced mode. The log is `%TEMP%\FocusLock-setup.log`.

> Strong (tamper-resistant) mode assumes the signed-in user is a local administrator. On a
> standard-user account, or when another account's admin password is used, Setup says so and
> skips the enforcement setup. The app still runs, in reduced mode with a per-user `HKCU`
> secret. If an older version set up strong mode this way, uninstall and install again.
>
> Moving from reduced to strong mode keeps your settings and history. A config that can't be
> verified is kept as `%APPDATA%\FocusLock\config.json.rejected`.

## Update

Install once. After that the app updates itself.

- **Weekly releases.** Every Sunday a GitHub Actions workflow takes the latest `main`, runs
  the same checks as CI (Go vet, staticcheck and tests; the frontend typecheck, lint and
  tests), and publishes a release. Weeks with no changes are skipped.
  Versions are calendar versions `YYYY.M.D.N` (tag `vYYYY.M.D.N`).
- **In the app.** Click **Updates** in the header. The app also checks quietly on start, at
  most once a day. **Download** fetches the new installer and verifies it against the
  release's signed checksums, refusing a release that isn't signed with the Focus Lock
  release key. **Install and restart** installs it without a UAC prompt, through the
  `FocusLock Updater` task. Setup closes Focus Lock and reopens it on the new version with your
  settings, history and schedules intact. If Setup doesn't go ahead, the app stays open and
  says so. Without that task (reduced mode, or an install
  older than 2026-11-20) it asks for administrator approval once per update instead.
- **Not during a session.** You can check and download at any time, but installing is refused
  while a timer lock or a schedule window is active, or when Focus Lock can't tell
  whether one is (Setup run by hand still goes on in that case, so a broken install can be
  repaired).
- **By hand.** Running a newer `FocusLock-Setup-<version>.exe` over the existing install does
  the same thing. Running an older one rolls back.

## Optional: make Chrome follow the block list at once

Chrome re-reads its policies only when Windows sends a Group Policy notification, and otherwise
every 15 minutes. So after a session ends, a blocked site can stay blocked in an open Chrome for
up to 15 minutes, and a newly blocked one can stay reachable just as long. By hand, **Reload
policies** on `chrome://policy` skips the wait.

`scripts/chrome_policy_reload.ps1` does it automatically. It is separate from Setup. In an
administrator PowerShell, from a checkout of this repository:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\chrome_policy_reload.ps1 -Install
```

This registers a `FocusLock Chrome Policy Reload` task that checks Chrome's block list every two
seconds and sends the notification when it changes. If the PC was asleep when a session ended, that
happens shortly after it wakes. The installer checks that the notification arrives, and removes
everything again if it doesn't.

- The task runs all the time as SYSTEM, because Windows refuses the notification from an elevated
  process. It runs a copy of the script in `Program Files` that only admins can change.
- It logs to `reload.log` in `%ProgramFiles%\FocusLock Chrome Policy Reload`.
- Uninstalling Focus Lock doesn't remove it. Run the script with `-Uninstall` instead of
  `-Install`. After changing the script, run `-Install` again to update the copy.

## Uninstall

Uninstall from **Settings → Apps**. It stops the enforcer and the app and removes the
scheduled tasks, any active `hosts` block and Chrome policy entries, the `HKLM` and `HKCU`
state, the Defender exclusion, `%APPDATA%\FocusLock` and `%ProgramData%\FocusLock`. The
log is `%TEMP%\FocusLock-uninstall.log`.

## Build from source

Prerequisites: [Go](https://go.dev/dl/) 1.24+, [Node.js](https://nodejs.org/) 22.13+ (CI
uses 24), and the Wails CLI:

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@v2.11.0   # matches go.mod
wails doctor      # checks WebView2 and the rest of the toolchain
wails build       # writes build/bin/focus-lock.exe
wails dev         # hot-reloading dev mode
```

### Build the installer

This needs the [Inno Setup 6](https://jrsoftware.org/isdl.php) compiler on `PATH` or in its
default location:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\build_installer.ps1
```

This writes `installer\Output\FocusLock-Setup-<version>.exe`, `FocusLock-Setup.exe` and
`SHA256SUMS.txt` (the release workflow adds the signature). A local build is installer
version `0.0.0.0` and the app reports `dev`, which never offers updates. Pass `-Version
YYYY.M.D.N` to stamp a release version into the app, the installer and the exe's file and
product version.

A manual test checklist for the installer and updates is in
[`installer/TESTING.md`](../installer/TESTING.md).

### Manual setup without the installer

For a dev build, run `scripts\deploy.ps1` first so the exe exists in `%APPDATA%\FocusLock`
(don't mix this with an installed copy). Then run the setup script, which elevates itself
with one UAC prompt:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\install_setup.ps1 -ExePath "$env:APPDATA\FocusLock\focus-lock.exe"
```
