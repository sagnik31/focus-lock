# Focus Lock

A Windows app and website blocker you can't talk yourself out of. Once a focus session
starts it stays in force until the timer runs out: closing the window, killing the process,
editing its settings or changing the system clock won't end it. Under the hood it is a small
exercise in privilege separation and tamper resistance: an elevated enforcer that restarts
itself, an HMAC-signed config, and one pure policy function that lets a running session
get stricter but never weaker.

Go backend, React/TypeScript UI, packaged with [Wails](https://wails.io/).

<p align="center">
  <img src="docs/images/session.png" width="49%" alt="An active focus session: time remaining, an emergency unlock with two uses left, and the blocked apps and websites">
  <img src="docs/images/setup.png" width="49%" alt="The main window: a duration picker with Start focus, and the list of blocked apps">
</p>
<p align="center"><sub>The app's own UI, shown with sample data.</sub></p>

## What it shows

- **Privilege separation.** The UI runs as the user. Enforcement runs in a separate elevated
  process started by a scheduled task that repeats every minute, so a killed enforcer is back
  within a minute and resumes the session.
  ([ADR 0002](docs/adr/0002-enforcer-as-scheduled-task.md))
- **Tamper-evident state.** The config is HMAC-SHA256 signed. In strong mode the secret is
  readable only by SYSTEM and Administrators, so the UI can't sign: it sends each change as
  a request that the enforcer validates and commits. ([ADR 0005](docs/adr/0005-signed-config-enforcer-as-sole-signer.md),
  [`backend/storage`](backend/storage))
- **One pure, tested policy.** Every config change goes through
  `storage.ApplyOperation(cfg, op, now)`, which allows only strengthening during a session
  and validates all input, so the frontend is not a trust boundary.
  ([ADR 0006](docs/adr/0006-strengthen-only-operation-policy.md),
  [`operations_test.go`](backend/storage/operations_test.go))
- **Trusted time.** Sessions are measured on an NTP-anchored monotonic clock, so moving the
  system clock does nothing. ([ADR 0007](docs/adr/0007-trusted-time-ntp-monotonic.md),
  [`backend/clock`](backend/clock))
- **Safe file access from an elevated process.** The enforcer reaches the user's
  `%APPDATA%` folder only through an impersonated, de-elevated token, so a planted link
  can't redirect an elevated write. ([`backend/userfs`](backend/userfs))
- **Layered website blocking.** The `hosts` file, Chrome's `URLBlocklist` policy, and a UI
  Automation pass that reloads a Chrome tab already open on a newly blocked site.
  ([ADR 0003](docs/adr/0003-website-blocking-hosts-and-chrome-policy.md),
  [`backend/blocking`](backend/blocking))
- **Signed, silent updates.** Releases with ed25519-signed checksums, built automatically
  each week there are changes. An elevated updater task installs them without a UAC prompt
  and trusts nothing the user can write.
  ([ADR 0009](docs/adr/0009-silent-updates-via-updater-task.md),
  [`backend/updater`](backend/updater))
- **Engineering hygiene.** CI runs `go vet`, staticcheck, Go tests, `tsc`, ESLint and Vitest
  on every push ([`ci.yml`](.github/workflows/ci.yml)), and the major decisions are written
  down as [architecture decision records](docs/adr/README.md).

## How it works

```mermaid
flowchart LR
    UI["UI window<br/>runs as the user"]
    Req[("request file")]
    Task["Scheduled task<br/>every minute"]
    Enf["Enforcer<br/>elevated, sole signer"]
    Pol{{"ApplyOperation<br/>strengthen-only policy"}}
    Cfg[("signed config<br/>HMAC-SHA256")]
    Clk["Trusted clock<br/>NTP + monotonic"]
    Apps["Terminate blocked<br/>processes, every 500 ms"]
    Web["hosts file + Chrome policy,<br/>every 5 s"]

    UI -- "change request" --> Req --> Enf
    Task -- "starts / restarts" --> Enf
    Enf --> Pol --> Cfg
    Clk --> Enf
    Enf --> Apps
    Enf --> Web
```

The same `focus-lock.exe` runs as the UI or, with `--enforce`, as the headless enforcer.
While a lock or schedule window is active, the enforcer closes blocked programs (by exe name
every 500 ms, by product metadata every 5 s), rewrites the website blocks and records
stats. [docs/architecture.md](docs/architecture.md) covers the processes, the enforcement
loop, config integrity, the operation policy and a code map.

## Design trade-offs

- **A scheduled task, not a Windows service or anti-kill tricks.** A service runs in session
  0, cut off from the user's processes and profile. Marking the process critical caused blue screens. The
  cost: killing the enforcer buys up to a minute.
- **Poll and terminate, not IFEO or AppLocker.** The `Debugger` registry trick is flagged by
  antivirus, and AppLocker isn't on Windows Home. A blocked app can run for about half a
  second. ([ADR 0004](docs/adr/0004-app-blocking-by-polling-and-termination.md))
- **`hosts` plus browser policy, not a proxy or extension.** A proxy needs a trusted root
  certificate, and an extension can be switched off in seconds. Chrome gets both layers;
  other browsers get only `hosts`.
- **Deter, don't defeat.** The threat model is a tempted user, not a determined admin. Safe
  Mode or deleting the scheduled task gets around it, and that is accepted.

## Features

- Timed sessions: a preset, an exact duration, or "focus until" a date and time (up to 365
  days).
- Recurring schedules, including overnight windows.
- App blocking, with programs Windows needs protected from being blocked.
- Website blocking with category presets, your own groups and recently used sites.
- Optional VPN blocking, so a VPN can't route around the block.
- Two one-minute emergency unlocks per session.
- Import of block lists, groups and schedules, plus an Insights panel with streaks, focus
  time and most-blocked apps.

## Status and limits

Released automatically each week there are changes, since November 2026 (first release
2026-11-19). Windows only. Strong (tamper-resistant) mode needs the signed-in user to be a
local administrator; on a standard-user account it runs in a reduced mode that is easier to
tamper with. The policy, storage, blocking and updater code have Go tests, and the UI's
logic has Vitest tests. Enforcement on a live machine, the installer and the UI itself are
checked by hand with [installer/TESTING.md](installer/TESTING.md).

> Focus Lock closes blocked programs (unsaved work in them is lost) and edits the system
> `hosts` file. Use it on your own machine and understand it before starting a long
> session. It is provided as-is, without warranty.

## How this was built

I built Focus Lock with Claude Code as a pair programmer. I designed the tamper-resistance
model and the strengthen-only policy, recorded each decision in an
[ADR](docs/adr/README.md), set the tests that hold the policy, and reviewed the changes.
[CLAUDE.md](CLAUDE.md) holds the rules every change must keep, whoever writes it, and CI
runs the Go and frontend checks on every push.

## Install

Download **`FocusLock-Setup.exe`** from
[Releases → latest](https://github.com/sagnik31/focus-lock/releases/latest), run it and
approve the one UAC prompt. After that the app updates itself. Updating, uninstalling and
the standard-user caveat are in [docs/install.md](docs/install.md).

## Build from source

You need Go 1.24+, Node.js 22.13+ and the
[Wails CLI](https://v2.wails.io/docs/gettingstarted/installation/).

```bash
git clone https://github.com/sagnik31/focus-lock.git
cd focus-lock
wails build        # build/bin/focus-lock.exe
```

The installer build and the full check list are in
[docs/install.md](docs/install.md#build-from-source) and [CLAUDE.md](CLAUDE.md).

## Documentation

- [Architecture](docs/architecture.md): processes, the enforcement loop, config integrity,
  the operation policy, trusted time and a code map.
- [Architecture decision records](docs/adr/README.md): why it's built this way and what
  else was considered.
- [Install, update and build](docs/install.md)
- [Installer test checklist](installer/TESTING.md)
- [CLAUDE.md](CLAUDE.md): conventions and checks for contributors and coding agents.

## License

[MIT](LICENSE)
