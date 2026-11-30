// iperfbundle.go
// The iperf3 for Windows that the installer and the portable zip ship: a pinned build, fetched and checked by hash
// Version: 2026.11.30

// Package iperfbundle supplies the files of the iperf3 Windows build that i-Tracker ships next to i-tracker.exe
// (decided 2026-11-30): the service runs as LocalSystem, which has no winget, so a missing iperf3 could not be
// installed after the setup. The build is ar51an/iperf3-win-builds (the one winget installs as ar51an.iPerf3),
// pinned by version and SHA-256. It is fetched once into a cache folder, never kept in git. Vendor tooling for
// cmd/i-tracker-setup-build and cmd/i-tracker-package; i-tracker itself does not import it.
package iperfbundle

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The pinned build. A new one: change the four values, run "go test ./internal/iperfbundle -run TestFetch" with
// network (it is skipped without IPERFBUNDLE_ONLINE=1) and check iperf3.exe --version on Windows.
const (
	Version   = "3.22.1"
	CygwinVer = "3.6.12"
	URL       = "https://github.com/ar51an/iperf3-win-builds/releases/download/3.22.1/iperf-3.22.1-win64.zip"
	ZipSHA256 = "e6e4121d5bff91d13a07dc84c7cadf222cca93a5adcec3df21a03ca384604962"
)

// fileSHA256 are the files taken from the zip, with their hashes. Nothing else of the zip is shipped.
var fileSHA256 = map[string]string{
	"iperf3.exe":  "5b41d8bcf410bcfbb1189806fac6983118ba047f5149d6dbf423ff86ab591f1e",
	"cygwin1.dll": "ed9d5379061e5de79c3375cc62246c2142ea1c97d94f4d16bfbea6fb1b7fc889",
}

// Names are the shipped file names, in install order (the DLL before the program that needs it).
var Names = []string{"cygwin1.dll", "iperf3.exe", LicenseName}

// LicenseName is the text with the licences of iperf3 and Cygwin, next to the two binaries.
const LicenseName = "iperf3-licenses.txt"

// File is one file to ship.
type File struct {
	Name string
	Data []byte
}

//go:embed licenses/*.txt
var licenses embed.FS

// Files returns cygwin1.dll, iperf3.exe and the licence text, from the cached zip in cacheDir or after
// downloading it there. Every hash is checked: a wrong zip or file fails, it is never shipped.
func Files(cacheDir string) ([]File, error) {
	zipData, err := fetch(cacheDir)
	if err != nil {
		return nil, err
	}
	r, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return nil, fmt.Errorf("iperf3 zip: %w", err)
	}
	got := map[string][]byte{}
	for _, f := range r.File {
		name := filepath.Base(f.Name)
		if _, ok := fileSHA256[name]; !ok || f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("iperf3 zip %s: %w", name, err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, 64<<20))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("iperf3 zip %s: %w", name, err)
		}
		if sum := hash(data); sum != fileSHA256[name] {
			return nil, fmt.Errorf("iperf3 zip %s: sha256 %s, want %s", name, sum, fileSHA256[name])
		}
		got[name] = data
	}
	text, err := LicenseText()
	if err != nil {
		return nil, err
	}
	var out []File
	for _, name := range Names {
		if name == LicenseName {
			out = append(out, File{Name: name, Data: text})
			continue
		}
		data, ok := got[name]
		if !ok {
			return nil, fmt.Errorf("iperf3 zip lacks %s", name)
		}
		out = append(out, File{Name: name, Data: data})
	}
	return out, nil
}

// fetch returns the zip from the cache, or downloads it into the cache when it is missing or does not match.
func fetch(cacheDir string) ([]byte, error) {
	cached := filepath.Join(cacheDir, filepath.Base(URL))
	if data, err := os.ReadFile(cached); err == nil && hash(data) == ZipSHA256 {
		return data, nil
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(URL)
	if err != nil {
		return nil, fmt.Errorf("download iperf3 %s: %w", Version, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download iperf3 %s: HTTP %d", Version, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("download iperf3 %s: %w", Version, err)
	}
	if sum := hash(data); sum != ZipSHA256 {
		return nil, fmt.Errorf("download iperf3 %s: sha256 %s, want %s", Version, sum, ZipSHA256)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(cached, data, 0o644); err != nil {
		return nil, err
	}
	return data, nil
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// LicenseText is iperf3-licenses.txt: where the binaries come from, where their sources are, and the licences
// in full (iperf3 BSD-3-Clause including the cJSON licence, the Cygwin licence with its linking exception, LGPLv3, GPLv3).
func LicenseText() ([]byte, error) {
	var b strings.Builder
	b.WriteString("iperf3 " + Version + " for Windows, shipped with i-Tracker\r\n")
	b.WriteString("==========================================\r\n\r\n")
	b.WriteString("i-Tracker runs iperf3.exe for its measurements. iperf3.exe and cygwin1.dll in this folder are the\r\n")
	b.WriteString("unchanged Windows build " + Version + " of ar51an/iperf3-win-builds:\r\n  " + URL + "\r\n")
	b.WriteString("  sha256 of the zip: " + ZipSHA256 + "\r\n\r\n")
	b.WriteString("iperf3 (ESnet, Lawrence Berkeley National Laboratory) is licensed under the BSD 3-Clause License\r\n")
	b.WriteString("below. Source: https://github.com/esnet/iperf (tag " + Version + ").\r\n\r\n")
	b.WriteString("cygwin1.dll is the Cygwin runtime " + CygwinVer + ", licensed under the GNU Lesser General Public License\r\n")
	b.WriteString("version 3 or later with the Cygwin linking exception (texts below). You may replace it with another\r\n")
	b.WriteString("compatible build. Its complete source code is available from the Cygwin project:\r\n")
	b.WriteString("  https://cygwin.com/git/?p=newlib-cygwin.git (tag cygwin-" + CygwinVer + ")\r\n")
	b.WriteString("  https://cygwin.com/packages/summary/cygwin-src.html\r\n")
	b.WriteString("On request we send you a copy of that source code for the cost of shipping: its@wedigo.it.\r\n")
	for _, part := range []struct{ title, file string }{
		{"iperf3: BSD 3-Clause License", "iperf3-LICENSE.txt"},
		{"Cygwin: licence and linking exception (winsup/CYGWIN_LICENSE)", "cygwin-CYGWIN_LICENSE.txt"},
		{"GNU Lesser General Public License, version 3", "lgpl-3.0.txt"},
		{"GNU General Public License, version 3", "gpl-3.0.txt"},
	} {
		text, err := licenses.ReadFile("licenses/" + part.file)
		if err != nil {
			return nil, err
		}
		b.WriteString("\r\n\r\n----------------------------------------------------------------------\r\n")
		b.WriteString(part.title + "\r\n")
		b.WriteString("----------------------------------------------------------------------\r\n\r\n")
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(string(text), "\r\n", "\n"), "\n", "\r\n"))
	}
	return []byte(b.String()), nil
}
