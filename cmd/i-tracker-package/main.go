// main.go
// Packs a release of i-Tracker for GitHub: the Windows setup, a portable Windows zip, Linux archives, SHA256SUMS.txt
// Version: 2026.11.30

// Command i-tracker-package takes what "build.cmd package" built (the
// windows/amd64 release binary, the Linux binaries and the setup) and lays out
// the files of a GitHub release in _release\packages\:
//
//	i-Tracker-Setup-<version>.exe                   the installer (cmd/i-tracker-setup)
//	i-tracker-<version>-windows-amd64-portable.zip  i-tracker.exe, iperf3.exe, cygwin1.dll, iperf3-licenses.txt, config.example.yaml,
//	                                                start.cmd, README.md, LICENSE, THIRD-PARTY-NOTICES.md
//	i-tracker-<version>-linux-amd64.tar.gz          i-tracker (0755), config.example.yaml, README.md, LICENSE, THIRD-PARTY-NOTICES.md
//	i-tracker-<version>-linux-arm64.tar.gz          the same for arm64
//	SHA256SUMS.txt                                  the digests of the four files, as sha256sum writes them
//
// Every archive holds one folder, i-tracker-<version>, so it unpacks into a
// folder of its own. The version is the one the Windows binary reports with
// -version, "+" written as "-" as in the setup's name; "dev" is refused. The
// portable start.cmd is not the start.cmd of the repository (that one builds
// first): it starts i-tracker.exe from its own folder, so config.yaml and the
// data land next to it. Vendor tool; it is not shipped.
//
// Usage (from the repository root, after build.cmd release linux setup):
//
//	go run ./cmd/i-tracker-package [-release _release] [-out _release\packages]
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"i-tracker/internal/iperfbundle"
)

// portableStart is start.cmd of the portable zip (CRLF, cmd.exe needs it).
const portableStart = "@echo off\r\n" +
	"rem start.cmd - starts i-Tracker from this folder: config.yaml and the data are created next to it.\r\n" +
	"rem The web interface is at http://localhost:8000. Stop it with Ctrl+C or by closing the window.\r\n" +
	"cd /d \"%~dp0\"\r\n" +
	"i-tracker.exe %*\r\n"

// docs are the files every archive carries from the repository root.
var docs = []string{"config.example.yaml", "README.md", "LICENSE", "THIRD-PARTY-NOTICES.md"}

// file is one entry of an archive.
type file struct {
	name string
	body []byte
	exec bool
}

func main() {
	fl := flag.NewFlagSet("i-tracker-package", flag.ExitOnError)
	rel := fl.String("release", "_release", "folder with i-tracker.exe, linux-amd64, linux-arm64 and the setup")
	out := fl.String("out", filepath.Join("_release", "packages"), "output folder")
	_ = fl.Parse(os.Args[1:])
	made, err := pack(*rel, *out, time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	for _, m := range made {
		fmt.Println(m)
	}
}

// pack writes the release files into out and returns their names with sizes.
func pack(rel, out string, now time.Time) ([]string, error) {
	winExe := filepath.Join(rel, "i-tracker.exe")
	report, err := exec.Command(winExe, "-version").Output()
	if err != nil {
		return nil, fmt.Errorf("%s -version: %w", winExe, err)
	}
	version, err := parseVersion(string(report))
	if err != nil {
		return nil, err
	}
	name := fileVersion(version)
	setup := filepath.Join(rel, "i-Tracker-Setup-"+name+".exe")
	if _, err := os.Stat(setup); err != nil {
		return nil, fmt.Errorf("no setup of this version (%s): build it with build.cmd setup", setup)
	}
	common, err := readDocs(".")
	if err != nil {
		return nil, err
	}
	if err := clean(out); err != nil {
		return nil, err
	}
	folder := "i-tracker-" + name

	exe, err := os.ReadFile(winExe)
	if err != nil {
		return nil, err
	}
	win := []file{{name: "i-tracker.exe", body: exe}, {name: "start.cmd", body: []byte(portableStart)}}
	// iperf3 for Windows next to i-tracker.exe, as in the setup (2026-11-30). Linux installs it from the distribution.
	iperf, err := iperfbundle.Files(filepath.Join(rel, "cache"))
	if err != nil {
		return nil, err
	}
	for _, f := range iperf {
		win = append(win, file{name: f.Name, body: f.Data})
	}
	win = append(win, common...)
	outputs := map[string][]byte{}
	if outputs[folder+"-windows-amd64-portable.zip"], err = zipFiles(folder, win, now); err != nil {
		return nil, err
	}
	for _, arch := range []string{"amd64", "arm64"} {
		bin, err := os.ReadFile(filepath.Join(rel, "linux-"+arch, "i-tracker"))
		if err != nil {
			return nil, fmt.Errorf("linux/%s binary: %w (build it with build.cmd linux)", arch, err)
		}
		lin := append([]file{{name: "i-tracker", body: bin, exec: true}}, common...)
		if outputs[folder+"-linux-"+arch+".tar.gz"], err = tarGz(folder, lin, now); err != nil {
			return nil, err
		}
	}
	if outputs[filepath.Base(setup)], err = os.ReadFile(setup); err != nil {
		return nil, err
	}

	names := make([]string, 0, len(outputs))
	for n := range outputs {
		names = append(names, n)
	}
	sort.Strings(names)
	var sums bytes.Buffer
	var made []string
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(out, n), outputs[n], 0o644); err != nil {
			return nil, err
		}
		h := sha256.Sum256(outputs[n])
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), n)
		made = append(made, fmt.Sprintf("%s (%d bytes)", n, len(outputs[n])))
	}
	if err := os.WriteFile(filepath.Join(out, "SHA256SUMS.txt"), sums.Bytes(), 0o644); err != nil {
		return nil, err
	}
	return append(made, "SHA256SUMS.txt"), nil
}

// parseVersion reads "i-Tracker v0.0.1.16+707412a (Build 2026-11-30 12:00, windows/amd64)".
func parseVersion(s string) (string, error) {
	f := strings.Fields(s)
	if len(f) < 2 || f[0] != "i-Tracker" {
		return "", fmt.Errorf("unexpected -version output %q", strings.TrimSpace(s))
	}
	if !strings.HasPrefix(f[1], "v") {
		return "", fmt.Errorf("the binary reports %q, no release version: build it with build.cmd from a tagged checkout", f[1])
	}
	if strings.HasSuffix(f[1], "-dirty") {
		fmt.Fprintln(os.Stderr, "warning: a -dirty build, do not publish it")
	}
	return f[1], nil
}

// fileVersion is the version in a file name: a "+" has no place in a URL.
func fileVersion(v string) string { return strings.ReplaceAll(v, "+", "-") }

func readDocs(root string) ([]file, error) {
	var out []file
	for _, n := range docs {
		b, err := os.ReadFile(filepath.Join(root, n))
		if err != nil {
			return nil, err
		}
		out = append(out, file{name: n, body: b})
	}
	return out, nil
}

// clean creates out and removes what an earlier run left there: release files only.
func clean(out string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !(strings.HasPrefix(n, "i-tracker-") || strings.HasPrefix(n, "i-Tracker-Setup-") || n == "SHA256SUMS.txt") {
			continue
		}
		if err := os.Remove(filepath.Join(out, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func zipFiles(folder string, files []file, now time.Time) ([]byte, error) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range files {
		h := &zip.FileHeader{Name: folder + "/" + f.name, Method: zip.Deflate, Modified: now}
		h.SetMode(0o644)
		dst, err := w.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := dst.Write(f.body); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func tarGz(folder string, files []file, now time.Time) ([]byte, error) {
	var b bytes.Buffer
	z, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	t := tar.NewWriter(z)
	if err := t.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: folder + "/", Mode: 0o755, ModTime: now}); err != nil {
		return nil, err
	}
	for _, f := range files {
		mode := int64(0o644)
		if f.exec {
			mode = 0o755
		}
		if err := t.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: folder + "/" + f.name, Mode: mode, Size: int64(len(f.body)), ModTime: now}); err != nil {
			return nil, err
		}
		if _, err := t.Write(f.body); err != nil {
			return nil, err
		}
	}
	if err := t.Close(); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
