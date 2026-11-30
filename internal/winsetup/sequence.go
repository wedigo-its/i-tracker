// sequence.go
// The installation in order, with its way back at every step
// Version: 2026.11.30

package winsetup

// Everything that can fail without harm comes first, so a full disk costs
// nothing; the running version stops only once its successor lies complete and
// checked next to it; and until the new version runs, the way back stays open.
// It overwrites the program files of the payload instead of uninstalling and
// installing, and leaves everything else in the program folder alone: that is
// i-Tracker's configuration, database, keys and logs. Every step looks at what
// is there instead of assuming, so a run that died halfway is repaired by the
// next one. The machine sits behind System, which makes all of this testable in
// a temporary folder; the Windows half is machine_windows.go. Taken from the
// GoDesk setup and cut down to one folder.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	newSuffix = ".new"
	oldInfix  = ".old-"
	badInfix  = ".bad-"
)

// Step is a part of the run the user sees.
type Step int

const (
	StepChecking Step = iota
	StepCopying
	StepStopping
	StepClosing // a console window of i-Tracker is still open and gets closed
	StepReplacing
	StepConfiguring
	StepStarting
	StepFinishing
)

// stepEnds is the share of the bar done at the end of each step: copying and
// the start of the service take the time.
var stepEnds = [...]float64{0.05, 0.40, 0.55, 0.55, 0.65, 0.75, 0.95, 1}

// File is one file of the payload; all of them go into the program folder.
type File struct {
	Name   string
	SHA256 string // hex, of the content as it lands on disk
	Exec   bool   // a binary: gets ExeSDDL
	Open   func() (io.ReadCloser, error)
}

// Payload is what the setup carries.
type Payload struct {
	Version Ver
	Files   []File
}

// System is the machine, as far as the sequence needs it.
type System interface {
	Inventory(ctx context.Context) (Inventory, error)
	// PrepareDir makes sure the program folder exists and is no link.
	PrepareDir(dir string) error
	SecureFile(path string) error
	StopService(ctx context.Context) error
	// CloseConsoles ends the i-tracker.exe processes started from dir by
	// hand (the console window), calling notify first if there are any.
	CloseConsoles(ctx context.Context, dir string, notify func()) error
	ClearPending(dir string) error
	ApplyService(exe string) error
	// RevertService goes back to inv: the command line it had, or no service.
	RevertService(inv Inventory) error
	StartService(ctx context.Context) error
	// ApplyExtras is the Apps & Features entry and the Start menu shortcut; a
	// failure there costs comfort, not the installation.
	ApplyExtras(dir, version string, sizeBytes int64) error
	DeleteAtReboot(path string) error
}

// Deps wires a run.
type Deps struct {
	Payload        Payload
	Sys            System
	AllowDowngrade bool
	// EnsureConfig writes the default config.yaml into dir when there is none
	// and says whether it did; without one the service would not start.
	EnsureConfig func(dir string) (bool, error) // optional
	OnStep       func(Step, float64)            // optional
	Logger       *slog.Logger                   // optional
	Rename       func(from, to string) error    // optional: os.Rename
	RemoveAll    func(path string) error        // optional: os.RemoveAll
	Sleep        func(time.Duration)            // optional: time.Sleep
	Unique       func() string                  // optional: from the clock; names of files set aside
	Now          func() time.Time               // optional: time.Now
}

// Result says how a run ended without failing.
type Result int

const (
	ResultInstalled Result = iota // there was nothing before
	ResultUpdated                 // an older (or, allowed, newer) version was replaced
	ResultRepaired                // the same version was written again
	ResultNewerKept               // a healthy newer installation stays
)

func (r Result) String() string {
	return [...]string{"installed", "updated", "repaired", "newer-kept"}[r]
}

// Report is the outcome of a run that did not fail.
type Report struct {
	Result Result
	Dir    string // the program folder
}

// FailKind says what a failure means for the person at the machine.
type FailKind int

const (
	FailKept   FailKind = iota // installation failed, the previous version is as it was
	FailBack                   // the new version would not start, the previous one runs again
	FailFresh                  // there was no previous version, and none is left behind
	FailBroken                 // neither runs; running the setup again repairs it
)

// Failure carries the kind and the reason.
type Failure struct {
	Kind FailKind
	Err  error
}

func (f *Failure) Error() string { return f.Err.Error() }
func (f *Failure) Unwrap() error { return f.Err }

type run struct {
	Deps
	dir, exe      string
	action        Action
	before        []string // the names in the folder before anything was written
	createdConfig bool
}

// Run installs.
func Run(ctx context.Context, d Deps) (Report, error) {
	if d.Logger == nil {
		d.Logger = slog.New(slog.DiscardHandler)
	}
	if d.OnStep == nil {
		d.OnStep = func(Step, float64) {}
	}
	if d.Rename == nil {
		d.Rename = os.Rename
	}
	if d.RemoveAll == nil {
		d.RemoveAll = os.RemoveAll
	}
	if d.Sleep == nil {
		d.Sleep = time.Sleep
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Unique == nil {
		d.Unique = func() string { return d.Now().UTC().Format("20060102150405.000000000") }
	}
	r := &run{Deps: d}
	res, err := r.run(ctx)
	return Report{Result: res, Dir: r.dir}, err
}

func (r *run) step(s Step) {
	r.Logger.Info("step", "step", int(s))
	r.OnStep(s, stepEnds[s])
}

func (r *run) run(ctx context.Context) (Result, error) {
	r.step(StepChecking)
	inv, err := r.Sys.Inventory(ctx)
	if err != nil {
		return 0, &Failure{FailKept, fmt.Errorf("inventory: %w", err)}
	}
	r.dir = inv.Dir
	r.exe = filepath.Join(r.dir, ExeName)
	r.action = Decide(inv, r.exe, r.Payload.Version, r.AllowDowngrade)
	r.Logger.Info("inventory", "action", r.action.String(), "dir", r.dir, "service", inv.ServicePresent, "running", inv.ServiceRunning,
		"disabled", inv.ServiceDisabled, "service_exe", inv.ServiceExe, "apps_dir", inv.AppsDir, "exe_present", inv.ExePresent,
		"installed", inv.Installed.String(), "payload", r.Payload.Version.String())
	if r.action == ActionKeepNewer {
		if !inv.ServiceRunning {
			if err := r.Sys.StartService(ctx); err != nil {
				r.Logger.Warn("the newer installation's service did not start", "error", err)
			}
		}
		return ResultNewerKept, nil
	}
	keptKind := FailKept
	if r.action == ActionFresh {
		keptKind = FailFresh
	}

	r.step(StepCopying)
	if err := r.Sys.PrepareDir(r.dir); err != nil {
		return 0, &Failure{keptKind, fmt.Errorf("program folder: %w", err)}
	}
	if r.before, err = names(r.dir); err != nil {
		return 0, &Failure{keptKind, fmt.Errorf("program folder: %w", err)}
	}
	if err := r.stage(); err != nil {
		r.removeStaged()
		return 0, &Failure{keptKind, fmt.Errorf("copy: %w", err)}
	}

	r.step(StepStopping)
	if inv.ServicePresent {
		if err := r.Sys.StopService(ctx); err != nil {
			r.removeStaged()
			if inv.ServiceRunning {
				if serr := r.Sys.StartService(ctx); serr != nil {
					r.Logger.Warn("service not started again", "error", serr)
				}
			}
			return 0, &Failure{keptKind, fmt.Errorf("stop service: %w", err)}
		}
	}
	if err := r.Sys.CloseConsoles(ctx, r.dir, func() { r.step(StepClosing) }); err != nil {
		r.Logger.Warn("some processes stayed", "error", err) // the swap sets their binary aside
	}

	r.step(StepReplacing)
	if err := r.Sys.ClearPending(r.dir); err != nil {
		return r.back(ctx, inv, nil, FailKept, fmt.Errorf("pending deletions: %w", err))
	}
	swapped, err := r.swap()
	if err != nil {
		return r.back(ctx, inv, swapped, FailKept, fmt.Errorf("replace files: %w", err))
	}

	r.step(StepConfiguring)
	if r.EnsureConfig != nil {
		if r.createdConfig, err = r.EnsureConfig(r.dir); err != nil {
			return r.back(ctx, inv, swapped, FailKept, fmt.Errorf("default configuration: %w", err))
		}
		if r.createdConfig {
			r.Logger.Info("default configuration written", "file", filepath.Join(r.dir, ConfigFile))
		}
	}
	if err := r.Sys.ApplyService(r.exe); err != nil {
		return r.back(ctx, inv, swapped, FailKept, fmt.Errorf("service: %w", err))
	}
	// A service that crashed shortly before this run can still have a restart
	// waiting at the SCM, which nothing can take back. If it fired, the old
	// binary runs under its new name and the start below would take that for
	// done; a stopped service costs this nothing (GoDesk RT-293).
	if inv.ServicePresent {
		if err := r.Sys.StopService(ctx); err != nil {
			return r.back(ctx, inv, swapped, FailKept, fmt.Errorf("stop service: %w", err))
		}
	}

	r.step(StepStarting)
	if err := r.Sys.StartService(ctx); err != nil {
		return r.back(ctx, inv, swapped, FailBack, fmt.Errorf("start: %w", err))
	}

	r.step(StepFinishing)
	if err := r.Sys.ApplyExtras(r.dir, r.Payload.Version.String(), r.size()); err != nil {
		r.Logger.Warn("extras", "error", err) // running the setup again repairs them
	}
	r.cleanup(swapped)
	switch c := inv.Installed.Compare(r.Payload.Version); {
	case r.action == ActionFresh:
		return ResultInstalled, nil
	case c == 0 && inv.ExePresent:
		return ResultRepaired, nil
	}
	return ResultUpdated, nil
}

func (r *run) path(f File) string { return filepath.Join(r.dir, f.Name) }

func names(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out, nil
}

// stage writes each file next to its place and checks what landed on the disk.
func (r *run) stage() error {
	for _, f := range r.Payload.Files {
		tmp := r.path(f) + newSuffix
		if err := r.writeFile(f, tmp); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		if f.Exec {
			if err := r.Sys.SecureFile(tmp); err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
		}
	}
	return nil
}

func (r *run) writeFile(f File, tmp string) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) { // of a run that died
		return err
	}
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, src); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	check, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer check.Close()
	h := sha256.New()
	if _, err := io.Copy(h, check); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, f.SHA256) {
		return fmt.Errorf("checksum on disk %s, want %s", got, f.SHA256)
	}
	return nil
}

func (r *run) removeStaged() {
	for _, f := range r.Payload.Files {
		if err := os.Remove(r.path(f) + newSuffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.Logger.Warn("staged file not removed", "file", f.Name, "error", err)
		}
	}
}

// swapped is one file that has taken its place.
type swapped struct {
	file   File
	target string
	old    string // where the previous file went; empty when there was none
}

// retry gets past the seconds for which a virus scanner holds a freshly
// written .exe: 5 tries, 200 ms up to 3 s.
func (r *run) retry(from, to string) error {
	wait := 200 * time.Millisecond
	var err error
	for try := range 5 {
		if err = r.Rename(from, to); err == nil {
			return nil
		}
		if try < 4 {
			r.Sleep(wait)
			wait = min(wait*3, 3*time.Second)
		}
	}
	return err
}

// swap sets each previous file aside under a name of its own, which works
// even for a running .exe, and moves the new one in. It returns what it did,
// also on failure.
func (r *run) swap() ([]swapped, error) {
	var done []swapped
	for _, f := range r.Payload.Files {
		s := swapped{file: f, target: r.path(f)}
		if _, err := os.Lstat(s.target); err == nil {
			s.old = s.target + oldInfix + r.Unique()
			if err := r.retry(s.target, s.old); err != nil {
				return done, fmt.Errorf("set aside %s: %w", f.Name, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return done, err
		}
		if err := r.retry(s.target+newSuffix, s.target); err != nil {
			if s.old != "" {
				if berr := r.retry(s.old, s.target); berr != nil {
					return done, errors.Join(err, berr)
				}
			}
			return done, fmt.Errorf("place %s: %w", f.Name, err)
		}
		done = append(done, s)
	}
	return done, nil
}

// back undoes what was done and brings the previous state up again, and says
// what that means.
func (r *run) back(ctx context.Context, inv Inventory, done []swapped, kind FailKind, cause error) (Result, error) {
	r.Logger.Error("going back", "error", cause)
	broken := false
	if err := r.Sys.StopService(ctx); err != nil {
		r.Logger.Warn("stop before going back", "error", err) // absent, on a fresh machine
	}
	for _, s := range slices.Backward(done) {
		if err := r.restore(s); err != nil {
			r.Logger.Error("file not restored", "file", s.file.Name, "error", err)
			broken = true
		}
	}
	r.removeStaged()
	if err := r.Sys.RevertService(inv); err != nil {
		r.Logger.Error("service not restored", "error", err)
		broken = true
	}
	fresh := !inv.ServicePresent && !inv.ExePresent
	if fresh {
		r.removeNew() // what the short run of the new service wrote, the default configuration too
	} else if r.createdConfig {
		r.removeNow(filepath.Join(r.dir, ConfigFile))
	}
	if fresh {
		if broken {
			return 0, &Failure{FailBroken, cause}
		}
		return 0, &Failure{FailFresh, cause}
	}
	if !inv.ServicePresent {
		kind = FailKept // a binary without a service: it is back, and nothing was running
	} else if err := r.Sys.StartService(ctx); err != nil {
		r.Logger.Error("the previous version did not start", "error", err)
		broken = true
	}
	if broken {
		return 0, &Failure{FailBroken, cause}
	}
	return 0, &Failure{kind, cause}
}

// removeNew removes from a folder that held no installation whatever this run
// put there, except the setup log, which the failed box offers to open.
func (r *run) removeNew() {
	now, err := names(r.dir)
	if err != nil {
		return
	}
	for _, n := range now {
		if slices.Contains(r.before, n) || strings.EqualFold(n, SetupLogFile) || strings.EqualFold(n, SetupLogFile+".1") {
			continue
		}
		r.removeNow(filepath.Join(r.dir, n))
	}
}

// removeNow removes path, trying a few times, but never schedules it for the
// reboot: these names are taken again by the next installation.
func (r *run) removeNow(path string) {
	wait := 200 * time.Millisecond
	for try := range 3 {
		err := r.RemoveAll(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		if try < 2 {
			r.Sleep(wait)
			wait *= 3
		} else {
			r.Logger.Warn("not removed", "file", path, "error", err)
		}
	}
}

func (r *run) restore(s swapped) error {
	if err := os.Remove(s.target); err != nil && !errors.Is(err, os.ErrNotExist) {
		aside := s.target + badInfix + r.Unique() // in use: out of the way, gone after the next reboot
		if err := r.retry(s.target, aside); err != nil {
			return err
		}
		if err := r.Sys.DeleteAtReboot(aside); err != nil {
			r.Logger.Warn("set aside file stays", "file", aside, "error", err)
		}
	}
	if s.old == "" {
		return nil
	}
	return r.retry(s.old, s.target)
}

// cleanup removes what the new version replaced and what earlier runs set
// aside under the names of the payload files; nothing else in the folder.
func (r *run) cleanup(done []swapped) {
	for _, s := range done {
		if s.old != "" {
			r.discard(s.old)
		}
	}
	for _, f := range r.Payload.Files {
		for _, infix := range []string{oldInfix, badInfix} {
			left, _ := filepath.Glob(r.path(f) + infix + "*")
			for _, p := range left {
				r.Logger.Info("removing leftover", "file", filepath.Base(p))
				r.discard(p)
			}
		}
	}
}

// discard removes path now, or at the next reboot if it stays in use. Only
// names that nothing else will ever take reach this: never a place a new file
// has just gone to.
func (r *run) discard(path string) {
	wait := 200 * time.Millisecond
	for try := range 3 {
		err := r.RemoveAll(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		if try < 2 {
			r.Sleep(wait)
			wait *= 3
		}
	}
	if err := r.Sys.DeleteAtReboot(path); err != nil {
		r.Logger.Warn("not removed", "file", path, "error", err)
	}
}

func (r *run) size() int64 {
	var total int64
	for _, f := range r.Payload.Files {
		if st, err := os.Stat(r.path(f)); err == nil {
			total += st.Size()
		}
	}
	return total
}
