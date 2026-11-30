// main.go
// The Windows setup of i-Tracker as one file: install, upgrade, repair and uninstall
// Version: 2026.11.30

// Command i-tracker-setup is i-Tracker-Setup-<version>.exe: a double-click
// always ends in a clean, current installation, whatever was on the machine
// (internal/winsetup). It carries i-tracker.exe inside (payload.go) and needs
// no other tool. --silent runs without a window and without the browser, for
// RMM, Intune and GPO start scripts; --uninstall is what Apps & Features runs
// on the copy in the program folder; --demo plays an installation with made-up
// timing, so the look can be judged without touching the machine. Without the
// build tag itracker_payload there is nothing to install, so go build ./...
// stays independent of a release build; cmd/i-tracker-setup-build builds the
// real thing. Linked as a GUI program, so everything worth keeping goes to the
// setup log.
package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"i-tracker/internal/setupui"
	"i-tracker/internal/version"
)

const name = "i-tracker-setup"

// options is what the flags say about a run.
type options struct {
	silent         bool
	allowDowngrade bool
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print the version and exit")
	silent := fs.Bool("silent", false, "run without a window and without opening the dashboard; the exit code and the setup log tell the outcome")
	uninstall := fs.Bool("uninstall", false, "remove i-Tracker completely: service, program folder with configuration, database and logs, Apps & Features entry, shortcut")
	allowDowngrade := fs.Bool("allow-downgrade", false, "replace a newer installation with this version")
	demo := fs.Bool("demo", false, "show the box with a made-up run; changes nothing on this machine")
	demoFail := fs.Bool("demo-fail", false, "like --demo, ending in the failed state")
	lang := fs.String("lang", "", "with --demo: `de` or en instead of the user's language")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "%s: unexpected argument %q\n", name, fs.Arg(0))
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, name, version.Version)
		return 0
	}
	o := options{silent: *silent, allowDowngrade: *allowDowngrade}
	if *demo || *demoFail {
		return runDemo(*lang, *uninstall, *demoFail, stderr)
	}
	if *uninstall {
		return runUninstall(o, stderr)
	}
	c, err := loadPayload(payloadFS, version.Version)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return 1
	}
	return install(c, o, stderr)
}

func runDemo(lang string, uninstall, fail bool, stderr io.Writer) int {
	logger := slog.New(slog.NewTextHandler(stderr, nil)).With("component", name)
	box, err := setupui.Open(setupui.Deps{Lang: lang, OnOpenLog: func() { logger.Info("the log would open here") }})
	if err != nil {
		logger.Error("box failed", "error", err)
		return 1
	}
	if uninstall {
		box.Begin(setupui.TextRemoving, 0.9)
		time.Sleep(2500 * time.Millisecond)
		if fail {
			box.Fail(setupui.TextFailedRemove)
		} else {
			box.Finish(setupui.TextRemoved)
		}
		box.Wait()
		return 0
	}
	play(box, fail)
	box.Wait()
	return 0
}

// play walks through the steps of the real sequence, with their shares of the bar.
func play(box *setupui.Box, fail bool) {
	steps := []struct {
		text setupui.Text
		to   float64
		take time.Duration
	}{
		{setupui.TextChecking, 0.05, 500 * time.Millisecond},
		{setupui.TextCopying, 0.40, 1500 * time.Millisecond},
		{setupui.TextStopping, 0.55, 1200 * time.Millisecond},
		{setupui.TextClosing, 0.55, 1500 * time.Millisecond},
		{setupui.TextReplacing, 0.65, 600 * time.Millisecond},
		{setupui.TextConfiguring, 0.75, 800 * time.Millisecond},
		{setupui.TextStarting, 0.95, 3 * time.Second},
		{setupui.TextFinishing, 1, 400 * time.Millisecond},
	}
	for _, s := range steps {
		box.Begin(s.text, s.to)
		time.Sleep(s.take)
		if fail && s.text == setupui.TextStarting {
			box.Fail(setupui.TextFailedBack)
			return
		}
	}
	box.Finish(setupui.TextUpdated)
}
