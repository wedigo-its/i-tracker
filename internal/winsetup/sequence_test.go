// sequence_test.go
// The installation in a temporary folder against a machine made of a struct
// Version: 2026.11.30

package winsetup

// "A double-click always ends in a clean, current installation": what stays,
// what changes, and above all what is left when a step fails. i-Tracker keeps
// its configuration, database, keys and logs in the program folder, so every
// upgrade case checks that nothing but the payload files changed there.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var errTest = errors.New("test failure")

type fakeSystem struct {
	inv      Inventory
	invErr   error
	stopErr  error
	applyErr error
	startErr []error // per call; nil from then on
	extraErr error
	consoles int
	onStart  func() // what the service writes when it starts

	calls     []string
	reboot    []string
	starts    int
	clearDirs []string
}

func (f *fakeSystem) note(s string) { f.calls = append(f.calls, s) }

func (f *fakeSystem) Inventory(context.Context) (Inventory, error) { return f.inv, f.invErr }
func (f *fakeSystem) PrepareDir(dir string) error {
	f.note("prepare")
	return os.MkdirAll(dir, 0o755)
}
func (f *fakeSystem) SecureFile(string) error           { return nil }
func (f *fakeSystem) StopService(context.Context) error { f.note("stop"); return f.stopErr }
func (f *fakeSystem) CloseConsoles(_ context.Context, _ string, notify func()) error {
	f.note("consoles")
	if f.consoles > 0 {
		notify()
	}
	return nil
}
func (f *fakeSystem) ClearPending(dir string) error {
	f.clearDirs = append(f.clearDirs, dir)
	f.note("clear")
	return nil
}
func (f *fakeSystem) ApplyService(string) error { f.note("apply"); return f.applyErr }
func (f *fakeSystem) RevertService(Inventory) error {
	f.note("revert")
	return nil
}
func (f *fakeSystem) StartService(context.Context) error {
	f.note("start")
	f.starts++
	if f.onStart != nil {
		f.onStart()
	}
	if f.starts <= len(f.startErr) {
		return f.startErr[f.starts-1]
	}
	return nil
}
func (f *fakeSystem) ApplyExtras(string, string, int64) error {
	f.note("extras")
	return f.extraErr
}
func (f *fakeSystem) DeleteAtReboot(p string) error {
	f.reboot = append(f.reboot, p)
	return nil
}

func memFile(name, body string) File {
	sum := sha256.Sum256([]byte(body))
	return File{Name: name, SHA256: hex.EncodeToString(sum[:]), Exec: strings.HasSuffix(name, ".exe"),
		Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader([]byte(body))), nil }}
}

type machine struct {
	t   *testing.T
	dir string
	sys *fakeSystem
	n   int
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	m := &machine{t: t, dir: filepath.Join(t.TempDir(), "i-Tracker"), sys: &fakeSystem{}}
	m.sys.inv.Dir = m.dir
	return m
}

func (m *machine) put(name, body string) {
	m.t.Helper()
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.dir, name), []byte(body), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) read(name string) string {
	m.t.Helper()
	b, err := os.ReadFile(filepath.Join(m.dir, name))
	if err != nil {
		m.t.Fatalf("%s: %v", name, err)
	}
	return string(b)
}

func (m *machine) names() []string {
	m.t.Helper()
	out, err := names(m.dir)
	if err != nil {
		m.t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// snapshot is every file of the folder with its content.
func (m *machine) snapshot() map[string]string {
	out := map[string]string{}
	for _, n := range m.names() {
		out[n] = m.read(n)
	}
	return out
}

func (m *machine) deps() Deps {
	return Deps{Sys: m.sys, Sleep: func(time.Duration) {},
		Unique: func() string { m.n++; return fmt.Sprint(m.n) },
		EnsureConfig: func(dir string) (bool, error) {
			p := filepath.Join(dir, ConfigFile)
			if _, err := os.Stat(p); err == nil {
				return false, nil
			}
			return true, os.WriteFile(p, []byte("default config"), 0o600)
		},
		Payload: Payload{Version: ver(m.t, "v1.0.12.61+88512ed"), Files: []File{
			memFile(ExeName, "new exe"), memFile(SetupExeName, "new setup"), memFile("LICENSE", "license"),
		}}}
}

// manual is an installation made by hand with "i-tracker service install":
// a running service, its data next to the binary, a self-update backup and
// a file that is none of the setup's business.
func (m *machine) manual() {
	m.put(ExeName, "old exe")
	m.put(ConfigFile, "my config")
	m.put("results.db", "years of history")
	m.put("users.db", "users")
	m.put("token.key", "key")
	m.put("city.mmdb", "creds")
	m.put("i-tracker.log", "log")
	m.put(ExeName+".bak", "older exe")
	m.put(ExeName+".update.json", "{}")
	m.put("notes.txt", "mine")
	m.sys.inv = Inventory{Dir: m.dir, ServicePresent: true, ServiceRunning: true, ServiceExe: filepath.Join(m.dir, ExeName),
		ServiceCommand: "old command", ServiceDirOK: true, ExePresent: true, Installed: ver(m.t, "v1.0.11.57+b129586")}
}

func kindOf(t *testing.T, err error) FailKind {
	t.Helper()
	var f *Failure
	if !errors.As(err, &f) {
		t.Fatalf("not a Failure: %v", err)
	}
	return f.Kind
}

// payloadNames are the files a run may write.
func payloadNames(d Deps) []string {
	var out []string
	for _, f := range d.Payload.Files {
		out = append(out, f.Name)
	}
	return out
}

// sameExceptPayload fails when anything but the payload files differs from before.
func (m *machine) sameExceptPayload(before map[string]string, d Deps) {
	m.t.Helper()
	after := m.snapshot()
	for name, body := range before {
		if slices.Contains(payloadNames(d), name) {
			continue
		}
		if got, ok := after[name]; !ok || got != body {
			m.t.Errorf("%s changed: %q, was %q", name, got, body)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok && !slices.Contains(payloadNames(d), name) {
			m.t.Errorf("%s appeared", name)
		}
	}
}

func TestUpgradeTouchesOnlyThePayload(t *testing.T) {
	m := newMachine(t)
	m.manual()
	before := m.snapshot()
	d := m.deps()
	rep, err := Run(context.Background(), d)
	if err != nil || rep.Result != ResultUpdated || rep.Dir != m.dir {
		t.Fatalf("%+v %v", rep, err)
	}
	if m.read(ExeName) != "new exe" || m.read(SetupExeName) != "new setup" || m.read("LICENSE") != "license" {
		t.Fatal("payload not in place")
	}
	m.sameExceptPayload(before, d)
	if slices.Index(m.sys.calls, "stop") > slices.Index(m.sys.calls, "clear") || !slices.Contains(m.sys.calls, "extras") {
		t.Fatalf("calls %v", m.sys.calls)
	}
}

func TestSameVersionIsARepair(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.inv.Installed = ver(t, "v1.0.12.61+88512ed")
	m.put(ExeName, "damaged exe")
	before := m.snapshot()
	d := m.deps()
	rep, err := Run(context.Background(), d)
	if err != nil || rep.Result != ResultRepaired {
		t.Fatalf("%+v %v", rep, err)
	}
	if m.read(ExeName) != "new exe" {
		t.Fatal("not repaired")
	}
	m.sameExceptPayload(before, d)
}

func TestFreshInstallation(t *testing.T) {
	m := newMachine(t)
	rep, err := Run(context.Background(), m.deps())
	if err != nil || rep.Result != ResultInstalled {
		t.Fatalf("%+v %v", rep, err)
	}
	if slices.Contains(m.sys.calls, "stop") {
		t.Fatalf("stopped a service that does not exist: %v", m.sys.calls)
	}
	if m.read(ExeName) != "new exe" || m.read(ConfigFile) != "default config" {
		t.Fatal("no binary or no configuration")
	}
	want := []string{ConfigFile, "LICENSE", SetupExeName, ExeName}
	slices.Sort(want)
	if got := m.names(); !slices.Equal(got, want) {
		t.Fatalf("folder %v, want %v", got, want)
	}
}

// An existing configuration is never replaced by the default one.
func TestConfigurationStays(t *testing.T) {
	m := newMachine(t)
	m.put(ConfigFile, "left from before")
	if _, err := Run(context.Background(), m.deps()); err != nil {
		t.Fatal(err)
	}
	if m.read(ConfigFile) != "left from before" {
		t.Fatal("configuration replaced")
	}
}

func TestFirstInstallationFailingLeavesOnlyTheLog(t *testing.T) {
	m := newMachine(t)
	m.put(SetupLogFile, "the log")
	m.sys.startErr = []error{errTest}
	m.sys.onStart = func() { m.put("results.db", "made by the short run"); m.put("users.db", "made too") }
	_, err := Run(context.Background(), m.deps())
	if kindOf(t, err) != FailFresh {
		t.Fatalf("%v", err)
	}
	if got := m.names(); !slices.Equal(got, []string{SetupLogFile}) {
		t.Fatalf("left behind: %v", got)
	}
}

// A folder without an installation may still hold the data of an earlier one:
// a failed fresh installation takes only what it brought.
func TestFailedFreshInstallationKeepsOldData(t *testing.T) {
	m := newMachine(t)
	m.put(ConfigFile, "old config")
	m.put("results.db", "old history")
	m.sys.startErr = []error{errTest}
	_, err := Run(context.Background(), m.deps())
	if kindOf(t, err) != FailFresh {
		t.Fatalf("%v", err)
	}
	if got := m.names(); !slices.Equal(got, []string{ConfigFile, "results.db"}) || m.read("results.db") != "old history" {
		t.Fatalf("folder %v", got)
	}
}

func TestNewerStays(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.inv.Installed = ver(t, "v1.0.13.70+1234567")
	before := m.snapshot()
	rep, err := Run(context.Background(), m.deps())
	if err != nil || rep.Result != ResultNewerKept {
		t.Fatalf("%+v %v", rep, err)
	}
	if slices.Contains(m.sys.calls, "stop") || slices.Contains(m.sys.calls, "prepare") || slices.Contains(m.sys.calls, "start") {
		t.Fatalf("a newer installation was touched: %v", m.sys.calls)
	}
	if after := m.snapshot(); len(after) != len(before) || after[ExeName] != "old exe" {
		t.Fatal("files changed")
	}
}

func TestNewerStoppedServiceIsStarted(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.inv.Installed = ver(t, "v1.0.13.70+1234567")
	m.sys.inv.ServiceRunning = false
	if rep, err := Run(context.Background(), m.deps()); err != nil || rep.Result != ResultNewerKept || m.sys.starts != 1 {
		t.Fatalf("%+v %v %v", rep, err, m.sys.calls)
	}
}

func TestDowngradeWhenAllowed(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.inv.Installed = ver(t, "v1.0.13.70+1234567")
	d := m.deps()
	d.AllowDowngrade = true
	if rep, err := Run(context.Background(), d); err != nil || rep.Result != ResultUpdated || m.read(ExeName) != "new exe" {
		t.Fatalf("%+v %v", rep, err)
	}
}

// A file that lands wrong on the disk costs nothing: the service has not even stopped.
func TestBadChecksumTouchesNothing(t *testing.T) {
	m := newMachine(t)
	m.manual()
	before := m.snapshot()
	d := m.deps()
	d.Payload.Files[0].SHA256 = strings.Repeat("0", 64)
	_, err := Run(context.Background(), d)
	if kindOf(t, err) != FailKept {
		t.Fatalf("kind %v", kindOf(t, err))
	}
	if slices.Contains(m.sys.calls, "stop") {
		t.Fatalf("calls %v", m.sys.calls)
	}
	if after := m.snapshot(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("folder changed:\n%v\n%v", after, before)
	}
}

func TestStartFailureGoesBack(t *testing.T) {
	m := newMachine(t)
	m.manual()
	before := m.snapshot()
	m.sys.startErr = []error{errTest} // the new one fails, the old one starts
	_, err := Run(context.Background(), m.deps())
	if kindOf(t, err) != FailBack || !errors.Is(err, errTest) {
		t.Fatalf("%v", err)
	}
	if after := m.snapshot(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("the previous state is not back:\n%v\n%v", after, before)
	}
	if m.sys.starts != 2 || !slices.Contains(m.sys.calls, "revert") {
		t.Fatalf("calls %v", m.sys.calls)
	}
	if slices.Contains(m.sys.calls, "extras") {
		t.Fatal("Apps & Features would now name a version that is not installed")
	}
}

func TestBothVersionsFail(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.startErr = []error{errTest, errTest}
	_, err := Run(context.Background(), m.deps())
	if kindOf(t, err) != FailBroken {
		t.Fatalf("%v", err)
	}
	if m.read(ExeName) != "old exe" {
		t.Fatal("the files should still have gone back")
	}
}

func TestServiceThatWillNotStop(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.stopErr = errTest
	_, err := Run(context.Background(), m.deps())
	if kindOf(t, err) != FailKept {
		t.Fatalf("%v", err)
	}
	if m.read(ExeName) != "old exe" {
		t.Fatal("binary replaced")
	}
	if m.sys.starts != 1 {
		t.Fatalf("the service was running and should run again: %v", m.sys.calls)
	}
}

func TestApplyFailureGoesBack(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.applyErr = errTest
	_, err := Run(context.Background(), m.deps())
	if kindOf(t, err) != FailKept {
		t.Fatalf("%v", err)
	}
	if m.read(ExeName) != "old exe" {
		t.Fatal("not back")
	}
}

// A binary without a service (the service was removed by hand) gets its service back.
func TestBinaryWithoutService(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.inv.ServicePresent, m.sys.inv.ServiceRunning, m.sys.inv.ServiceExe = false, false, ""
	if rep, err := Run(context.Background(), m.deps()); err != nil || rep.Result != ResultUpdated {
		t.Fatalf("%+v %v", rep, err)
	}
	if !slices.Contains(m.sys.calls, "apply") || slices.Contains(m.sys.calls, "stop") {
		t.Fatalf("calls %v", m.sys.calls)
	}
}

// A scanner holds a fresh exe for seconds: renames are retried, and a second
// file that cannot be placed brings the first one back as well.
func TestSwapRetriesAndGoesBack(t *testing.T) {
	m := newMachine(t)
	m.manual()
	d := m.deps()
	calls := 0
	d.Rename = func(from, to string) error {
		calls++
		if calls <= 2 {
			return errTest
		}
		return os.Rename(from, to)
	}
	if _, err := Run(context.Background(), d); err != nil {
		t.Fatalf("a short lock must not fail the installation: %v", err)
	}
	if m.read(ExeName) != "new exe" {
		t.Fatal("not replaced")
	}

	m = newMachine(t)
	m.manual()
	before := m.snapshot()
	d = m.deps()
	d.Rename = func(from, to string) error {
		if strings.HasSuffix(from, "LICENSE"+newSuffix) {
			return errTest
		}
		return os.Rename(from, to)
	}
	_, err := Run(context.Background(), d)
	if kindOf(t, err) != FailKept {
		t.Fatalf("%v", err)
	}
	if after := m.snapshot(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("the files that were already replaced did not come back:\n%v\n%v", after, before)
	}
}

// i-Tracker open in a console window: the box says so, after the service stopped.
func TestConsoleIsClosed(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.consoles = 1
	d := m.deps()
	var steps []Step
	d.OnStep = func(s Step, _ float64) { steps = append(steps, s) }
	if _, err := Run(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(steps, StepClosing) || slices.Index(steps, StepClosing) < slices.Index(steps, StepStopping) {
		t.Fatalf("steps %v", steps)
	}
	if slices.Index(m.sys.calls, "consoles") < slices.Index(m.sys.calls, "stop") {
		t.Fatalf("calls %v", m.sys.calls)
	}
}

// The SCM may restart a service that failed shortly before the run; having
// started the old binary under its new name, it would pass for the new version,
// so the service is stopped once more right before the start.
func TestNoRunningServiceReachesTheStart(t *testing.T) {
	m := newMachine(t)
	m.manual()
	if _, err := Run(context.Background(), m.deps()); err != nil {
		t.Fatal(err)
	}
	calls := m.sys.calls
	apply, start := slices.Index(calls, "apply"), slices.Index(calls, "start")
	if apply < 0 || start < 0 || !slices.Contains(calls[apply:start], "stop") {
		t.Fatalf("order %v", calls)
	}
}

// What earlier runs set aside goes; the self-update's backup stays.
func TestLeftoversOfEarlierRunsGo(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.put(ExeName+".old-1999", "of a crashed run")
	m.put(SetupExeName+".old-1999", "of an uninstall")
	m.put(ExeName+".bad-7", "of a failed run")
	m.put(ExeName+".new", "of a crashed run")
	if _, err := Run(context.Background(), m.deps()); err != nil {
		t.Fatal(err)
	}
	for _, n := range m.names() {
		if strings.Contains(n, oldInfix) || strings.Contains(n, badInfix) || strings.HasSuffix(n, newSuffix) {
			t.Errorf("left: %s", n)
		}
	}
	if m.read(ExeName+".bak") != "older exe" {
		t.Error("the backup of the self-update was touched")
	}
}

// Nothing that now holds a new file may be marked for deletion at the next
// reboot, and what was pending for the folder is cleared before the swap.
func TestRebootCannotTakeTheNewBinary(t *testing.T) {
	m := newMachine(t)
	m.manual()
	d := m.deps()
	d.RemoveAll = func(p string) error {
		if strings.Contains(filepath.Base(p), oldInfix) {
			return errTest // held by a process that refuses to end
		}
		return os.RemoveAll(p)
	}
	if _, err := Run(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if len(m.sys.reboot) == 0 {
		t.Fatal("the locked old binary was not marked at all, the case did not happen")
	}
	for _, p := range m.sys.reboot {
		if !strings.Contains(filepath.Base(p), oldInfix) {
			t.Fatalf("%s is marked for deletion at the next reboot", p)
		}
	}
	if !slices.Contains(m.sys.clearDirs, m.dir) {
		t.Fatalf("pending deletions cleared for %v, not the program folder", m.sys.clearDirs)
	}
	if clear, apply := slices.Index(m.sys.calls, "clear"), slices.Index(m.sys.calls, "apply"); clear < 0 || clear > apply {
		t.Fatalf("order %v", m.sys.calls)
	}
}

func TestExtrasDoNotFailTheInstallation(t *testing.T) {
	m := newMachine(t)
	m.sys.extraErr = errTest
	if rep, err := Run(context.Background(), m.deps()); err != nil || rep.Result != ResultInstalled {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestInventoryFailureTouchesNothing(t *testing.T) {
	m := newMachine(t)
	m.sys.invErr = errTest
	if _, err := Run(context.Background(), m.deps()); kindOf(t, err) != FailKept || len(m.sys.calls) != 0 {
		t.Fatalf("%v %v", err, m.sys.calls)
	}
}

func TestStepsRiseToTheEnd(t *testing.T) {
	m := newMachine(t)
	m.manual()
	m.sys.consoles = 1
	d := m.deps()
	var ends []float64
	var steps []Step
	d.OnStep = func(s Step, to float64) { steps, ends = append(steps, s), append(ends, to) }
	if _, err := Run(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if len(steps) != len(stepEnds) || ends[len(ends)-1] != 1 || !slices.IsSorted(ends) {
		t.Fatalf("steps %v ends %v", steps, ends)
	}
}
