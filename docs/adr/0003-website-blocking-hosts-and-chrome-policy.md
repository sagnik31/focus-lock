# 0003. Block websites with the `hosts` file plus Chrome's `URLBlocklist` policy

- **Status:** Accepted
- **Date:** 2026-11-17 (the `hosts` layer dates from 2025-12; the Chrome policy layer was added then;
  open-tab reloads 2026-11-29)

## Context

Website blocking has to cover every browser, including private windows, without asking the
user to install anything per browser. Blocking with the `hosts` file alone leaks in two
ways. Chrome's Secure DNS (DNS over HTTPS) resolves names without reading `hosts`, and sites
with offline support can load from cache.

## Decision

- **`hosts` file as the base layer.** During a session, blocked domains and their common
  subdomains (`www.`, `m.` and known popular-site hosts, matched on a dot boundary) are
  written between a start and an end marker, then DNS is flushed. Everything outside the
  markers is left alone, also when the end marker is missing.
- **Chrome `URLBlocklist` policy as a second layer.** During a session the same sites are
  written to `HKLM\SOFTWARE\Policies\Google\Chrome\URLBlocklist`. Focus Lock records which
  entries it owns and removes only those when the session ends. Entries the user already
  had stay.
- **Leave Secure DNS alone.** The policy layer covers it, so there's no need to change the
  user's DNS settings.
- Both layers block the whole site for an address with a leading `www.`, and entries without
  a usable host name are refused.
- Both layers are reapplied every five seconds by the enforcer, so manual edits are undone.
- **Reload open Chrome tabs.** Both layers act only on the next navigation. While enforcing,
  the enforcer checks the foreground Chrome window, and if its address bar shows a blocked
  site it presses that window's Reload button through UI Automation, once per address.
  It never touches background windows, so it never takes focus.

## Alternatives considered

- **Local proxy or PAC file.** Can block by URL, but HTTPS needs a trusted root
  certificate, and apps can ignore the system proxy.
- **Browser extensions.** Precise, but there's one per browser, they can be disabled in
  seconds, and they don't load in private windows by default.
- **Windows Filtering Platform or firewall rules.** Work on IP addresses, which are shared
  and churn across CDNs. Very easy to over- or under-block.
- **Changing DNS servers or turning off Secure DNS.** Interferes with the user's network
  setup beyond the session and is easy to reverse.

## Consequences

- Blocking applies system-wide, and in Chrome it holds against Secure DNS and cached pages.
- Chrome shows "Managed by your organization" while a session is active.
- A Chrome tab already open on a blocked site is reloaded into Chrome's blocked page when it
  is in the foreground, so a background tab is caught when it is switched to. In other
  browsers and in installed web apps (no address bar), an open page stays until it is
  navigated or refreshed.
- Other Chromium browsers (Edge, Brave) and Firefox use only the `hosts` layer. Each would
  need its own policy key to get the second layer.
- Editing `hosts` and HKLM needs admin rights, so this runs in the elevated enforcer.
