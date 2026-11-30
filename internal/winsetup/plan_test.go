// plan_test.go
// The decisions of the setup as plain functions: target folder, action, versions, URLs, what the uninstall takes
// Version: 2026.11.30

package winsetup

import (
	"slices"
	"strings"
	"testing"

	"i-tracker/internal/config"
)

func ver(t *testing.T, s string) Ver {
	t.Helper()
	v, ok := ParseVer(s)
	if !ok {
		t.Fatalf("ParseVer(%q) failed", s)
	}
	return v
}

func TestParseVerAndOrder(t *testing.T) {
	for _, bad := range []string{"", "dev", "v", "abc", "v1", "1.x.2", "v1.0.0.0.0"} {
		if _, ok := ParseVer(bad); ok {
			t.Errorf("ParseVer(%q) accepted", bad)
		}
	}
	// The order of the self-updater: numbers part by part, one part more is newer, commit and -dirty do not count.
	order := []string{"v1.0.9", "v1.0.9.48+034d261", "v1.0.10.49+be67aad", "v1.0.12.59+00f038d", "v1.0.12.61+88512ed", "v1.0.13", "v2.0.0"}
	for i := 1; i < len(order); i++ {
		if ver(t, order[i-1]).Compare(ver(t, order[i])) >= 0 {
			t.Errorf("%s should be older than %s", order[i-1], order[i])
		}
	}
	if ver(t, "v1.0.12.61+88512ed").Compare(ver(t, "v1.0.12.61+88512ed-dirty")) != 0 {
		t.Error("-dirty changes the order")
	}
	if (Ver{}).Compare(ver(t, "v0.0.1")) >= 0 || (Ver{}).Known() || (Ver{}).String() != "unknown" {
		t.Error("an unknown version must be older than every known one")
	}
	if got := ver(t, "v1.0.12.61+88512ed").FileVersion(); got != "1.0.12.61" {
		t.Errorf("file version %q", got)
	}
	if got := ver(t, "v1.0.9").FileVersion(); got != "1.0.9.0" {
		t.Errorf("file version %q", got)
	}
}

func TestVersionIn(t *testing.T) {
	const rev = "88512edefcb6e9eaa77786df19b6e7648fc615f9"
	cases := map[string]string{
		"\x00dashboard v1.0.9.48+034d261 example\x00v1.0.12.61+88512ed\x00rest": "v1.0.12.61+88512ed",
		"go1.27.1v1.0.12.61+88512edabcdef windows":                              "v1.0.12.61+88512ed", // hex of the next string
		"xx v1.0.12.61+88512ed-dirtyyy":                                         "v1.0.12.61+88512ed-dirty",
		"v1.0.12.61+88512edefc":                                                 "v1.0.12.61+88512edefc", // a longer short hash
		"only v1.0.9 here":                                                      "",
		"v1.0.9.48+034d261 of another build":                                    "",
	}
	for data, want := range cases {
		if got := VersionIn([]byte(data), rev); got != want {
			t.Errorf("VersionIn(%q) = %q, want %q", data, got, want)
		}
	}
	if got := VersionIn([]byte("v1.0.12.61+88512ed"), ""); got != "" {
		t.Errorf("without a revision: %q", got)
	}
}

func TestTarget(t *testing.T) {
	const def = `C:\Program Files\i-Tracker`
	protected := []string{`C:\Windows`, `C:\Program Files`, `C:\Users`}
	cases := []struct {
		name string
		inv  Inventory
		want string
	}{
		{"nothing", Inventory{}, def},
		{"manual installation", Inventory{ServiceExe: `C:\i-Tracker\i-tracker.exe`, ServiceDirOK: true}, `C:\i-Tracker`},
		{"service folder gone", Inventory{ServiceExe: `D:\gone\i-tracker.exe`}, def},
		{"Apps entry only", Inventory{AppsDir: `D:\Apps\i-Tracker\`, AppsDirOK: true}, `D:\Apps\i-Tracker`},
		{"Apps entry without binary", Inventory{AppsDir: `D:\Apps\i-Tracker`}, def},
		{"service wins", Inventory{ServiceExe: `C:\i-Tracker\i-tracker.exe`, ServiceDirOK: true, AppsDir: `D:\x`, AppsDirOK: true}, `C:\i-Tracker`},
		{"drive root", Inventory{ServiceExe: `C:\i-tracker.exe`, ServiceDirOK: true}, def},
		{"Windows folder", Inventory{ServiceExe: `C:\WINDOWS\i-tracker.exe`, ServiceDirOK: true}, def},
		{"Program Files root", Inventory{ServiceExe: `C:\Program Files\i-tracker.exe`, ServiceDirOK: true}, def},
	}
	for _, c := range cases {
		if got := Target(c.inv, def, protected); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDecide(t *testing.T) {
	const exe = `C:\i-Tracker\i-tracker.exe`
	payload := ver(t, "v1.0.12.61+88512ed")
	healthy := Inventory{ServicePresent: true, ServiceExe: exe, ExePresent: true}
	with := func(inv Inventory, v string) Inventory {
		if v != "" {
			inv.Installed = ver(t, v)
		}
		return inv
	}
	cases := []struct {
		name  string
		inv   Inventory
		allow bool
		want  Action
	}{
		{"nothing", Inventory{}, false, ActionFresh},
		{"older", with(healthy, "v1.0.11.57+b129586"), false, ActionOverwrite},
		{"same version: repair", with(healthy, "v1.0.12.61+88512ed"), false, ActionOverwrite},
		{"unknown version", healthy, false, ActionOverwrite},
		{"newer stays", with(healthy, "v1.0.13.70+1234567"), false, ActionKeepNewer},
		{"newer with allow-downgrade", with(healthy, "v1.0.13.70+1234567"), true, ActionOverwrite},
		{"newer but disabled", with(Inventory{ServicePresent: true, ServiceExe: exe, ExePresent: true, ServiceDisabled: true}, "v1.0.13"), false, ActionOverwrite},
		{"newer service without binary", with(Inventory{ServicePresent: true, ServiceExe: exe}, "v1.0.13"), false, ActionOverwrite},
		{"newer binary without service", with(Inventory{ExePresent: true}, "v1.0.13"), false, ActionOverwrite},
		{"newer under another name", with(Inventory{ServicePresent: true, ServiceExe: `C:\i-Tracker\old.exe`, ExePresent: true}, "v1.0.13"), false, ActionOverwrite},
	}
	for _, c := range cases {
		if got := Decide(c.inv, exe, payload, c.allow); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestServiceExeOf(t *testing.T) {
	for in, want := range map[string]string{
		`"C:\Program Files\i-Tracker\i-tracker.exe" service-run`: `C:\Program Files\i-Tracker\i-tracker.exe`,
		`C:\i-Tracker\i-tracker.exe service-run`:                 `C:\i-Tracker\i-tracker.exe`,
		`C:\Program Files\i-Tracker\i-tracker.exe service-run`:   `C:\Program Files\i-Tracker\i-tracker.exe`,
		`"C:\broken`: `C:\broken`,
	} {
		if got := ServiceExeOf(in); got != want {
			t.Errorf("ServiceExeOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestImageNamed(t *testing.T) {
	for image, want := range map[string]bool{
		"i-tracker.exe": true, "I-TRACKER.EXE": true, "i-tracker.exe.old-20261111": true,
		"i-tracker-setup.exe": false, "i-tracker.exe2": false, "other.exe": false,
	} {
		if got := imageNamed(image, ExeName); got != want {
			t.Errorf("imageNamed(%q) = %v", image, got)
		}
	}
}

func TestDashboardURL(t *testing.T) {
	if DefaultListen != config.DefaultListen {
		t.Fatalf("DefaultListen %q, the configuration says %q", DefaultListen, config.DefaultListen)
	}
	for listen, want := range map[string]string{
		"127.0.0.1:8000":   "http://127.0.0.1:8000/",
		"0.0.0.0:8000":     "http://127.0.0.1:8000/",
		":9090":            "http://127.0.0.1:9090/",
		"[::]:8000":        "http://127.0.0.1:8000/",
		"localhost:8000":   "http://127.0.0.1:8000/",
		"10.1.2.3:8443":    "http://10.1.2.3:8443/",
		"dash.example:80":  "http://dash.example:80/",
		"no port":          "http://127.0.0.1:8000/",
		"[fe80::1]:8000":   "http://[fe80::1]:8000/",
		"192.168.0.5:8000": "http://192.168.0.5:8000/",
	} {
		if got := DashboardURL(listen); got != want {
			t.Errorf("DashboardURL(%q) = %q, want %q", listen, got, want)
		}
	}
	for yaml, want := range map[string]string{
		"":                                   DefaultListen,
		"web:\n  listen: \"0.0.0.0:9000\"\n": "0.0.0.0:9000",
		"iperf:\n  path: x\nweb:\n  tls_cert: a\n": DefaultListen,
		"not: [yaml": DefaultListen,
	} {
		if got := ListenOf([]byte(yaml)); got != want {
			t.Errorf("ListenOf(%q) = %q, want %q", yaml, got, want)
		}
	}
}

func TestLoopbackURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://10.1.2.3:8443/":  "http://127.0.0.1:8443/",
		"http://127.0.0.1:8000/": "http://127.0.0.1:8000/",
		"garbage":                "http://127.0.0.1:8000/",
	} {
		if got := LoopbackURL(in); got != want {
			t.Errorf("LoopbackURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWhatTheUninstallTakes(t *testing.T) {
	const def = `C:\Program Files\i-Tracker`
	for dir, whole := range map[string]bool{
		def: true, `c:\program files\i-tracker\`: true, `C:\i-Tracker`: true, `D:\Apps\i-Tracker-Prod`: true,
		`C:\Tools`: false, `D:\vmware\reporting`: false,
	} {
		if got := WholeFolder(dir, def); got != whole {
			t.Errorf("WholeFolder(%q) = %v", dir, got)
		}
	}
	for name, owned := range map[string]bool{
		"i-tracker.exe": true, "i-tracker.exe.bak": true, "i-tracker.exe.update.json": true, "i-tracker.log": true,
		"i-tracker-tls.key": true, "i-tracker-setup.exe": true, ".i-tracker-update-123": true, "config.yaml": true,
		"initial-admin-password.txt": true, "LICENSE": true, "other.exe": false, "notes.txt": false, "settings.yaml": false,
		"data": false, "geoip": false,
		"iperf3.exe": true, "cygwin1.dll": true, "iperf3-licenses.txt": true, "iperf3.exe.old-20261130": true,
		"cygwin1.dll.old-20261130": true, "cygwin2.dll": false,
	} {
		if got := Owned(name); got != owned {
			t.Errorf("Owned(%q) = %v", name, got)
		}
	}
	for name, owned := range map[string]bool{"data": true, "GeoIP": true, "logs": false, "backup": false} {
		if got := OwnedDir(name); got != owned {
			t.Errorf("OwnedDir(%q) = %v", name, got)
		}
	}
	for name, owned := range map[string]bool{"i-tracker.exe": true} {
		if got := Owned(name); got != owned {
			t.Errorf("Owned(%q) = %v", name, got)
		}
	}
}

func ms(items ...string) []uint16 {
	var out []uint16
	for _, s := range items {
		out = append(append(out, utf16FromString(s)...), 0)
	}
	return append(out, 0)
}

func TestWithoutDirKeepsForeignEntries(t *testing.T) {
	const dir = `C:\Program Files\i-Tracker`
	raw := ms(
		`\??\C:\Program Files\i-Tracker\i-tracker-setup.exe.old-1`, ``,
		`\??\C:\Windows\Temp\other.tmp`, ``,
		`*1\??\C:\Program Files\i-Tracker`, ``,
		`\??\C:\Program Files\i-TrackerOther\a.dll`, `!\??\C:\Program Files\i-TrackerOther\b.dll`,
		`\??\c:\program files\i-tracker\config.yaml`, ``,
	)
	pairs := parsePending(splitMultiSZ(raw))
	if len(pairs) != 5 {
		t.Fatalf("pairs %q", pairs)
	}
	kept, dropped := withoutDir(pairs, dir)
	if dropped != 3 {
		t.Fatalf("dropped %d, kept %q", dropped, kept)
	}
	want := ms(`\??\C:\Windows\Temp\other.tmp`, ``, `\??\C:\Program Files\i-TrackerOther\a.dll`, `!\??\C:\Program Files\i-TrackerOther\b.dll`)
	if got := joinMultiSZ(kept); !slices.Equal(got, want) {
		t.Fatalf("written back %q\nwant %q", utf16ToString(got), utf16ToString(want))
	}
}

func TestPendingRoundTrip(t *testing.T) {
	for _, raw := range [][]uint16{
		ms(`\??\C:\a`, ``),
		ms(`\??\C:\a`, ``, `\??\C:\b`, `!\??\C:\c`),
	} {
		if got := joinMultiSZ(parsePending(splitMultiSZ(raw))); !slices.Equal(got, raw) {
			t.Errorf("round trip changed %q into %q", utf16ToString(raw), utf16ToString(got))
		}
	}
	raw := ms(`\??\C:\a`, ``, `\??\C:\b`, ``)
	if got := parsePending(splitMultiSZ(raw[:len(raw)-1])); len(got) != 2 || got[1].from != `\??\C:\b` {
		t.Errorf("without the final NUL: %q", got)
	}
}

func TestCleanerScriptQuotes(t *testing.T) {
	s := cleanerScript(42, `C:\It's\i-tracker-setup.exe.old-1`, `C:\It's`)
	if want := `'C:\It''s\i-tracker-setup.exe.old-1'`; !strings.Contains(s, want) || !strings.Contains(s, "Wait-Process -Id 42") {
		t.Fatalf("script %s", s)
	}
}
