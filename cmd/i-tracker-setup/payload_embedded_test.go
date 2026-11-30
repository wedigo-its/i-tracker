//go:build itracker_payload

// payload_embedded_test.go
// The payload as it is about to be built into a real setup

package main

// cmd/i-tracker-setup-build runs this between laying the payload out and
// building, so a setup that would refuse to install never leaves the
// workbench: every file hashes as the manifest says, i-tracker.exe is a
// Windows binary and is stamped with the version of version.txt.

import (
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"io"
	"io/fs"
	"strings"
	"testing"

	"i-tracker/internal/winsetup"
)

func TestEmbeddedPayload(t *testing.T) {
	raw, err := fs.ReadFile(payloadFS, payloadRoot+"/"+payloadVersion)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(raw))
	c, err := loadPayload(payloadFS, want)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range c.payload.Files {
		r, err := f.Open()
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		h := sha256.Sum256(body)
		if got := hex.EncodeToString(h[:]); got != f.SHA256 {
			t.Fatalf("%s hashes to %s, the manifest says %s", f.Name, got, f.SHA256)
		}
		if f.Name != winsetup.ExeName {
			continue
		}
		if !bytes.HasPrefix(body, []byte("MZ")) {
			t.Fatalf("%s is no Windows binary", f.Name)
		}
		info, err := buildinfo.Read(bytes.NewReader(body))
		if err != nil {
			t.Fatalf("%s: build info: %v", f.Name, err)
		}
		revision := ""
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				revision = s.Value
			}
		}
		if got := winsetup.VersionIn(body, revision); got != want {
			t.Fatalf("%s is stamped %q, the payload says %q: the setup could not tell its version once installed", f.Name, got, want)
		}
	}
}
