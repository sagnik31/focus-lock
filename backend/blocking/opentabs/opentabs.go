// Package opentabs closes the gap the other website-block layers leave: a
// Chrome tab that was already showing a site when it became blocked keeps its
// page, because the hosts file and Chrome's URLBlocklist policy only act on the
// next navigation.
//
// While a session is enforced, the enforcer looks at the Chrome window in the
// foreground. When its address bar shows a blocked site, it presses that
// window's Reload button (through UI Automation), and Chrome then shows its
// "blocked" page. Only the foreground window is touched, so a background
// window is never brought forward and the user's focus is never taken; a
// background tab is caught as soon as it is switched to, since the address bar
// then shows it.
//
// Each window is reloaded at most once per address, so a blocked page (which
// keeps the blocked address) is not reloaded over and over. After the block
// list changes, nothing is reloaded until Chrome has had time to read the new
// policy (it waits for policy changes to settle before applying them).
package opentabs

import (
	"net/url"
	"strings"
	"time"
)

const (
	// policySettle is how long after a block-list change reloads wait, so
	// Chrome has applied the new URLBlocklist (it settles policy changes for
	// about five seconds before loading them).
	policySettle = 10 * time.Second
	// recheck re-reads the address bar of an unchanged window this often, for
	// navigations that don't change the window title.
	recheck = 5 * time.Second
)

// hostOf returns the host name shown in a Chrome address bar, or "" when the
// text is not a web address (a search being typed, chrome:// pages, files).
// Chrome usually hides the scheme and "www.", so "youtube.com/watch?v=x" is
// typical; a full "https://..." form is accepted too.
func hostOf(address string) string {
	s := strings.TrimSpace(address)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return ""
	}
	lower := strings.ToLower(s)
	if i := strings.Index(lower, "://"); i >= 0 {
		if scheme := lower[:i]; scheme != "http" && scheme != "https" {
			return ""
		}
	} else {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if !strings.Contains(host, ".") {
		return ""
	}
	return host
}

// blocked reports whether host is one of domains or a subdomain of one. The
// domains are URLBlocklist patterns (browserpolicy.Patterns), which Chrome
// matches the same way.
func blocked(host string, domains []string) bool {
	if host == "" {
		return false
	}
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// tracker decides when to read a window's address bar and when to reload it.
// It has no Windows state, so it is unit-tested directly.
type tracker struct {
	domains   []string
	changedAt time.Time
	// reloaded maps a window to the address it was last reloaded on.
	reloaded map[uintptr]string

	lastWindow uintptr
	lastTitle  string
	lastLook   time.Time
}

// setDomains records the current block list. A change restarts the settle
// wait and forgets earlier reloads, so every window is judged afresh against
// the new list.
func (t *tracker) setDomains(domains []string, now time.Time) {
	if equal(domains, t.domains) {
		return
	}
	t.domains = domains
	t.changedAt = now
	t.reloaded = nil
	t.lastWindow, t.lastTitle = 0, ""
}

// needsLook reports whether the foreground window's address bar should be
// read now: it changed (window or title), or it hasn't been read for a while.
// Nothing is read while the block list is empty or Chrome may not have the
// new policy yet.
func (t *tracker) needsLook(window uintptr, title string, now time.Time) bool {
	if len(t.domains) == 0 || now.Sub(t.changedAt) < policySettle {
		return false
	}
	if window == t.lastWindow && title == t.lastTitle && now.Sub(t.lastLook) < recheck {
		return false
	}
	t.lastWindow, t.lastTitle, t.lastLook = window, title, now
	return true
}

// shouldReload reports whether a window showing address must be reloaded, and
// records it so the same window and address aren't reloaded again.
func (t *tracker) shouldReload(window uintptr, address string) bool {
	if !blocked(hostOf(address), t.domains) {
		return false
	}
	if t.reloaded[window] == address {
		return false
	}
	if t.reloaded == nil {
		t.reloaded = make(map[uintptr]string)
	}
	t.reloaded[window] = address
	return true
}

// forget drops the record of windows that no longer exist.
func (t *tracker) forget(alive func(uintptr) bool) {
	for w := range t.reloaded {
		if !alive(w) {
			delete(t.reloaded, w)
		}
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
