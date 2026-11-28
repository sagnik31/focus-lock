package opentabs

import (
	"testing"
	"time"
)

func TestHostOf(t *testing.T) {
	for in, want := range map[string]string{
		"youtube.com/watch?v=x":           "youtube.com",
		"m.YouTube.com":                   "m.youtube.com",
		"https://www.reddit.com/r/golang": "www.reddit.com",
		"http://example.org:8080/a":       "example.org",
		"example.org.":                    "example.org",
		"how to focus":                    "",
		"chrome://settings":               "",
		"file:///C:/a.html":               "",
		"localhost:3000":                  "",
		"":                                "",
	} {
		if got := hostOf(in); got != want {
			t.Errorf("hostOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBlocked(t *testing.T) {
	domains := []string{"reddit.com", "youtube.com"}
	for host, want := range map[string]bool{
		"youtube.com":      true,
		"m.youtube.com":    true,
		"www.reddit.com":   true,
		"notyoutube.com":   false,
		"youtube.com.evil": false,
		"":                 false,
	} {
		if got := blocked(host, domains); got != want {
			t.Errorf("blocked(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestTrackerWaitsForPolicyThenLooks(t *testing.T) {
	var tr tracker
	now := time.Unix(1000, 0)
	tr.setDomains([]string{"youtube.com"}, now)
	if tr.needsLook(1, "YouTube", now.Add(time.Second)) {
		t.Fatal("looked before Chrome could have the new policy")
	}
	at := now.Add(policySettle)
	if !tr.needsLook(1, "YouTube", at) {
		t.Fatal("didn't look once the policy settled")
	}
	if tr.needsLook(1, "YouTube", at.Add(time.Second)) {
		t.Error("looked again at an unchanged window")
	}
	if !tr.needsLook(1, "Other tab", at.Add(time.Second)) {
		t.Error("didn't look after the title changed (tab switch)")
	}
	if !tr.needsLook(2, "Other tab", at.Add(2*time.Second)) {
		t.Error("didn't look at a different window")
	}
	if !tr.needsLook(2, "Other tab", at.Add(2*time.Second+recheck)) {
		t.Error("didn't re-check an unchanged window after a while")
	}
}

func TestTrackerNothingToBlock(t *testing.T) {
	var tr tracker
	if tr.needsLook(1, "x", time.Unix(1000, 0)) {
		t.Error("looked with an empty block list")
	}
}

func TestTrackerReloadsOncePerAddress(t *testing.T) {
	var tr tracker
	tr.setDomains([]string{"youtube.com"}, time.Unix(0, 0))
	if tr.shouldReload(1, "github.com/x") {
		t.Error("reloaded an allowed site")
	}
	if !tr.shouldReload(1, "youtube.com/watch?v=a") {
		t.Fatal("didn't reload a blocked site")
	}
	if tr.shouldReload(1, "youtube.com/watch?v=a") {
		t.Error("reloaded the blocked page again (would loop)")
	}
	if !tr.shouldReload(2, "youtube.com/watch?v=a") {
		t.Error("didn't reload the same site in another window")
	}
	if !tr.shouldReload(1, "youtube.com/watch?v=b") {
		t.Error("didn't reload another blocked tab in the same window")
	}
	if !tr.shouldReload(1, "youtube.com/watch?v=a") {
		t.Error("didn't reload after switching back to the first blocked tab")
	}
}

func TestTrackerListChangeStartsOver(t *testing.T) {
	var tr tracker
	start := time.Unix(1000, 0)
	tr.setDomains([]string{"youtube.com"}, start)
	tr.shouldReload(1, "youtube.com")
	tr.setDomains([]string{"youtube.com"}, start.Add(time.Minute)) // same list
	if tr.shouldReload(1, "youtube.com") {
		t.Error("an unchanged list reset the reload record")
	}
	changed := start.Add(2 * time.Minute)
	tr.setDomains([]string{"reddit.com", "youtube.com"}, changed)
	if tr.needsLook(1, "YouTube", changed.Add(time.Second)) {
		t.Error("looked before the changed policy settled")
	}
	if !tr.shouldReload(1, "youtube.com") {
		t.Error("a changed list didn't start over")
	}
}

func TestTrackerForget(t *testing.T) {
	var tr tracker
	tr.setDomains([]string{"youtube.com"}, time.Unix(0, 0))
	tr.shouldReload(1, "youtube.com")
	tr.shouldReload(2, "youtube.com")
	tr.forget(func(w uintptr) bool { return w == 2 })
	if _, ok := tr.reloaded[1]; ok {
		t.Error("kept a closed window")
	}
	if _, ok := tr.reloaded[2]; !ok {
		t.Error("dropped an open window")
	}
}
