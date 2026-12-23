package hosts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDropZeroed(t *testing.T) {
	zeros := strings.Repeat("\x00", 8810)
	cases := map[string]string{
		"127.0.0.1 a.test\r\n":        "127.0.0.1 a.test\r\n",
		zeros:                         "",
		"10.0.0.1 nas\n" + zeros:      "10.0.0.1 nas\n",
		zeros + "\n10.0.0.1 nas\n":    "\n10.0.0.1 nas\n",
		"#\x00 \x00a\x00\r\x00\n\x00": "#\x00 \x00a\x00\r\x00\n\x00", // UTF-16
		"":                            "",
	}
	for in, want := range cases {
		if got := dropZeroed(in); got != want {
			t.Errorf("dropZeroed(%.20q...) = %.20q, want %.20q", in, got, want)
		}
	}
}

// checkHosts fails unless dir holds only the hosts file, with this content.
func checkHosts(t *testing.T, dir, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, "hosts"))
	if err != nil || string(got) != want {
		t.Fatalf("hosts = %q (%v), want %q", got, err, want)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestWriteHostsReplacesContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	if err := os.WriteFile(path, []byte("a much longer old file\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := writeHosts(path, "new\n"); err != nil {
		t.Fatal(err)
	}
	checkHosts(t, dir, "new\n")
}

// A program that has the file open can stop it from being replaced (Go opens
// files on Windows without delete sharing). It must still be updated.
func TestWriteHostsWhileOpenElsewhere(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	if err := os.WriteFile(path, []byte("old\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := writeHosts(path, "new\n"); err != nil {
		t.Fatal(err)
	}
	checkHosts(t, dir, "new\n")
}
