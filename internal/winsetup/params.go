// params.go
// Names and access rules of a Windows installation made by the setup
// Version: 2026.11.30

// Package winsetup installs, upgrades, repairs and removes i-Tracker on
// Windows for cmd/i-tracker-setup: the decision what to do with what is on the
// machine (plan.go), the installation in order with its way back
// (sequence.go) and the real machine behind it (machine_windows.go,
// extras_windows.go). i-Tracker keeps its configuration, database, keys and
// logs in its program folder, so an upgrade replaces the program files of the
// payload and nothing else there; only the uninstall removes the folder.
// The service is registered with the values of internal/svc, exactly as
// "i-tracker service install" does, so self-update, the service subcommands
// and the console window work the same with both.
package winsetup

const (
	ExeName      = "i-tracker.exe"
	SetupExeName = "i-tracker-setup.exe" // the setup's own copy, run by Apps & Features with --uninstall
	ProgramDir   = "i-Tracker"           // below %ProgramFiles%
	ConfigFile   = "config.yaml"
	SetupLogFile = "i-tracker-setup.log" // in the program folder; the previous run's becomes .1
	ShortcutFile = "i-Tracker.url"       // in the Start menu of all users, opens the dashboard

	// A new program folder: SYSTEM and Administrators only. It holds the
	// configuration with the token key, the database with the users and the
	// results, and the service runs its binary as LocalSystem.
	ProgramDirSDDL = "D:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	// The binaries the setup places: users may read and run them (the icon in
	// Apps & Features and the Start menu comes from the setup copy) but never
	// write them. 0x1200a9 is FILE_GENERIC_READ | FILE_EXECUTE.
	ExeSDDL = "D:PAI(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x1200a9;;;BU)"

	// DefaultListen is the dashboard address of a configuration without web.listen.
	DefaultListen = "127.0.0.1:8000"
)
