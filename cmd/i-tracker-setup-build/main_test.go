// main_test.go
// The pure parts of the setup build: names, version output, payload layout, pruning
// Version: 2026.11.30

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"i-tracker/internal/iperfbundle"
)

func TestSetupFileName(t *testing.T) {
	if got := setupFileName("v1.0.12.61+88512ed"); got != "i-Tracker-Setup-v1.0.12.61-88512ed.exe" {
		t.Fatal(got)
	}
	if got := setupFileName("v1.0.12.61+88512ed-dirty"); got != "i-Tracker-Setup-v1.0.12.61-88512ed-dirty.exe" {
		t.Fatal(got)
	}
}

func TestParseVersionOutput(t *testing.T) {
	v, d, err := parseVersionOutput("i-Tracker v1.0.12.61+88512ed (Build 2026-11-10 23:25, windows/amd64)\r\n")
	if err != nil || v != "v1.0.12.61+88512ed" || d != "2026-11-10 23:25" {
		t.Fatalf("%q %q %v", v, d, err)
	}
	if _, _, err := parseVersionOutput("Acmefyer v1.0.0"); err == nil {
		t.Fatal("another product accepted")
	}
}

func TestPruneSetups(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"i-Tracker-Setup-v1.0.12.61-88512ed.exe", "i-Tracker-Setup-v1.0.11.57-b129586.exe",
		"i-tracker.exe", "GoDesk-Setup-v0.0.1.exe", "i-Tracker-Setup-notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := pruneSetups(dir, "i-Tracker-Setup-v1.0.12.61-88512ed.exe")
	if err != nil || !slices.Equal(removed, []string{"i-Tracker-Setup-v1.0.11.57-b129586.exe"}) {
		t.Fatalf("%v %v", removed, err)
	}
}

func TestWritePayload(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// The notices are read relative to the repository root.
	t.Chdir(filepath.Join(root, "..", ".."))
	dir := filepath.Join(t.TempDir(), "payload")
	extra := []iperfbundle.File{{Name: "cygwin1.dll", Data: []byte("MZ dll")}, {Name: "iperf3.exe", Data: []byte("MZ iperf3")},
		{Name: iperfbundle.LicenseName, Data: []byte("licences")}}
	if err := writePayload(dir, []byte("MZ program"), "v1.0.12.61+88512ed", extra); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "manifest.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{" i-tracker.exe\n", " i-tracker-setup-notices.txt\n", " iperf3.exe\n", " cygwin1.dll\n", " iperf3-licenses.txt\n"} {
		if !strings.Contains(string(manifest), want) {
			t.Errorf("manifest without %q:\n%s", want, manifest)
		}
	}
	notices, err := os.ReadFile(filepath.Join(dir, "i-tracker-setup-notices.txt"))
	if err != nil || !strings.Contains(string(notices), "SIL OPEN FONT LICENSE") || !strings.Contains(string(notices), "The Go Authors") {
		t.Fatalf("notices %v", err)
	}
	for _, name := range []string{"i-tracker.exe.gz", "iperf3.exe.gz", "cygwin1.dll.gz", "iperf3-licenses.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("payload lacks %s (binaries compressed, texts plain)", name)
		}
	}
}
