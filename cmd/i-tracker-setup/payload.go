// payload.go
// What the setup carries, as cmd/i-tracker-setup-build laid it out
// Version: 2026.11.30

package main

// The files, a gzip of i-tracker.exe among them, version.txt with the version
// that binary is stamped with, and manifest.txt with what each file must hash
// to once on disk. All files go into the program folder. The setup refuses a
// payload whose version is not its own: the version it compares with the
// installation and writes into Apps & Features must be the one it installs.

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"i-tracker/internal/winsetup"
)

const (
	payloadRoot     = "payload"
	payloadManifest = "manifest.txt"
	payloadVersion  = "version.txt"
)

var errNoPayload = errors.New("this build has no payload; cmd/i-tracker-setup-build builds the real setup, --demo shows the box")

// content is the payload read from the binary.
type content struct {
	payload winsetup.Payload
}

// loadPayload reads what the build embedded; from is nil in a build without payload.
func loadPayload(from fs.FS, built string) (content, error) {
	if from == nil {
		return content{}, errNoPayload
	}
	v, ok := winsetup.ParseVer(built)
	if !ok {
		return content{}, fmt.Errorf("the setup has no version (%q)", built)
	}
	stamped, err := fs.ReadFile(from, payloadRoot+"/"+payloadVersion)
	if err != nil {
		return content{}, fmt.Errorf("payload version: %w", err)
	}
	if s := strings.TrimSpace(string(stamped)); s != built {
		return content{}, fmt.Errorf("the payload is version %s, the setup %s", s, built)
	}
	c := content{payload: winsetup.Payload{Version: v}}
	m, err := from.Open(payloadRoot + "/" + payloadManifest)
	if err != nil {
		return content{}, fmt.Errorf("payload manifest: %w", err)
	}
	defer m.Close()
	lines := bufio.NewScanner(m)
	for lines.Scan() {
		if strings.TrimSpace(lines.Text()) == "" {
			continue
		}
		f, err := parseEntry(from, lines.Text())
		if err != nil {
			return content{}, err
		}
		c.payload.Files = append(c.payload.Files, f)
	}
	if err := lines.Err(); err != nil {
		return content{}, err
	}
	if !hasProgram(c.payload.Files) {
		return content{}, fmt.Errorf("payload without %s", winsetup.ExeName)
	}
	return c, nil
}

func hasProgram(files []winsetup.File) bool {
	for _, f := range files {
		if f.Name == winsetup.ExeName {
			return true
		}
	}
	return false
}

// parseEntry reads a line "<sha256> <name>"; the file lies under the name
// itself or, compressed, under the name with .gz.
func parseEntry(from fs.FS, line string) (winsetup.File, error) {
	parts := strings.Fields(line)
	if len(parts) != 2 || len(parts[0]) != 64 || strings.Trim(parts[0], "0123456789abcdef") != "" {
		return winsetup.File{}, fmt.Errorf("payload manifest line %q", line)
	}
	f := winsetup.File{SHA256: parts[0], Name: parts[1]}
	if strings.ContainsAny(f.Name, `/\:`) || strings.Contains(f.Name, "..") || f.Name == winsetup.SetupExeName {
		return winsetup.File{}, fmt.Errorf("payload manifest line %q: name", line)
	}
	// Binaries get ExeSDDL: the programs and the DLL the bundled iperf3.exe loads (2026-11-30), all run as SYSTEM.
	lowerName := strings.ToLower(f.Name)
	f.Exec = strings.HasSuffix(lowerName, ".exe") || strings.HasSuffix(lowerName, ".dll")
	base := payloadRoot + "/" + f.Name
	switch {
	case exists(from, base):
		f.Open = func() (io.ReadCloser, error) { return from.Open(base) }
	case exists(from, base+".gz"):
		f.Open = func() (io.ReadCloser, error) { return openGzip(from, base+".gz") }
	default:
		return winsetup.File{}, fmt.Errorf("payload file %s is missing", f.Name)
	}
	return f, nil
}

func exists(from fs.FS, name string) bool {
	st, err := fs.Stat(from, name)
	return err == nil && !st.IsDir()
}

type gzipFile struct {
	*gzip.Reader
	under io.Closer
}

func (g gzipFile) Close() error { return errors.Join(g.Reader.Close(), g.under.Close()) }

func openGzip(from fs.FS, name string) (io.ReadCloser, error) {
	f, err := from.Open(name)
	if err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return gzipFile{z, f}, nil
}

// selfFile is the running setup as the file that goes into the program folder
// as i-tracker-setup.exe: the uninstaller and the icon of Apps & Features.
func selfFile(path string) (winsetup.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return winsetup.File{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return winsetup.File{}, err
	}
	return winsetup.File{Name: winsetup.SetupExeName, SHA256: hex.EncodeToString(h.Sum(nil)), Exec: true,
		Open: func() (io.ReadCloser, error) { return os.Open(path) }}, nil
}
