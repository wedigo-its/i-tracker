// version.go
// Versions of the setup and of an installed i-tracker.exe, read without running it
// Version: 2026.11.30

package winsetup

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Ver is a version as built ("v1.0.12.61+88512ed"), ordered by its numbers like
// the self-updater orders them: part by part, and one part more counts as newer
// ("v1.0.9.48" > "v1.0.9"). The commit and "-dirty" do not order. The zero
// value is unknown and older than every known version.
type Ver struct {
	parts []int
	raw   string
}

// ParseVer reads a version as built; "dev" and other text give false.
func ParseVer(s string) (Ver, bool) {
	s = strings.TrimSpace(s)
	core := strings.TrimPrefix(s, "v")
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	if core == "" {
		return Ver{}, false
	}
	var parts []int
	for _, p := range strings.Split(core, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || strings.TrimLeft(p, "0123456789") != "" {
			return Ver{}, false
		}
		parts = append(parts, n)
	}
	if len(parts) < 2 || len(parts) > 4 {
		return Ver{}, false
	}
	return Ver{parts: parts, raw: s}, true
}

// Known says the version could be read.
func (v Ver) Known() bool { return len(v.parts) > 0 }

// Compare returns -1, 0 or 1.
func (v Ver) Compare(o Ver) int {
	if c := slices.Compare(v.parts, o.parts); c != 0 {
		return c
	}
	return 0
}

// String is the version as built, "unknown" for the zero value.
func (v Ver) String() string {
	if !v.Known() {
		return "unknown"
	}
	return v.raw
}

// FileVersion is the four-part form of a Windows version resource ("1.0.12.61").
func (v Ver) FileVersion() string {
	p := append(slices.Clone(v.parts), 0, 0, 0, 0)[:4]
	return fmt.Sprintf("%d.%d.%d.%d", p[0], p[1], p[2], p[3])
}

// builtVersion is the form build.cmd stamps: tag, build number, commit, maybe -dirty.
var builtVersion = regexp.MustCompile(`v\d{1,5}\.\d{1,5}\.\d{1,5}\.\d{1,7}\+([0-9a-f]{7,40})(-dirty)?`)

// VersionIn finds the version stamped into a i-tracker.exe without running
// it. i-tracker.exe carries no version resource, and -ldflags -X leaves the
// string in the data of the binary, next to other strings and without a mark.
// Of the strings that look like a version, the one whose commit starts the
// commit the Go build info names (vcs.revision) is the stamp: an example
// version in a help text or in the dashboard's scripts names another commit.
// A run of hex digits right after the commit can belong to the next string, so
// the commit is cut to what it has in common with the revision. Builds older
// than the build numbers (v1.0.9 and before) give "": unknown, which counts as
// older than everything.
func VersionIn(data []byte, revision string) string {
	revision = strings.ToLower(revision)
	if len(revision) < 7 {
		return ""
	}
	for _, m := range builtVersion.FindAllSubmatchIndex(data, -1) {
		commit := string(data[m[2]:m[3]])
		n := 0
		for n < len(commit) && n < len(revision) && commit[n] == revision[n] {
			n++
		}
		if n < 7 {
			continue
		}
		v := string(data[m[0]:m[2]]) + commit[:n]
		if n == len(commit) && m[4] >= 0 {
			v += "-dirty"
		}
		return v
	}
	return ""
}
