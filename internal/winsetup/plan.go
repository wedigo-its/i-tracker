// plan.go
// What a run of the setup does with what it finds on the machine, as plain functions
// Version: 2026.11.30

package winsetup

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Inventory is what the machine holds, read without changing or running anything.
type Inventory struct {
	ServicePresent  bool
	ServiceRunning  bool
	ServiceDisabled bool
	ServiceCommand  string // the raw command line of the service, for going back to it
	ServiceExe      string // the binary in it; may lie anywhere, e.g. C:\i-Tracker
	ServiceDirOK    bool   // the folder of ServiceExe exists
	AppsDir         string // InstallLocation of the Apps & Features entry
	AppsDirOK       bool   // a i-tracker.exe lies there

	// Dir is where this installation lives and the setup works (Target).
	Dir string
	// ExePresent: the binary of the service exists, or else the one in Dir.
	ExePresent bool
	Installed  Ver // its stamped version; unknown counts as older
}

// Target picks the program folder: an existing service's folder first, so a
// manual installation (C:\i-Tracker, say) is upgraded where it is instead of
// getting a second one; then the folder of the Apps & Features entry; else the
// default below %ProgramFiles%. A folder in protected (a drive root, the
// Windows folder, the Program Files or user roots) is never taken: everything
// in the program folder belongs to i-Tracker, and the uninstall removes it.
func Target(inv Inventory, defaultDir string, protected []string) string {
	ok := func(dir string) bool {
		if dir == "" || filepath.Dir(filepath.Clean(dir)) == filepath.Clean(dir) {
			return false // a drive root
		}
		return !slices.ContainsFunc(protected, func(p string) bool { return p != "" && sameFile(p, dir) })
	}
	if inv.ServiceExe != "" && inv.ServiceDirOK {
		if dir := filepath.Dir(inv.ServiceExe); ok(dir) {
			return dir
		}
	}
	if inv.AppsDirOK && ok(inv.AppsDir) {
		return filepath.Clean(inv.AppsDir)
	}
	return defaultDir
}

// Action is what to do about an inventory.
type Action int

const (
	ActionFresh Action = iota
	ActionOverwrite
	ActionKeepNewer
)

func (a Action) String() string {
	switch a {
	case ActionFresh:
		return "fresh"
	case ActionOverwrite:
		return "overwrite"
	}
	return "keep-newer"
}

// Decide picks the action for the payload version, exe being where the binary
// belongs. Everything but nothing and a healthy newer installation is
// overwritten: older, the same version (a repair), an unknown version and every
// kind of broken (service without binary, binary without service, disabled,
// pointing at another file). A healthy newer installation stays: an old setup
// in a downloads folder must not bring back what a later version fixed;
// allowDowngrade is for the emergency.
func Decide(inv Inventory, exe string, payload Ver, allowDowngrade bool) Action {
	if !inv.ServicePresent && !inv.ExePresent {
		return ActionFresh
	}
	healthy := inv.ServicePresent && inv.ExePresent && !inv.ServiceDisabled && sameFile(inv.ServiceExe, exe)
	if healthy && inv.Installed.Compare(payload) > 0 && !allowDowngrade {
		return ActionKeepNewer
	}
	return ActionOverwrite
}

// ServiceExeOf is the binary in a service command line: quoted, or up to the
// first .exe; a path with spaces and no quotes is how the SCM runs it as well.
func ServiceExeOf(command string) string {
	command = strings.TrimSpace(command)
	if strings.HasPrefix(command, `"`) {
		if end := strings.Index(command[1:], `"`); end >= 0 {
			return command[1 : end+1]
		}
		return strings.TrimPrefix(command, `"`)
	}
	if i := strings.Index(strings.ToLower(command), ".exe"); i >= 0 {
		return command[:i+len(".exe")]
	}
	return command
}

// imageNamed says whether a process image of this name is the binary called
// base, also under a name it was set aside with while running.
func imageNamed(image, base string) bool {
	image, base = strings.ToLower(image), strings.ToLower(base)
	return image == base || strings.HasPrefix(image, base+".")
}

// ListenOf reads web.listen from a config.yaml; DefaultListen without one.
func ListenOf(configYAML []byte) string {
	var c struct {
		Web struct {
			Listen string `yaml:"listen"`
		} `yaml:"web"`
	}
	if yaml.Unmarshal(configYAML, &c) != nil || strings.TrimSpace(c.Web.Listen) == "" {
		return DefaultListen
	}
	return strings.TrimSpace(c.Web.Listen)
}

// DashboardURL is the address to open in the browser for web.listen, as
// i-tracker itself shows it: loopback for a loopback or wildcard address,
// else the address it listens on. HTTP also reaches a dashboard with HTTPS,
// which redirects.
func DashboardURL(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		host, port, _ = net.SplitHostPort(DefaultListen)
	}
	switch ip := net.ParseIP(host); {
	case host == "", strings.EqualFold(host, "localhost"), ip != nil && (ip.IsLoopback() || ip.IsUnspecified()):
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/"
}

// LoopbackURL is dashboard on 127.0.0.1 with its port, the address the setup
// tries when the one of web.listen does not answer.
func LoopbackURL(dashboard string) string {
	u, err := url.Parse(dashboard)
	if err != nil || u.Port() == "" {
		return DashboardURL(DefaultListen)
	}
	return "http://" + net.JoinHostPort("127.0.0.1", u.Port()) + "/"
}

// WholeFolder says whether the uninstall takes the program folder as a whole:
// the default folder, or one named after i-Tracker. Any other folder (a
// manual installation in C:\Tools, say) loses only what i-Tracker keeps there
// (Owned), and the folder itself only once it is empty.
func WholeFolder(dir, defaultDir string) bool {
	return sameFile(dir, defaultDir) || strings.Contains(strings.ToLower(filepath.Base(filepath.Clean(dir))), "i-tracker")
}

// ownedNames are the files i-Tracker writes next to its binary with the
// default configuration, besides the ones starting with "i-tracker".
var ownedNames = []string{ConfigFile, "initial-admin-password.txt", "LICENSE", "THIRD-PARTY-NOTICES.md"}

// ownedDirs are the folders of the default configuration: the database (storage.path data/i-tracker.db) and the
// location database of the map (geoip.path geoip/city.mmdb).
var ownedDirs = []string{"data", "geoip"}

// OwnedDir says whether a folder in the program folder is i-Tracker's.
func OwnedDir(name string) bool {
	return slices.ContainsFunc(ownedDirs, func(n string) bool { return strings.EqualFold(n, name) })
}

// Owned says whether a file name in the program folder is i-Tracker's: the
// binary and everything named after it (backups, update state, logs, TLS
// files, the setup copy), the update staging files, the bundled iperf3 with
// its Cygwin DLL and licence text (2026-11-30, also what an update set aside
// under their names), and the files of the default configuration.
func Owned(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "i-tracker") || strings.HasPrefix(lower, ".i-tracker-update-") {
		return true
	}
	if strings.HasPrefix(lower, "iperf3") || lower == "cygwin1.dll" || strings.HasPrefix(lower, "cygwin1.dll.") {
		return true
	}
	return slices.ContainsFunc(ownedNames, func(n string) bool { return strings.EqualFold(n, name) })
}

// cleanerScript is the PowerShell that removes the binary of an uninstall that
// ran from the program folder: wait for the process, delete the file for a
// while (a scanner can hold what just ended), then the folder if it is empty.
func cleanerScript(pid int, file, dir string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	return fmt.Sprintf("Wait-Process -Id %d -ErrorAction SilentlyContinue; "+
		"foreach ($i in 1..20) { if (-not (Test-Path -LiteralPath %[2]s)) { break }; "+
		"Remove-Item -LiteralPath %[2]s -Force -ErrorAction SilentlyContinue; "+
		"if (Test-Path -LiteralPath %[2]s) { Start-Sleep -Milliseconds 500 } }; "+
		"if (-not (Get-ChildItem -LiteralPath %[3]s -Force -ErrorAction SilentlyContinue)) { Remove-Item -LiteralPath %[3]s -Force -ErrorAction SilentlyContinue }",
		pid, quote(file), quote(dir))
}

// sameFile compares two Windows paths.
func sameFile(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
