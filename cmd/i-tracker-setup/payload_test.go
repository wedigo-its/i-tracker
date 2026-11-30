// payload_test.go
// A payload is read before anything on the machine changes, so whatever is wrong with it shows here
// Version: 2026.11.30

package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"i-tracker/internal/winsetup"
)

const testVersion = "v1.0.12.61+88512ed"

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := io.WriteString(w, s); err != nil {
		t.Fatal(err)
	}
	w.Close()
	return b.Bytes()
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func good(t *testing.T) fstest.MapFS {
	return fstest.MapFS{
		"payload/manifest.txt":     {Data: []byte(sum("program") + " i-tracker.exe\n" + sum("license") + " LICENSE\n")},
		"payload/version.txt":      {Data: []byte(testVersion + "\n")},
		"payload/i-tracker.exe.gz": {Data: gz(t, "program")},
		"payload/LICENSE":          {Data: []byte("license")},
	}
}

func TestLoadPayload(t *testing.T) {
	c, err := loadPayload(good(t), testVersion)
	if err != nil {
		t.Fatal(err)
	}
	if c.payload.Version.String() != testVersion || len(c.payload.Files) != 2 {
		t.Fatalf("payload %+v", c.payload)
	}
	exe := c.payload.Files[0]
	if !exe.Exec || exe.Name != winsetup.ExeName || exe.SHA256 != sum("program") {
		t.Fatalf("exe %+v", exe)
	}
	r, err := exe.Open()
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(body) != "program" {
		t.Fatalf("the program did not unpack: %q %v", body, err)
	}
	if lic := c.payload.Files[1]; lic.Exec {
		t.Fatalf("license %+v", lic)
	}
}

func TestRejectBadPayload(t *testing.T) {
	if _, err := loadPayload(nil, testVersion); !errors.Is(err, errNoPayload) {
		t.Fatalf("no payload: %v", err)
	}
	if _, err := loadPayload(good(t), "dev"); err == nil {
		t.Fatal("a setup without a version would compare wrongly with every installation")
	}
	if _, err := loadPayload(good(t), "v1.0.12.62+1234567"); err == nil || !strings.Contains(err.Error(), "payload is version") {
		t.Fatalf("a payload of another version: %v", err)
	}
	cases := map[string]string{
		"no program":    sum("license") + " LICENSE\n",
		"missing file":  sum("program") + " i-tracker.exe\n" + sum("x") + " nothing.dll\n",
		"path in name":  sum("x") + ` ..\..\evil.exe` + "\n",
		"slash in name": sum("x") + " sub/evil.exe\n",
		"setup copy":    sum("program") + " i-tracker.exe\n" + sum("x") + " i-tracker-setup.exe\n",
		"short hash":    "aa i-tracker.exe\n",
		"short line":    sum("program") + "\n",
	}
	for name, manifest := range cases {
		m := good(t)
		m["payload/manifest.txt"] = &fstest.MapFile{Data: []byte(manifest)}
		if _, err := loadPayload(m, testVersion); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	m := good(t)
	delete(m, "payload/manifest.txt")
	if _, err := loadPayload(m, testVersion); err == nil || !strings.Contains(err.Error(), "manifest") {
		t.Fatalf("no manifest: %v", err)
	}
}

func TestSelfFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "setup.exe")
	if err := os.WriteFile(p, []byte("me"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := selfFile(p)
	if err != nil || f.Name != winsetup.SetupExeName || f.SHA256 != sum("me") || !f.Exec {
		t.Fatalf("%+v %v", f, err)
	}
}

func TestFlags(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"--version"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), name) {
		t.Fatalf("--version: %d %q", code, out.String())
	}
	if code := run([]string{"extra"}, &out, &errOut); code != 2 {
		t.Fatalf("an argument: %d", code)
	}
	if code := run([]string{"--no-such-flag"}, &out, &errOut); code != 2 {
		t.Fatalf("an unknown flag: %d", code)
	}
}
