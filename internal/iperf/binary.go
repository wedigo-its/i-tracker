package iperf

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"time"

	"i-tracker/internal/i18n"
)

// Minimum version for --json-stream.
const minMajor, minMinor = 3, 17

// ErrNotInstalled reports that no executable iperf3 binary was found.
var ErrNotInstalled = i18n.E("err.iperf.not_installed")

// executableDir is the folder of the running i-tracker binary ("" if unknown); a variable for tests.
var executableDir = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Dir(exe)
}

// bundledName is the file name of an iperf3 next to the i-tracker binary: the Windows installer and the
// portable zip ship iperf3.exe with cygwin1.dll there (2026-11-30), so the service finds it as SYSTEM too.
func bundledName() string {
	if runtime.GOOS == "windows" {
		return "iperf3.exe"
	}
	return "iperf3"
}

// FindBinary returns the iperf3 path: the configured one, else the copy next to the i-tracker binary, else
// PATH, on Windows also winget locations (user and machine) and common manual install paths.
func FindBinary(configured string) string {
	if configured != "" {
		return configured
	}
	if dir := executableDir(); dir != "" {
		if p := filepath.Join(dir, bundledName()); fileExists(p) {
			return p
		}
	}
	if p, err := exec.LookPath("iperf3"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		for _, root := range []string{os.Getenv("LOCALAPPDATA") + `\Microsoft\WinGet`, os.Getenv("ProgramFiles") + `\WinGet`} {
			if p := filepath.Join(root, "Links", "iperf3.exe"); fileExists(p) {
				return p
			}
			if m, _ := filepath.Glob(filepath.Join(root, "Packages", "ar51an.iPerf3_*", "iperf3.exe")); len(m) > 0 {
				return m[0]
			}
		}
		for _, p := range []string{`C:\Program Files\iperf3\iperf3.exe`, `C:\iperf3\iperf3.exe`} {
			if fileExists(p) {
				return p
			}
		}
	}
	return "iperf3"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

var versionRe = regexp.MustCompile(`iperf (\d+)\.(\d+)`)

// CheckVersion returns the iperf3 version and checks --json-stream support.
// The version is returned on error too if known; a missing binary yields
// ErrNotInstalled.
func CheckVersion(binary string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "--version").Output()
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return "", ErrNotInstalled
	}
	if err != nil {
		return "", i18n.Wrap(err, "err.iperf.not_executable", binary)
	}
	m := versionRe.FindStringSubmatch(string(out))
	if m == nil {
		return "", i18n.E("err.iperf.version_unknown")
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	version := m[1] + "." + m[2]
	if major < minMajor || (major == minMajor && minor < minMinor) {
		return version, i18n.E("err.iperf.too_old", version, fmt.Sprintf("%d.%d", minMajor, minMinor))
	}
	return version, nil
}
