// main.go
// Builds the Windows setup i-Tracker-Setup-<version>.exe around a release build of i-tracker.exe
// Version: 2026.11.30

// Command i-tracker-setup-build takes the i-tracker.exe of "build.cmd
// release" (_release\i-tracker.exe), lays it out compressed as the payload
// of cmd/i-tracker-setup next to LICENSE and THIRD-PARTY-NOTICES.md (where
// the repository has them) and the notices of the setup itself, checks the
// payload (TestEmbeddedPayload), adds icon, manifest and version resource with
// go-winres, builds the setup cgo-free for windows/amd64, checks its imports
// and size, and cleans the payload and the resources up again: a leftover
// .syso would make every later go run of the demo ask for administrator
// rights. The version is the one the binary reports with -version; a build
// without a version ("dev") is refused, a -dirty one is built with a warning
// and never updates itself. Older setups in the output folder are removed, so
// _release holds the newest one only. Vendor tool; it is not shipped.
//
// Usage (from the repository root):
//
//	build.cmd release
//	go run ./cmd/i-tracker-setup-build [-exe _release\i-tracker.exe] [-out _release]
//
// Result: _release\i-Tracker-Setup-<version>.exe, "+" written as "-".
// The order leaves room for Authenticode: sign i-tracker.exe before this
// build, the setup after it.
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/pe"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"i-tracker/internal/iperfbundle"
	"i-tracker/internal/winsetup"
)

const (
	setupDir      = "cmd/i-tracker-setup"
	payloadDir    = setupDir + "/payload"
	setupMaxBytes = 60 << 20
	goWinres      = "github.com/tc-hib/go-winres@v0.3.3"
	module        = "i-tracker"
)

// setupNotices are the licences of what the setup itself carries, installed as
// i-tracker-setup-notices.txt next to its copy in the program folder.
var setupNotices = []struct{ title, file string }{
	{"Inter (font of the setup window), SIL Open Font License 1.1", "internal/setupui/assets/Inter-OFL.txt"},
	{"golang.org/x/image (drawing of the setup window), BSD 3-Clause License", "internal/setupui/assets/x-image-LICENSE.txt"},
}

func main() {
	fs := flag.NewFlagSet("i-tracker-setup-build", flag.ExitOnError)
	exe := fs.String("exe", filepath.Join("_release", "i-tracker.exe"), "the release build of i-tracker.exe to put into the setup")
	out := fs.String("out", "_release", "output folder")
	_ = fs.Parse(os.Args[1:])
	path, err := build(*exe, *out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Println("setup built:", path)
}

func build(exe, outDir string) (string, error) {
	if err := checkRoot(); err != nil {
		return "", err
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return "", err
	}
	if err := checkWindowsAMD64(exe); err != nil {
		return "", err
	}
	report, err := exec.Command(exe, "-version").Output()
	if err != nil {
		return "", fmt.Errorf("%s -version: %w", exe, err)
	}
	version, buildDate, err := parseVersionOutput(string(report))
	if err != nil {
		return "", err
	}
	v, ok := winsetup.ParseVer(version)
	if !ok {
		return "", fmt.Errorf("%s reports %q, no version: build it with build.cmd release from a tagged checkout", exe, version)
	}
	if strings.HasSuffix(version, "-dirty") {
		fmt.Fprintln(os.Stderr, "warning: a -dirty build; it never updates itself, do not publish it")
	}
	if got := stampOf(data); got != version {
		return "", fmt.Errorf("%s reports %s, but the setup reads %q from it without running it", exe, version, got)
	}
	fmt.Printf("version %s (build %s)\n", version, buildDate)

	// iperf3 for Windows next to i-tracker.exe (2026-11-30): pinned, fetched once into _release\cache, checked by hash.
	iperf, err := iperfbundle.Files(filepath.Join(outDir, "cache"))
	if err != nil {
		return "", err
	}
	fmt.Printf("iperf3 %s for Windows included\n", iperfbundle.Version)

	defer os.RemoveAll(filepath.FromSlash(payloadDir))
	if err := writePayload(filepath.FromSlash(payloadDir), data, version, iperf); err != nil {
		return "", err
	}
	// Before the resources exist: with the manifest of the setup this test binary would ask for administrator rights.
	if err := run([]string{"CGO_ENABLED=0"}, "go", "test", "-tags", "itracker_payload", "-run", "TestEmbeddedPayload", "-count=1", "./"+setupDir); err != nil {
		return "", fmt.Errorf("payload check: %w", err)
	}
	removeSyso()
	defer removeSyso()
	if err := run(nil, "go", "run", goWinres, "make", "--in", "winres/setup.json", "--out", setupDir+"/rsrc", "--arch", "amd64",
		"--product-version", v.FileVersion(), "--file-version", v.FileVersion()); err != nil {
		return "", fmt.Errorf("setup resources: %w", err)
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(outDir, setupFileName(version))
	ldflags := fmt.Sprintf("-s -w -H=windowsgui -X '%[1]s/internal/version.Version=%[2]s' -X '%[1]s/internal/version.BuildDate=%[3]s'", module, version, buildDate)
	if err := run([]string{"CGO_ENABLED=0", "GOOS=windows", "GOARCH=amd64"}, "go", "build", "-trimpath", "-tags", "itracker_payload",
		"-ldflags", ldflags, "-o", out, "./"+setupDir); err != nil {
		return "", fmt.Errorf("build setup: %w", err)
	}
	if err := checkSetup(out, version); err != nil {
		return "", err
	}
	removed, err := pruneSetups(outDir, filepath.Base(out))
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning: older setups not removed:", err)
	}
	for _, r := range removed {
		fmt.Println("removed older setup", r)
	}
	built, err := os.ReadFile(out)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(built)
	fmt.Printf("%d bytes, sha256 %s\n", len(built), hex.EncodeToString(h[:]))
	return out, nil
}

// checkRoot makes sure this runs in the repository root, where the paths above hold.
func checkRoot() error {
	mod, err := os.ReadFile("go.mod")
	if err != nil || !bytes.HasPrefix(bytes.TrimSpace(mod), []byte("module "+module)) {
		return errors.New("run this from the root of the i-tracker repository")
	}
	return nil
}

// parseVersionOutput reads "i-Tracker v0.0.1.16+707412a (Build 2026-11-30 12:00, windows/amd64)".
func parseVersionOutput(s string) (version, buildDate string, err error) {
	fields := strings.Fields(s)
	if len(fields) < 2 || fields[0] != "i-Tracker" {
		return "", "", fmt.Errorf("unexpected -version output %q", strings.TrimSpace(s))
	}
	version = fields[1]
	if _, date, ok := strings.Cut(s, "(Build "); ok {
		date, _, _ = strings.Cut(strings.TrimSuffix(strings.TrimSpace(date), ")"), ",") // without the platform
		buildDate = strings.TrimSpace(date)
	}
	return version, buildDate, nil
}

// stampOf is the version the setup will read from the installed binary.
func stampOf(data []byte) string {
	info, err := buildinfo.Read(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			return winsetup.VersionIn(data, s.Value)
		}
	}
	return ""
}

func checkWindowsAMD64(path string) error {
	f, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("%s is no Windows binary: %w", path, err)
	}
	defer f.Close()
	if f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return fmt.Errorf("%s is not built for amd64", path)
	}
	return nil
}

// setupFileName is i-Tracker-Setup-<version>.exe; a "+" has no place in a URL.
func setupFileName(version string) string {
	return "i-Tracker-Setup-" + strings.ReplaceAll(version, "+", "-") + ".exe"
}

// writePayload lays out what cmd/i-tracker-setup/payload.go reads.
func writePayload(dir string, exe []byte, version string, extra []iperfbundle.File) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	type item struct {
		name     string
		body     []byte
		compress bool
	}
	items := []item{{name: winsetup.ExeName, body: exe, compress: true}}
	for _, name := range []string{"LICENSE", "THIRD-PARTY-NOTICES.md"} {
		if body, err := os.ReadFile(name); err == nil {
			items = append(items, item{name: name, body: body})
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	notices, err := noticesText()
	if err != nil {
		return err
	}
	items = append(items, item{name: "i-tracker-setup-notices.txt", body: notices})
	for _, f := range extra {
		items = append(items, item{name: f.Name, body: f.Data, compress: !strings.HasSuffix(f.Name, ".txt")})
	}
	var manifest bytes.Buffer
	for _, it := range items {
		sum := sha256.Sum256(it.body)
		fmt.Fprintf(&manifest, "%s %s\n", hex.EncodeToString(sum[:]), it.name)
		name, body := it.name, it.body
		if it.compress {
			var z bytes.Buffer
			w, err := gzip.NewWriterLevel(&z, gzip.BestCompression)
			if err != nil {
				return err
			}
			if _, err := w.Write(body); err != nil {
				return err
			}
			if err := w.Close(); err != nil {
				return err
			}
			name, body = name+".gz", z.Bytes()
		}
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "version.txt"), []byte(version+"\n"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.txt"), manifest.Bytes(), 0o644)
}

// noticesText puts the licences of setupNotices into one text file.
func noticesText() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("Third-party components of the i-Tracker setup (i-tracker-setup.exe)\r\n")
	for _, n := range setupNotices {
		body, err := os.ReadFile(filepath.FromSlash(n.file))
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "\r\n%s\r\n%s\r\n\r\n", n.title, strings.Repeat("=", len(n.title)))
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n", "\r\n"))
	}
	return b.Bytes(), nil
}

func removeSyso() {
	left, _ := filepath.Glob(filepath.Join(filepath.FromSlash(setupDir), "rsrc_*.syso"))
	for _, f := range left {
		_ = os.Remove(f)
	}
}

func run(env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// checkSetup holds the built setup to its rules: it runs elevated out of a
// downloads folder, where a DLL next to it would be found first, so it imports
// kernel32.dll only and loads everything else from System32 at run time; it
// stays below the size limit and carries its version.
func checkSetup(path, version string) error {
	f, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	syms, err := f.ImportedSymbols()
	f.Close()
	if err != nil {
		return fmt.Errorf("imports of %s: %w", path, err)
	}
	for _, s := range syms {
		if _, dll, ok := strings.Cut(s, ":"); ok && !strings.EqualFold(dll, "kernel32.dll") {
			return fmt.Errorf("the setup imports %s, it may import kernel32.dll only", dll)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(data) > setupMaxBytes {
		return fmt.Errorf("the setup is %d bytes, above the limit of %d", len(data), setupMaxBytes)
	}
	if !bytes.Contains(data, []byte(version)) {
		return fmt.Errorf("the setup does not carry version %s", version)
	}
	return nil
}

// pruneSetups removes the setups in dir other than keep and says which: an
// older one lying there is what gets installed by mistake. It touches nothing
// but files named as setups.
func pruneSetups(dir, keep string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	var failed []error
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || n == keep || !strings.HasPrefix(n, "i-Tracker-Setup-") || !strings.HasSuffix(n, ".exe") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			failed = append(failed, err)
			continue
		}
		removed = append(removed, n)
	}
	return removed, errors.Join(failed...)
}
