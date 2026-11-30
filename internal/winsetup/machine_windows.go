//go:build windows

// machine_windows.go
// The machine behind the sequence: SCM, processes and the deletions waiting for a reboot

package winsetup

// It reads the version of what is installed from the binary as data, without
// running it. Going through the SCM only and asking for the service state
// instead of sleeping a fixed time: a fixed wait misses a service that takes
// long. The service is registered with the values of internal/svc, as
// kardianos/service does for "i-tracker service install": name, display name
// and description, the argument service-run, automatic start without delay,
// LocalSystem, the event log source and the recovery actions of
// svc.SetRecovery. An existing service keeps its account (a password cannot be
// read back) and its dependencies. System DLLs only, through NewLazySystemDLL:
// this runs elevated out of a downloads folder. Taken from the GoDesk setup.

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"

	"i-tracker/internal/appsentry"
	spsvc "i-tracker/internal/svc"
)

const (
	stopWait     = 30 * time.Second
	killWait     = 10 * time.Second
	startWait    = 90 * time.Second
	stayUp       = 5 * time.Second // a service that dies at once is no started service
	consoleWait  = 5 * time.Second
	exitWait     = 5 * time.Second  // a service reports "stopped" before its process is gone
	markedWait   = 30 * time.Second // a deleted service lingers while anyone holds a handle to it
	pollEvery    = 200 * time.Millisecond
	wmClose      = 0x0010
	pendingKey   = `SYSTEM\CurrentControlSet\Control\Session Manager`
	pendingValue = "PendingFileRenameOperations"
	regMultiSZ   = 7
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	advapi32 = windows.NewLazySystemDLL("advapi32.dll")

	pEnumWindows              = user32.NewProc("EnumWindows")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pPostMessage              = user32.NewProc("PostMessageW")
	pGetShellWindow           = user32.NewProc("GetShellWindow")
	pCreateProcessWithToken   = advapi32.NewProc("CreateProcessWithTokenW")
	pRegSetValueEx            = advapi32.NewProc("RegSetValueExW")
)

// Machine is the real System.
type Machine struct {
	Log *slog.Logger
	// SetupExe is the binary that serves as icon and uninstaller in Apps & Features.
	SetupExe string
}

// Inventory reads the state of the installation; it changes nothing and runs nothing.
func (a *Machine) Inventory(context.Context) (Inventory, error) {
	var inv Inventory
	m, err := mgr.Connect()
	if err != nil {
		return inv, fmt.Errorf("connect to the service manager (run elevated): %w", err)
	}
	defer m.Disconnect()
	if s, err := m.OpenService(spsvc.Name); err == nil {
		defer s.Close()
		c, err := s.Config()
		if err != nil {
			return inv, fmt.Errorf("service config: %w", err)
		}
		inv.ServicePresent = true
		inv.ServiceCommand = c.BinaryPathName
		inv.ServiceExe = ServiceExeOf(c.BinaryPathName)
		inv.ServiceDisabled = c.StartType == mgr.StartDisabled
		if st, err := s.Query(); err == nil {
			inv.ServiceRunning = st.State != svc.Stopped
		}
		if st, err := os.Stat(filepath.Dir(inv.ServiceExe)); err == nil && st.IsDir() {
			inv.ServiceDirOK = true
		}
	}
	if inv.AppsDir = appsentry.InstallLocation(); inv.AppsDir != "" {
		inv.AppsDirOK = isFile(filepath.Join(inv.AppsDir, ExeName))
	}
	inv.Dir = Target(inv, DefaultDir(), protectedDirs())
	exe := inv.ServiceExe
	if exe == "" || !isFile(exe) {
		exe = filepath.Join(inv.Dir, ExeName)
	}
	if isFile(exe) {
		inv.ExePresent = true
		inv.Installed = InstalledVersion(exe)
	}
	return inv, nil
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// InstalledVersion reads the version stamped into a i-tracker.exe, without
// running it (VersionIn); unknown when it cannot be read.
func InstalledVersion(exe string) Ver {
	info, err := buildinfo.ReadFile(exe)
	if err != nil {
		return Ver{}
	}
	revision := ""
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			revision = s.Value
		}
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return Ver{}
	}
	v, _ := ParseVer(VersionIn(data, revision))
	return v
}

func (a *Machine) PrepareDir(dir string) error { return PrepareProgramDir(dir) }

func (a *Machine) SecureFile(path string) error { return SetSDDL(path, ExeSDDL) }

func (a *Machine) DeleteAtReboot(path string) error { return deleteAtReboot(path) }

func (a *Machine) ClearPending(dir string) error { return ClearPending(dir) }

// StopService stops the service and waits for it and its process; a service
// that does not stop in time is ended the hard way, because everything after
// this needs it down.
func (a *Machine) StopService(ctx context.Context) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(spsvc.Name)
	if err != nil {
		return nil // nothing to stop
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State == svc.Stopped {
		return nil
	}
	a.mayEndAnyProcess()
	// A killed service counts as failed, and the SCM brings it back within
	// seconds, right into the replacing of its files. Taking the recovery
	// actions away only works before the failure (GoDesk RT-293).
	if err := s.ResetRecoveryActions(); err != nil {
		a.Log.Warn("recovery actions not taken away", "error", err)
	} else {
		defer func() {
			if err := spsvc.SetRecovery(s); err != nil {
				a.Log.Warn("recovery actions not set back", "error", err)
			}
		}()
	}
	var proc windows.Handle
	if st.ProcessId != 0 {
		proc, _ = windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, st.ProcessId)
		defer func() {
			if proc != 0 {
				windows.CloseHandle(proc)
			}
		}()
	}
	if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		a.Log.Warn("stop refused", "error", err) // it may be starting; the wait decides
	}
	if waitState(ctx, s, svc.Stopped, stopWait) != nil {
		st, err = s.Query()
		if err != nil {
			return err
		}
		a.Log.Warn("service did not stop, ending its process", "pid", st.ProcessId)
		if st.ProcessId != 0 {
			if err := endProcess(st.ProcessId); err != nil {
				a.Log.Error("service process not ended", "pid", st.ProcessId, "error", err)
			}
		}
		if err := waitState(ctx, s, svc.Stopped, killWait); err != nil {
			return err
		}
	}
	return a.waitExit(proc)
}

// waitExit waits for the process of a stopped service: until it is gone it
// holds the database and the port, and the next start would fail on them.
func (a *Machine) waitExit(proc windows.Handle) error {
	if proc == 0 {
		return nil
	}
	if ev, _ := windows.WaitForSingleObject(proc, uint32(exitWait.Milliseconds())); ev == windows.WAIT_OBJECT_0 {
		return nil
	}
	a.Log.Warn("process of the stopped service still there, ending it")
	if err := windows.TerminateProcess(proc, 1); err != nil {
		return fmt.Errorf("end the stopped service's process: %w", err)
	}
	if ev, _ := windows.WaitForSingleObject(proc, uint32(killWait.Milliseconds())); ev != windows.WAIT_OBJECT_0 {
		return errors.New("the stopped service's process does not end")
	}
	return nil
}

func endProcess(pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1)
}

// mayEndAnyProcess switches on the right an elevated process holds but does
// not use by default: a console of another signed-in user can otherwise be
// neither inspected nor ended.
func (a *Machine) mayEndAnyProcess() {
	if err := enableDebugPrivilege(); err != nil {
		a.Log.Warn("processes of other users may stay", "error", err)
	}
}

func enableDebugPrivilege() error {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok); err != nil {
		return err
	}
	defer tok.Close()
	name, err := windows.UTF16PtrFromString("SeDebugPrivilege")
	if err != nil {
		return err
	}
	p := windows.Tokenprivileges{PrivilegeCount: 1}
	p.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	if err := windows.LookupPrivilegeValue(nil, name, &p.Privileges[0].Luid); err != nil {
		return err
	}
	return windows.AdjustTokenPrivileges(tok, false, &p, 0, nil, nil)
}

func waitState(ctx context.Context, s *mgr.Service, want svc.State, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("service state %d after %v, want %d", st.State, limit, want)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

// StartService starts the service and waits until it runs and stays up.
func (a *Machine) StartService(ctx context.Context) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(spsvc.Name)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	if err := waitState(ctx, s, svc.Running, startWait); err != nil {
		return err
	}
	for end := time.Now().Add(stayUp); time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State != svc.Running {
			return fmt.Errorf("the service stopped right after its start, state %d", st.State)
		}
	}
	return nil
}

// ApplyService creates the service or sets it back to the definition of
// internal/svc. Right after an uninstall the old service can still be there,
// marked for deletion while anyone has it open (the Services window, say).
func (a *Machine) ApplyService(exe string) error {
	deadline := time.Now().Add(markedWait)
	waited := false
	for {
		err := a.applyService(exe)
		if !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) || time.Now().After(deadline) {
			return err
		}
		if !waited {
			a.Log.Warn("old service still marked for deletion, waiting")
			waited = true
		}
		time.Sleep(pollEvery)
	}
}

// serviceConfig is what kardianos/service passes to CreateService for
// "i-tracker service install" without SERVICE_ACCOUNT_USER.
func serviceConfig() mgr.Config {
	return mgr.Config{
		DisplayName:      spsvc.DisplayName,
		Description:      spsvc.Description,
		StartType:        mgr.StartAutomatic,
		ServiceType:      windows.SERVICE_WIN32_OWN_PROCESS,
		DelayedAutoStart: false,
	}
}

// serviceCommand is the command line CreateService writes for exe.
func serviceCommand(exe string) string {
	return syscall.EscapeArg(exe) + " " + syscall.EscapeArg(spsvc.RunArg)
}

func (a *Machine) applyService(exe string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(spsvc.Name)
	if err != nil {
		if s, err = m.CreateService(spsvc.Name, exe, serviceConfig(), spsvc.RunArg); err != nil {
			return fmt.Errorf("create service: %w", err)
		}
	} else {
		c, err := s.Config()
		if err != nil {
			s.Close()
			return fmt.Errorf("service config: %w", err)
		}
		want := serviceConfig()
		c.BinaryPathName = serviceCommand(exe)
		c.DisplayName, c.Description, c.StartType = want.DisplayName, want.Description, want.StartType
		c.ServiceType, c.DelayedAutoStart, c.Password = want.ServiceType, want.DelayedAutoStart, ""
		if err := s.UpdateConfig(c); err != nil {
			s.Close()
			return fmt.Errorf("update service: %w", err)
		}
	}
	defer s.Close()
	if err := spsvc.SetRecovery(s); err != nil {
		return fmt.Errorf("recovery actions: %w", err)
	}
	if err := eventlog.InstallAsEventCreate(spsvc.Name, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil &&
		!strings.Contains(err.Error(), "exists") {
		return fmt.Errorf("event source: %w", err)
	}
	return nil
}

// RevertService goes back to inv after a failed installation.
func (a *Machine) RevertService(inv Inventory) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(spsvc.Name)
	if err != nil {
		return nil // never created
	}
	defer s.Close()
	if !inv.ServicePresent {
		if err := s.Delete(); err != nil {
			return err
		}
		if err := eventlog.Remove(spsvc.Name); err != nil {
			a.Log.Info("no event source removed", "error", err)
		}
		return nil
	}
	c, err := s.Config()
	if err != nil {
		return err
	}
	if c.BinaryPathName == inv.ServiceCommand {
		return nil
	}
	c.BinaryPathName, c.Password = inv.ServiceCommand, ""
	return s.UpdateConfig(c)
}

// consoles lists the processes of i-tracker.exe started from dir, also under
// a name the binary was set aside with, apart from this process. They are found
// by their full image path, so a copy elsewhere (a test installation, say) is
// left alone.
func consoles(dir string) ([]uint32, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	self := windows.GetCurrentProcessId()
	var out []uint32
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == self || e.ProcessID == 0 || !imageNamed(windows.UTF16ToString(e.ExeFile[:]), ExeName) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if err != nil {
			continue
		}
		var buf [windows.MAX_LONG_PATH]uint16
		n := uint32(len(buf))
		qerr := windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
		windows.CloseHandle(h)
		if qerr == nil && sameFile(filepath.Dir(windows.UTF16ToString(buf[:n])), dir) {
			out = append(out, e.ProcessID)
		}
	}
	return out, nil
}

// CloseConsoles asks the console instances of dir to close, ends what is left
// after a few seconds and waits until all of it is gone. A console instance
// holds the database and the dashboard port, and the service would not start
// beside it. The TUI has no window of its own to close, so in practice it is
// ended; SQLite keeps the database consistent through that.
func (a *Machine) CloseConsoles(ctx context.Context, dir string, notify func()) error {
	a.mayEndAnyProcess()
	pids, err := consoles(dir)
	if err != nil || len(pids) == 0 {
		return err
	}
	a.Log.Info("closing i-Tracker running in a console", "count", len(pids))
	notify()
	closeWindowsOf(pids)
	for end := time.Now().Add(consoleWait); time.Now().Before(end); {
		if left, err := consoles(dir); err != nil || len(left) == 0 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
	}
	left, err := consoles(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, pid := range left {
		a.Log.Warn("ending process", "pid", pid)
		if err := endProcess(pid); err != nil {
			errs = append(errs, fmt.Errorf("process %d: %w", pid, err))
		}
	}
	for end := time.Now().Add(killWait); time.Now().Before(end); {
		now, err := consoles(dir)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		if len(now) == 0 {
			return errors.Join(errs...)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
	}
	return errors.Join(append(errs, errors.New("processes still running after being ended"))...)
}

// closeWindowsOf posts WM_CLOSE to the top-level windows of pids.
func closeWindowsOf(pids []uint32) {
	cb := windows.NewCallback(func(hwnd, _ uintptr) uintptr {
		var pid uint32
		pGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		for _, p := range pids {
			if p == pid {
				pPostMessage.Call(hwnd, wmClose, 0, 0)
			}
		}
		return 1
	})
	pEnumWindows.Call(cb, 0)
}

// ClearPending takes everything at or below dir out of the deletions waiting
// for a reboot. The other entries stay exactly as they are.
func ClearPending(dir string) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, pendingKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	n, typ, err := k.GetValue(pendingValue, nil)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil && !errors.Is(err, registry.ErrShortBuffer) {
		return err
	}
	if typ != regMultiSZ || n == 0 {
		return nil
	}
	raw := make([]byte, n)
	if _, _, err := k.GetValue(pendingValue, raw); err != nil {
		return err
	}
	pairs := parsePending(splitMultiSZ(unsafe.Slice((*uint16)(unsafe.Pointer(&raw[0])), n/2)))
	kept, dropped := withoutDir(pairs, dir)
	if dropped == 0 {
		return nil
	}
	if len(kept) == 0 {
		return k.DeleteValue(pendingValue)
	}
	out := joinMultiSZ(kept)
	name, err := windows.UTF16PtrFromString(pendingValue)
	if err != nil {
		return err
	}
	if r, _, _ := pRegSetValueEx.Call(uintptr(k), uintptr(unsafe.Pointer(name)), 0, regMultiSZ,
		uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)*2)); r != 0 {
		return fmt.Errorf("RegSetValueEx: %w", windows.Errno(r))
	}
	return nil
}
