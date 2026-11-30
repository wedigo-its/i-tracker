//go:build windows

// files_windows.go
// Folders, access rules and deletions at the next reboot

package winsetup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// knownFolder asks the shell, not the environment: this runs elevated and puts
// a binary for LocalSystem there, and a variable is what a user can influence.
func knownFolder(id *windows.KNOWNFOLDERID, env string) string {
	if p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DEFAULT); err == nil {
		return p
	}
	return os.Getenv(env)
}

// DefaultDir is the program folder of a new installation.
func DefaultDir() string {
	return filepath.Join(knownFolder(windows.FOLDERID_ProgramFiles, "ProgramFiles"), ProgramDir)
}

// protectedDirs are folders that are never a program folder of their own.
func protectedDirs() []string {
	var out []string
	for _, f := range []struct {
		id  *windows.KNOWNFOLDERID
		env string
	}{
		{windows.FOLDERID_Windows, "SystemRoot"}, {windows.FOLDERID_System, ""}, {windows.FOLDERID_ProgramFiles, "ProgramFiles"},
		{windows.FOLDERID_ProgramFilesX86, "ProgramFiles(x86)"}, {windows.FOLDERID_ProgramData, "ProgramData"},
		{windows.FOLDERID_UserProfiles, ""}, {windows.FOLDERID_Profile, "USERPROFILE"}, {windows.FOLDERID_Desktop, ""},
		{windows.FOLDERID_Downloads, ""}, {windows.FOLDERID_Documents, ""},
	} {
		if p := knownFolder(f.id, f.env); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ErrReparsePoint: a link where a folder of ours belongs.
var ErrReparsePoint = errors.New("is a link, not a folder")

// SecureDir makes path a folder with the DACL in sddl, owned by the
// Administrators. A link is refused outright.
func SecureDir(path, sddl string) error {
	if st, err := os.Lstat(path); err == nil && st.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return fmt.Errorf("%s: %w", path, ErrReparsePoint)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, admins, nil, dacl, nil)
}

// SetSDDL replaces the DACL of path with the one in sddl, protected from inheritance.
func SetSDDL(path, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// PrepareProgramDir creates a missing program folder with ProgramDirSDDL. An
// existing one keeps its rules: an upgrade touches nothing but the files it
// replaces.
func PrepareProgramDir(dir string) error {
	st, err := os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return SecureDir(dir, ProgramDirSDDL)
	case err != nil:
		return err
	case st.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0:
		return fmt.Errorf("%s: %w", dir, ErrReparsePoint)
	case !st.IsDir():
		return fmt.Errorf("%s is a file, not a folder", dir)
	}
	return nil
}

func deleteAtReboot(p string) error {
	from, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(from, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT); err != nil {
		return fmt.Errorf("schedule %s for deletion: %w", p, err)
	}
	return nil
}

// removeTree deletes what it can now and schedules the rest for the next
// reboot; it returns how much waits for the reboot.
func removeTree(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	later := 0
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() && e.Type()&os.ModeSymlink == 0 {
			n, err := removeTree(p)
			later += n
			if err != nil {
				return later, err
			}
			continue
		}
		if n, err := removeFile(p); err != nil {
			return later, err
		} else {
			later += n
		}
	}
	if os.Remove(dir) != nil {
		if err := deleteAtReboot(dir); err != nil {
			return later, err
		}
		later++
	}
	return later, nil
}

// removeFile deletes p now or at the next reboot (1).
func removeFile(p string) (int, error) {
	if err := os.Remove(p); err == nil || errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err := deleteAtReboot(p); err != nil {
		return 0, err
	}
	return 1, nil
}
