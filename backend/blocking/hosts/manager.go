package hosts

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	startMarker  = "#### FOCUS LOCK START ####"
	endMarker    = "#### FOCUS LOCK END ####"
	redirectIP   = "127.0.0.1"
	redirectIPv6 = "::1"
)

// Popular sites map for robust subdomain blocking
var popularSites = map[string][]string{
	"facebook.com":  {"www.facebook.com", "m.facebook.com", "touch.facebook.com", "l.facebook.com", "static.xx.fbcdn.net"},
	"instagram.com": {"www.instagram.com", "m.instagram.com", "l.instagram.com", "api.instagram.com"},
	"twitter.com":   {"www.twitter.com", "m.twitter.com", "mobile.twitter.com", "api.twitter.com"},
	"x.com":         {"www.x.com", "m.x.com", "mobile.x.com", "api.x.com"},
	"youtube.com":   {"www.youtube.com", "m.youtube.com", "music.youtube.com"},
	"tiktok.com":    {"www.tiktok.com", "m.tiktok.com", "v16-web.tiktok.com"},
	"reddit.com":    {"www.reddit.com", "old.reddit.com", "new.reddit.com", "i.reddit.com"},
	"netflix.com":   {"www.netflix.com", "api-global.netflix.com"},
}

// Block writes the given domains to the hosts file between our markers.
// It backs up the existing block if possible (not implemented here for simplicity, but good practice).
func Block(domains []string) error {
	hostsPath := getHostsPath()

	// Ensure we can write to it (remove ReadOnly if set)
	if err := ensureWritable(hostsPath); err != nil {
		return fmt.Errorf("failed to make hosts writable: %w", err)
	}

	content, err := os.ReadFile(hostsPath)
	if err != nil {
		return err
	}

	lines := strings.Split(dropZeroed(string(content)), "\n")
	newLines := stripBlock(lines)

	// Generate new block
	expanded := ExpandDomains(domains)
	block := []string{startMarker}
	for _, domain := range expanded {
		block = append(block, fmt.Sprintf("%s %s", redirectIP, domain))
		block = append(block, fmt.Sprintf("%s %s", redirectIPv6, domain))
	}
	block = append(block, endMarker)

	// Append block to clean lines
	finalContent := strings.Join(append(newLines, block...), "\n")

	// Nothing changed. The enforcer calls this on its polling loop, so in the
	// steady state the hosts file already holds exactly this block; skip the
	// write and the DNS flush instead of rewriting the system file every few
	// seconds (and launching ipconfig every few seconds).
	if finalContent == string(content) {
		return nil
	}

	if err := writeHosts(hostsPath, finalContent); err != nil {
		return err
	}

	// Flush DNS Cache (hidden window; see flushDNS)
	flushDNS()
	return nil
}

// Unblock removes our section from the hosts file.
func Unblock() error {
	hostsPath := getHostsPath()

	// Ensure we can write to it
	if err := ensureWritable(hostsPath); err != nil {
		return fmt.Errorf("failed to make hosts writable: %w", err)
	}

	content, err := os.ReadFile(hostsPath)
	if err != nil {
		return err
	}

	lines := strings.Split(dropZeroed(string(content)), "\n")
	newLines := stripBlock(lines)

	finalContent := strings.Join(newLines, "\n")

	// No Focus Lock block (or zeroed data) was present, so there is nothing to
	// remove. Skip the write and the DNS flush: when the enforcer is idle it
	// calls Unblock on every slow tick, and without this guard that launched ipconfig (a console
	// program, so a window flashed) every few seconds for no reason.
	if finalContent == string(content) {
		return nil
	}

	if err := writeHosts(hostsPath, finalContent); err != nil {
		return err
	}

	// Flush DNS Cache (hidden window; see flushDNS)
	flushDNS()
	return nil
}

// stripBlock returns lines without the Focus Lock section. When the end marker
// is missing (a write was cut short), only lines Focus Lock wrote are removed:
// the rest of the file belongs to someone else. Must match Remove-FocusLockLines
// in scripts/install_setup.ps1.
func stripBlock(lines []string) []string {
	at := func(i int) string { return strings.TrimSpace(lines[i]) }
	var out []string
	n := len(lines)
	for i := 0; i < n; {
		switch at(i) {
		case endMarker:
			i++
			continue
		case startMarker:
		default:
			out = append(out, lines[i])
			i++
			continue
		}
		j := i + 1
		for j < n && at(j) != startMarker && at(j) != endMarker {
			j++
		}
		if j < n && at(j) == endMarker {
			i = j + 1
			continue
		}
		// No end marker: drop the redirect pairs that follow, and a last line
		// that was cut off.
		i++
		for i < j {
			domain, ok := strings.CutPrefix(at(i), redirectIP+" ")
			if ok && i+1 < j && (at(i+1) == redirectIPv6+" "+domain ||
				(i+2 == n && strings.HasPrefix(redirectIPv6+" "+domain, at(i+1)))) {
				i += 2
			} else if i+1 == n && (ok || strings.HasPrefix(redirectIP, at(i))) {
				i++
			} else {
				break
			}
		}
	}
	return out
}

// zeroedRun matches the zero bytes an interrupted write can leave. A hosts file
// never contains them; the minimum length keeps UTF-16 text, which has single
// ones, intact.
var zeroedRun = regexp.MustCompile(`\x00{4,}`)

// dropZeroed removes zeroed data, so a damaged hosts file is repaired by the next
// write instead of being carried along. Must match Remove-HostsBlock in
// scripts/install_setup.ps1.
func dropZeroed(content string) string {
	return zeroedRun.ReplaceAllString(content, "")
}

// writeHosts replaces the hosts file in one step: the new content is flushed to
// disk in a temporary file next to it, which then takes its place. A crash or
// power cut leaves the old file or the new one, never an empty or zeroed one.
// The temporary file gets the folder's permissions, as the hosts file does.
//
// Another program can hold the file in a way that forbids replacing it. Then it
// is written in place, which is less safe but keeps blocking (and unblocking)
// working.
func writeHosts(path, content string) error {
	// Follow a link rather than replacing it with a plain file.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if err := replaceFile(path, content); err == nil {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	return writeAndClose(f, content)
}

func replaceFile(path, content string) error {
	f, err := os.CreateTemp(filepath.Dir(path), "hosts.focuslock-*.tmp")
	if err != nil {
		return err
	}
	if err = writeAndClose(f, content); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// writeAndClose writes content and flushes it to disk before closing.
func writeAndClose(f *os.File, content string) error {
	_, err := f.WriteString(content)
	return errors.Join(err, f.Sync(), f.Close())
}

func ensureWritable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	// Check if ReadOnly bit is set
	if info.Mode().Perm()&0200 == 0 {
		// Attempt to add Write permission (0644 or just add 0200)
		return os.Chmod(path, 0644)
	}
	return nil
}

// ExpandDomains takes a list of input domains and returns a comprehensive list including subdomains.
func ExpandDomains(inputs []string) []string {
	unique := make(map[string]bool)

	for _, raw := range inputs {
		domain := BaseDomain(raw)
		if domain == "" {
			continue
		}

		// 1. Generic Expansion
		unique[domain] = true
		unique["www."+domain] = true
		unique["m."+domain] = true
		unique["mobile."+domain] = true

		// 2. Popular Site Expansion
		// Does the domain equal a popular root or sit under it? The check
		// needs the dot boundary: a bare suffix test matched "netflix.com"
		// and "dropbox.com" against "x.com" and blocked X as well.
		for root, subs := range popularSites {
			if domain == root || strings.HasSuffix(domain, "."+root) {
				for _, sub := range subs {
					unique[sub] = true
				}
			}
		}
	}

	result := make([]string, 0, len(unique))
	for k := range unique {
		result = append(result, k)
	}
	// Sorted so the generated hosts block is identical from call to call.
	// Block compares the new file against the current one to skip no-op
	// writes; with Go's randomised map order the block differed every time,
	// so the enforcer rewrote the hosts file and flushed DNS on every tick
	// (and collided with other readers: "being used by another process").
	sort.Strings(result)
	return result
}

// CleanDomain normalises user input ("https://www.x.com/path", " x.com ")
// to a bare hostname. It returns "" when the input has no usable host.
func CleanDomain(input string) string { return cleanDomain(input) }

// BaseDomain is CleanDomain without a leading "www.", so "www.example.org"
// covers the whole site in every blocking layer.
func BaseDomain(input string) string {
	domain := cleanDomain(input)
	if rest, ok := strings.CutPrefix(domain, "www."); ok && strings.Contains(rest, ".") {
		return rest
	}
	return domain
}

// ValidSite reports whether input names a website that can be blocked: it
// must have a host name with a dot in it.
func ValidSite(input string) bool {
	host := cleanDomain(input)
	return strings.Contains(strings.Trim(host, "."), ".") && !strings.ContainsAny(host, " \t\r\n#:")
}

func cleanDomain(input string) string {
	input = strings.TrimSpace(input)
	if input == "" {
		return ""
	}
	// Add a scheme only when there is none. Checking for a leading "http"
	// instead dropped real domains that start with it ("httpbin.org" parsed
	// with an empty host) and mangled upper-case schemes ("HTTPS://X.COM"
	// became host "HTTPS").
	if !strings.Contains(input, "://") {
		input = "http://" + input
	}
	u, err := url.Parse(input)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func getHostsPath() string {
	system32 := os.Getenv("SystemRoot") + "\\System32"
	return filepath.Join(system32, "drivers", "etc", "hosts")
}
