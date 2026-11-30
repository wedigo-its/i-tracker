//go:build windows

// extras_windows.go
// Apps & Features entry, Start menu shortcut, the uninstall, the setup log and the browser

package winsetup

// The uninstall removes everything (decision of 2026-11-11): the service and
// its event source, the program folder with configuration, database, keys and
// logs, the Apps & Features entry, the shortcut and the firewall rules Windows
// itself added for i-tracker.exe when someone answered its prompt (the setup
// adds none, as for the other products: the default configuration listens on
// 0.0.0.0:8000, and reaching it from other machines takes a rule the admin sets). The uninstaller is
// the setup's copy in the program folder; it sets itself aside under a name of
// its own, and a small helper deletes it once this process has ended; should
// the helper not get to it, the deletion waiting for the reboot does, and the
// next setup takes that out of the list before it writes there (pending.go).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"

	"i-tracker/internal/appsentry"
	spsvc "i-tracker/internal/svc"
)

// ApplyExtras writes the Apps & Features entry and the Start menu shortcut;
// each goes on when the other fails.
func (a *Machine) ApplyExtras(dir, version string, sizeBytes int64) error {
	setup := filepath.Join(dir, SetupExeName)
	if !isFile(setup) {
		setup = a.SetupExe // the copy could not be placed: the entry still needs an uninstaller
	}
	if st, err := os.Stat(setup); err == nil {
		sizeBytes += st.Size()
	}
	entry := appsentry.Write(appsentry.Entry{Version: version, Dir: dir, Icon: setup, Uninstaller: setup, SizeBytes: sizeBytes})
	return errors.Join(entry, writeShortcut(shortcutPath(), DashboardURLOf(dir), setup))
}

// DashboardURLOf is the dashboard address of the installation in dir.
func DashboardURLOf(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, ConfigFile))
	return DashboardURL(ListenOf(b))
}

func shortcutPath() string {
	return filepath.Join(knownFolder(windows.FOLDERID_CommonPrograms, "ProgramData"), ShortcutFile)
}

// writeShortcut writes an Internet shortcut that opens the dashboard in the
// default browser, with the product icon from icon.
func writeShortcut(path, dashboard, icon string) error {
	body := "[InternetShortcut]\r\nURL=" + dashboard + "\r\nIconFile=" + icon + "\r\nIconIndex=0\r\n"
	tmp := path + newSuffix
	if err := os.WriteFile(tmp, []byte(body), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func netsh(args ...string) error {
	sys := knownFolder(windows.FOLDERID_System, "")
	cmd := exec.Command(filepath.Join(sys, "netsh.exe"), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("netsh %v: %w: %s", args, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Remove takes the installation in dir off the machine, for --uninstall.
func Remove(ctx context.Context, dir string, logger *slog.Logger) error {
	a := &Machine{Log: logger}
	var errs []error
	if err := a.StopService(ctx); err != nil {
		logger.Warn("service not stopped", "error", err)
	}
	if err := a.CloseConsoles(ctx, dir, func() {}); err != nil {
		logger.Warn("some processes stayed", "error", err)
	}
	if err := deleteService(logger); err != nil {
		errs = append(errs, err)
	}
	self, aside := selfAside(dir, logger)
	later, removeErr := removeProgram(dir, logger)
	if removeErr != nil {
		errs = append(errs, removeErr)
		if aside != "" { // the Apps & Features entry still names it, for the next attempt
			if err := os.Rename(aside, self); err != nil {
				logger.Warn("uninstaller not put back", "error", err)
			}
			aside = ""
		}
	}
	logger.Info("program folder removed", "dir", dir, "deleted_at_reboot", later)
	if err := netsh("advfirewall", "firewall", "delete", "rule", "name=all", "program="+filepath.Join(dir, ExeName)); err != nil {
		logger.Info("no firewall rule removed", "error", err) // there was none
	}
	if err := os.Remove(shortcutPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	if removeErr == nil {
		if err := appsentry.Remove(); err != nil {
			errs = append(errs, err)
		}
	}
	if aside != "" {
		if err := startCleaner(aside, dir); err != nil {
			logger.Warn("uninstaller stays until the next reboot", "error", err)
		}
	}
	return errors.Join(errs...)
}

// deleteService stops nothing (that is done) and deletes the service and its
// event source; a missing service is no error.
func deleteService(logger *slog.Logger) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service manager (run elevated): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(spsvc.Name)
	if err == nil {
		err = s.Delete()
		s.Close()
		if err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return fmt.Errorf("delete service: %w", err)
		}
		logger.Info("service removed", "name", spsvc.Name)
	}
	if err := eventlog.Remove(spsvc.Name); err != nil {
		logger.Info("no event source removed", "error", err)
	}
	return nil
}

// removeProgram removes the program folder as a whole, or only i-Tracker's
// files in a folder that is not named after it (WholeFolder).
func removeProgram(dir string, logger *slog.Logger) (int, error) {
	if WholeFolder(dir, DefaultDir()) {
		return removeTree(dir)
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	later := 0
	for _, e := range entries {
		if e.IsDir() && OwnedDir(e.Name()) {
			n, err := removeTree(filepath.Join(dir, e.Name()))
			later += n
			if err != nil {
				return later, err
			}
			continue
		}
		if e.IsDir() || !Owned(e.Name()) {
			logger.Info("kept, not i-Tracker's", "file", e.Name())
			continue
		}
		n, err := removeFile(filepath.Join(dir, e.Name()))
		later += n
		if err != nil {
			return later, err
		}
	}
	if left, err := os.ReadDir(dir); err == nil && len(left) == 0 {
		_ = os.Remove(dir)
	}
	return later, nil
}

// selfAside moves the running binary to a name of its own if it lies in dir;
// it returns the old and the new path, the new one empty when nothing moved.
func selfAside(dir string, logger *slog.Logger) (self, aside string) {
	self, err := os.Executable()
	if err != nil || !sameFile(filepath.Dir(self), dir) {
		return self, ""
	}
	aside = self + oldInfix + time.Now().UTC().Format("20060102150405.000000000")
	if err := os.Rename(self, aside); err != nil {
		logger.Warn("uninstaller not set aside", "error", err)
		return self, ""
	}
	return self, aside
}

// startCleaner starts the helper that deletes file and then dir once this process has ended.
func startCleaner(file, dir string) error {
	sys := knownFolder(windows.FOLDERID_System, "")
	cmd := exec.Command(filepath.Join(sys, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command",
		cleanerScript(os.Getpid(), file, dir))
	cmd.Dir = sys // not the folder it is about to remove
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("powershell: %w", err)
	}
	return cmd.Process.Release()
}

// Setup log

// Log writes the setup log: lines go to memory until the folder for the file
// is known, then to a new file there.
type Log struct {
	mu   sync.Mutex
	mem  []byte
	file *os.File
	path string
}

func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		return l.file.Write(p)
	}
	l.mem = append(l.mem, p...)
	return len(p), nil
}

// Logger is a text logger on l.
func (l *Log) Logger() *slog.Logger { return slog.New(slog.NewTextHandler(l, nil)) }

// Path is the file of the log, "" before Open.
func (l *Log) Path() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.path
}

// Open starts a new file at path, the previous one becoming .1, and writes
// what came before. A new file each time, never an append: this runs elevated,
// and whatever lay at that name could be a link to something else.
func (l *Log) Open(path string) error {
	_ = os.Remove(path + ".1")
	if err := os.Rename(path, path+".1"); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := f.Write(l.mem); err != nil {
		f.Close()
		return err
	}
	l.mem, l.file, l.path = nil, f, path
	return nil
}

// Close ends the file; later lines go to memory again.
func (l *Log) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
}

var _ io.Writer = (*Log)(nil)

// UninstallLogPath is a new file for the log of an uninstall in the temporary
// folder of the account: the program folder is about to go.
func UninstallLogPath() string {
	return filepath.Join(os.TempDir(), "i-tracker-uninstall-"+time.Now().UTC().Format("20060102-150405")+".log")
}

// ShowLog opens the log in Notepad, in the elevated context of the setup: the
// log is for administrators.
func ShowLog(path string) {
	if path == "" {
		return
	}
	_ = exec.Command(filepath.Join(knownFolder(windows.FOLDERID_System, ""), "notepad.exe"), path).Start()
}

// ErrAlreadyRunning: another setup or uninstall is at work on this machine.
var ErrAlreadyRunning = errors.New("another i-Tracker setup is running")

// Single takes the machine-wide lock; the returned function gives it back.
func Single() (func(), error) {
	name, err := windows.UTF16PtrFromString(`Global\i-Tracker-Setup`)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return nil, ErrAlreadyRunning
	}
	if err != nil {
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}

// Browser

// WaitDashboard waits until something accepts connections at the dashboard
// address, at most limit; the service runs, but its listener may need a moment.
func WaitDashboard(dashboard string, limit time.Duration) bool {
	u, err := url.Parse(dashboard)
	if err != nil {
		return false
	}
	for end := time.Now().Add(limit); ; {
		if c, err := net.DialTimeout("tcp", u.Host, time.Second); err == nil {
			c.Close()
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(pollEvery)
	}
}

// OpenAsShellUser opens the dashboard in the default browser of the signed-in
// user, through the Explorer started with the token of the shell. The setup
// itself runs elevated, possibly under another account: a browser inherited
// from it would run elevated and with the wrong profile.
func OpenAsShellUser(dashboard string) error {
	u, err := url.Parse(dashboard)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("not a dashboard address: %q", dashboard)
	}
	return startAsShellUser(filepath.Join(knownFolder(windows.FOLDERID_Windows, "SystemRoot"), "explorer.exe"), ` "`+u.String()+`"`)
}

// shellToken opens the token of the shell on this desktop: the signed-in user.
func shellToken(access uint32) (windows.Token, error) {
	hwnd, _, _ := pGetShellWindow.Call()
	if hwnd == 0 {
		return 0, errors.New("no shell on this desktop")
	}
	var pid uint32
	pGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return 0, errors.New("no shell process")
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, fmt.Errorf("open shell: %w", err)
	}
	defer windows.CloseHandle(proc)
	var shell windows.Token
	if err := windows.OpenProcessToken(proc, access, &shell); err != nil {
		return 0, fmt.Errorf("shell token: %w", err)
	}
	return shell, nil
}

// startAsShellUser starts exe with args as the signed-in user.
func startAsShellUser(exe, args string) error {
	shell, err := shellToken(windows.TOKEN_DUPLICATE | windows.TOKEN_QUERY)
	if err != nil {
		return err
	}
	defer shell.Close()
	var tok windows.Token
	if err := windows.DuplicateTokenEx(shell, windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ADJUST_DEFAULT|windows.TOKEN_ADJUST_SESSIONID,
		nil, windows.SecurityImpersonation, windows.TokenPrimary, &tok); err != nil {
		return fmt.Errorf("duplicate token: %w", err)
	}
	defer tok.Close()
	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, tok, false); err != nil {
		return fmt.Errorf("environment: %w", err)
	}
	defer windows.DestroyEnvironmentBlock(env)
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	cmd, err := windows.UTF16PtrFromString(`"` + exe + `"` + args)
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return err
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	const createUnicodeEnvironment = 0x00000400
	r, _, callErr := pCreateProcessWithToken.Call(uintptr(tok), 0, uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(cmd)),
		createUnicodeEnvironment, uintptr(unsafe.Pointer(env)), uintptr(unsafe.Pointer(dir)),
		uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
	if r == 0 {
		return fmt.Errorf("CreateProcessWithToken: %w", callErr)
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}
