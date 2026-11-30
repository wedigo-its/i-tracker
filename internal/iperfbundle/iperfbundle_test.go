// iperfbundle_test.go
// Tests: a cached zip is checked by hash, the shipped files and the licence text
// Version: 2026.11.30

package iperfbundle

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLicenseTextHasEveryLicence(t *testing.T) {
	text, err := LicenseText()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{Version, URL, ZipSHA256, "BSD 3-Clause", "cJSON", "Linking Exception",
		"GNU LESSER GENERAL PUBLIC LICENSE", "GNU GENERAL PUBLIC LICENSE", "cygwin-" + CygwinVer, "its@wedigo.it"} {
		if !bytes.Contains(text, []byte(want)) {
			t.Errorf("licence text lacks %q", want)
		}
	}
	if bytes.Contains(bytes.ReplaceAll(text, []byte("\r\n"), nil), []byte("\n")) {
		t.Error("licence text has bare LF line ends")
	}
}

// A cached zip that does not match the pinned hash is not used: without network the fetch then fails.
func TestWrongCachedZipIsRefused(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.Create("iperf3.exe")
	f.Write([]byte("not iperf3"))
	w.Close()
	if err := os.WriteFile(filepath.Join(dir, filepath.Base(URL)), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("IPERFBUNDLE_ONLINE") == "1" {
		t.Skip("online: the fetch would replace the cache")
	}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	if _, err := Files(dir); err == nil {
		t.Fatal("a zip with the wrong hash was accepted")
	}
}

// TestFetch downloads the pinned build and checks every file (network: IPERFBUNDLE_ONLINE=1).
func TestFetch(t *testing.T) {
	if os.Getenv("IPERFBUNDLE_ONLINE") != "1" {
		t.Skip("set IPERFBUNDLE_ONLINE=1 to download the pinned iperf3 build")
	}
	files, err := Files(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != strings.Join(Names, ",") {
		t.Fatalf("files %v, want %v", names, Names)
	}
}
