// appsentry.go
// The entry of i-Tracker in the Windows list of installed apps ("Apps & Features")
// Version: 2026.11.30

// Package appsentry owns the one entry of i-Tracker in the Windows list of
// installed apps: the setup (internal/winsetup) writes and removes it, and the
// running service keeps its version current after a self-update (SyncVersion).
// Elsewhere every function is a no-op.
package appsentry

// Key is the entry below HKLM; one fixed key, so there is never a second entry.
const Key = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\i-Tracker`

// The fixed values of the entry.
const (
	DisplayName = "i-Tracker"
	Publisher   = "wedigo it solutions"
	HelpLink    = "https://www.wedigo.net/"
)

// Entry is what the setup writes.
type Entry struct {
	Version     string // as built ("v1.0.12.61+88512ed"); shown as version.Display
	Dir         string // InstallLocation
	Icon        string // DisplayIcon: a file with the product icon
	Uninstaller string // the binary that takes --uninstall [--silent]
	SizeBytes   int64  // EstimatedSize, rounded down to KB
}
