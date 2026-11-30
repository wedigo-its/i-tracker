//go:build windows

// appsentry_windows.go
// Writing, removing and updating the Apps & Features entry in HKLM

package appsentry

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"i-tracker/internal/version"
)

// Write creates the entry or sets all of its values again.
func Write(e Entry) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, Key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	quoted := `"` + e.Uninstaller + `"`
	for name, value := range map[string]string{
		"DisplayName":          DisplayName,
		"DisplayVersion":       version.Display(e.Version),
		"Publisher":            Publisher,
		"HelpLink":             HelpLink,
		"DisplayIcon":          e.Icon + ",0",
		"InstallLocation":      e.Dir,
		"UninstallString":      quoted + " --uninstall",
		"QuietUninstallString": quoted + " --uninstall --silent",
	} {
		if err := k.SetStringValue(name, value); err != nil {
			return err
		}
	}
	for name, value := range map[string]uint32{"NoModify": 1, "NoRepair": 1, "EstimatedSize": uint32(e.SizeBytes / 1024)} {
		if err := k.SetDWordValue(name, value); err != nil {
			return err
		}
	}
	return nil
}

// Remove deletes the entry; a missing one is no error.
func Remove() error {
	if err := registry.DeleteKey(registry.LOCAL_MACHINE, Key); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// InstallLocation returns the folder the entry names, "" without an entry.
func InstallLocation() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, Key, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	dir, _, err := k.GetStringValue("InstallLocation")
	if err != nil {
		return ""
	}
	return dir
}

// SyncVersion sets DisplayVersion of the entry to v (as built, e.g.
// "v1.0.12.61+88512ed") after a self-update. It only touches an entry whose
// InstallLocation is the folder of the running binary, so another copy started
// elsewhere leaves it alone; without an entry it does nothing. The service
// runs as LocalSystem and may write HKLM; an unprivileged run gets the access
// error back.
func SyncVersion(v string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, Key, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	dir, _, err := k.GetStringValue("InstallLocation")
	if err != nil || !strings.EqualFold(filepath.Clean(dir), filepath.Clean(filepath.Dir(exe))) {
		return nil
	}
	want := version.Display(v)
	if have, _, err := k.GetStringValue("DisplayVersion"); err == nil && have == want {
		return nil
	}
	return k.SetStringValue("DisplayVersion", want)
}
