// main_test.go
// Tests: version parsing, the layout of the zip and the tar.gz (one folder, executable Linux binary), cleaning the output folder
// Version: 2026.11.30

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseVersion(t *testing.T) {
	v, err := parseVersion("i-Tracker v0.0.1.16+707412a (Build 2026-11-30 12:00, windows/amd64)\r\n")
	if err != nil || v != "v0.0.1.16+707412a" || fileVersion(v) != "v0.0.1.16-707412a" {
		t.Fatalf("%q %v", v, err)
	}
	for _, bad := range []string{"i-Tracker dev (Build dev, windows/amd64)", "Spherifyer v1.0.0", ""} {
		if _, err := parseVersion(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestArchives(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	files := []file{{name: "i-tracker", body: []byte("ELF"), exec: true}, {name: "README.md", body: []byte("# i-Tracker")}}

	z, err := zipFiles("i-tracker-v1", files, now)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 2 || zr.File[0].Name != "i-tracker-v1/i-tracker" || zr.File[1].Name != "i-tracker-v1/README.md" {
		t.Fatalf("zip entries %v", zr.File)
	}

	g, err := tarGz("i-tracker-v1", files, now)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(g))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	modes := map[string]int64{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		modes[h.Name] = h.Mode
	}
	if modes["i-tracker-v1/"] != 0o755 || modes["i-tracker-v1/i-tracker"] != 0o755 || modes["i-tracker-v1/README.md"] != 0o644 {
		t.Fatalf("tar modes %v", modes)
	}
}

func TestPortableStart(t *testing.T) {
	if !strings.Contains(portableStart, "cd /d \"%~dp0\"\r\n") || !strings.Contains(portableStart, "i-tracker.exe %*\r\n") || strings.Contains(portableStart, "build.cmd") {
		t.Fatalf("start.cmd:\n%s", portableStart)
	}
}

func TestCleanKeepsForeignFiles(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"i-tracker-v0-linux-amd64.tar.gz", "i-Tracker-Setup-v0.exe", "SHA256SUMS.txt", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := clean(dir); err != nil {
		t.Fatal(err)
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 1 || left[0].Name() != "notes.txt" {
		t.Fatalf("left %v", left)
	}
}
