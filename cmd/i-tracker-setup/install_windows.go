//go:build windows

// install_windows.go
// One run of the setup or the uninstall on Windows: the box on one side, internal/winsetup on the other

package main

// In between is what each outcome means for the person in front of it: the
// reasons go to the setup log, in English, and the box says it in plain words.
// Only at the very end, with the service running, the dashboard opens in the
// default browser of the signed-in user (not with --silent).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"i-tracker/internal/config"
	"i-tracker/internal/setupui"
	"i-tracker/internal/version"
	"i-tracker/internal/winsetup"
)

// dashboardWait is how long the setup waits for the dashboard to listen before it opens the browser anyway.
const dashboardWait = 20 * time.Second

var stepTexts = map[winsetup.Step]setupui.Text{
	winsetup.StepChecking:    setupui.TextChecking,
	winsetup.StepCopying:     setupui.TextCopying,
	winsetup.StepStopping:    setupui.TextStopping,
	winsetup.StepClosing:     setupui.TextClosing,
	winsetup.StepReplacing:   setupui.TextReplacing,
	winsetup.StepConfiguring: setupui.TextConfiguring,
	winsetup.StepStarting:    setupui.TextStarting,
	winsetup.StepFinishing:   setupui.TextFinishing,
}

var failTexts = map[winsetup.FailKind]setupui.Text{
	winsetup.FailKept:   setupui.TextFailedKept,
	winsetup.FailBack:   setupui.TextFailedBack,
	winsetup.FailFresh:  setupui.TextFailedFresh,
	winsetup.FailBroken: setupui.TextFailedBroken,
}

var doneTexts = map[winsetup.Result]setupui.Text{
	winsetup.ResultInstalled: setupui.TextDone,
	winsetup.ResultUpdated:   setupui.TextUpdated,
	winsetup.ResultRepaired:  setupui.TextRepaired,
	winsetup.ResultNewerKept: setupui.TextNewer,
}

// start is the common beginning of setup and uninstall: rights, the machine-wide lock and the box.
func start(o options, stderr io.Writer) (release func(), box *setupui.Box, log *winsetup.Log, ok bool) {
	log = &winsetup.Log{}
	openBox := func() {
		if o.silent {
			return
		}
		b, err := setupui.Open(setupui.Deps{OnOpenLog: func() { winsetup.ShowLog(log.Path()) }})
		if err != nil {
			log.Logger().Error("no window", "error", err) // the installation does not need one
			return
		}
		box = b
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		fmt.Fprintf(stderr, "%s: needs administrator rights\n", name)
		return nil, nil, log, false
	}
	release, err := winsetup.Single()
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		openBox()
		if box != nil {
			box.Fail(setupui.TextFailedBusy)
			box.Wait()
		}
		return nil, nil, log, false
	}
	openBox()
	return release, box, log, true
}

func install(c content, o options, stderr io.Writer) int {
	release, box, log, ok := start(o, stderr)
	if !ok {
		return 1
	}
	defer release()
	defer log.Close()
	logger := log.Logger()
	logger.Info("setup", "version", version.Version, "silent", o.silent, "allow_downgrade", o.allowDowngrade)

	self, err := os.Executable()
	if err != nil {
		return fail(box, logger, stderr, winsetup.FailKept, err)
	}
	m := &winsetup.Machine{Log: logger, SetupExe: self}
	// The log belongs into the program folder, so the folder is found first;
	// a new one is created here, with its access rules.
	inv, invErr := m.Inventory(context.Background())
	if invErr == nil {
		if err := winsetup.PrepareProgramDir(inv.Dir); err == nil {
			err = log.Open(filepath.Join(inv.Dir, winsetup.SetupLogFile))
		}
		if err != nil {
			logger.Warn("setup log not in the program folder", "error", err)
		}
	}
	if log.Path() == "" {
		if err := log.Open(filepath.Join(os.TempDir(), "i-tracker-setup-"+time.Now().UTC().Format("20060102-150405")+".log")); err != nil {
			fmt.Fprintf(stderr, "%s: setup log: %v\n", name, err)
		}
	}

	d := winsetup.Deps{Payload: c.payload, Sys: m, AllowDowngrade: o.allowDowngrade, Logger: logger, EnsureConfig: ensureConfig}
	if f, err := selfFile(self); err == nil {
		d.Payload.Files = append(d.Payload.Files, f)
	} else {
		logger.Warn("the setup is not copied into the program folder", "error", err)
	}
	if box != nil {
		d.OnStep = func(s winsetup.Step, to float64) { box.Begin(stepTexts[s], to) }
	}
	// The setup run from the program folder (a repair) cannot copy itself onto itself.
	if invErr == nil && strings.EqualFold(filepath.Clean(filepath.Join(inv.Dir, winsetup.SetupExeName)), filepath.Clean(self)) {
		d.Payload.Files = withoutSetupCopy(d.Payload.Files)
	}

	rep, err := winsetup.Run(context.Background(), d)
	if err != nil {
		kind := winsetup.FailBroken
		var f *winsetup.Failure
		if errors.As(err, &f) {
			kind = f.Kind
		}
		return fail(box, logger, stderr, kind, err)
	}
	logger.Info("setup finished", "result", rep.Result.String(), "dir", rep.Dir)
	if box == nil {
		return 0
	}
	url := winsetup.DashboardURLOf(rep.Dir)
	if !winsetup.WaitDashboard(url, dashboardWait) {
		// The first-run setup page listens on loopback only, whatever web.listen says.
		if lo := winsetup.LoopbackURL(url); lo != url && winsetup.WaitDashboard(lo, time.Second) {
			url = lo
		} else {
			logger.Warn("the dashboard does not answer yet", "url", url)
		}
	}
	box.Finish(doneTexts[rep.Result])
	if err := winsetup.OpenAsShellUser(url); err != nil {
		logger.Warn("browser not opened", "url", url, "error", err) // the Start menu has the shortcut
	} else {
		logger.Info("dashboard opened", "url", url)
	}
	box.Wait()
	return 0
}

// withoutSetupCopy drops the copy of the setup from the files to install.
func withoutSetupCopy(files []winsetup.File) []winsetup.File {
	out := files[:0:0]
	for _, f := range files {
		if f.Name != winsetup.SetupExeName {
			out = append(out, f)
		}
	}
	return out
}

// ensureConfig writes the default config.yaml, the same one the first start in
// a console writes, when the folder has none: the service does not start
// without it. On its first start the service creates the admin account and writes
// its password to initial-admin-password.txt next to the configuration.
func ensureConfig(dir string) (bool, error) {
	path := filepath.Join(dir, winsetup.ConfigFile)
	if _, err := os.Lstat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if _, err := config.CreateDefault(path); err != nil {
		return true, err
	}
	return true, nil
}

func fail(box *setupui.Box, logger *slog.Logger, stderr io.Writer, kind winsetup.FailKind, err error) int {
	logger.Error("setup failed", "error", err)
	fmt.Fprintf(stderr, "%s: %v\n", name, err)
	if box != nil {
		box.Fail(failTexts[kind])
		box.Wait()
	}
	return 1
}

func runUninstall(o options, stderr io.Writer) int {
	release, box, log, ok := start(o, stderr)
	if !ok {
		return 1
	}
	defer release()
	defer log.Close()
	if err := log.Open(winsetup.UninstallLogPath()); err != nil {
		fmt.Fprintf(stderr, "%s: uninstall log: %v\n", name, err)
	}
	logger := log.Logger()
	logger.Info("uninstall", "version", version.Version, "silent", o.silent)
	if box != nil {
		box.Begin(setupui.TextRemoving, 0.9)
	}
	m := &winsetup.Machine{Log: logger}
	inv, err := m.Inventory(context.Background())
	if err == nil {
		logger.Info("inventory", "dir", inv.Dir, "service", inv.ServicePresent, "service_exe", inv.ServiceExe, "apps_dir", inv.AppsDir)
		err = winsetup.Remove(context.Background(), inv.Dir, logger)
	}
	if err != nil {
		logger.Error("uninstall failed", "error", err)
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		if box != nil {
			box.Fail(setupui.TextFailedRemove)
			box.Wait()
		}
		return 1
	}
	logger.Info("uninstall finished")
	if box != nil {
		box.Finish(setupui.TextRemoved)
		box.Wait()
	}
	return 0
}
