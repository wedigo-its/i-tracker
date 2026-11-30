// pending.go
// Deletions waiting for the next reboot: an uninstall marks the running binary that way, and
// such an entry deletes by path, whatever lies there then. So entries below the program folder
// are taken out before new files go in. Parsing the REG_MULTI_SZ of the Session Manager is kept
// here, free of the registry, because getting the pairs wrong would damage other programs' entries.
// Taken from GoDesk (internal/winsetup, open point 447 there).
// Version: 2026.11.30

package winsetup

import "strings"

// pendingPair is one entry of PendingFileRenameOperations: an empty To deletes.
type pendingPair struct{ from, to string }

// parsePending reads the pairs from the value as a list of strings, empty ones included.
func parsePending(items []string) []pendingPair {
	var out []pendingPair
	for i := 0; i+1 < len(items); i += 2 {
		out = append(out, pendingPair{items[i], items[i+1]})
	}
	return out
}

// splitMultiSZ splits the raw value at its NULs and keeps empty strings, which are the
// ones saying "delete". The value ends with the NUL of the last string and may carry one
// more that ends the list.
func splitMultiSZ(raw []uint16) []string {
	var items []string
	start := 0
	for i, c := range raw {
		if c == 0 {
			items = append(items, utf16ToString(raw[start:i]))
			start = i + 1
		}
	}
	if start < len(raw) {
		items = append(items, utf16ToString(raw[start:]))
	}
	if len(items)%2 == 1 && items[len(items)-1] == "" {
		items = items[:len(items)-1] // the NUL ending the list
	}
	return items
}

// joinMultiSZ is the way back: every string with its NUL, and one more ending the list.
func joinMultiSZ(pairs []pendingPair) []uint16 {
	var out []uint16
	for _, p := range pairs {
		out = append(append(out, utf16FromString(p.from)...), 0)
		out = append(append(out, utf16FromString(p.to)...), 0)
	}
	return append(out, 0)
}

// pendingPath is the plain path of a source entry. Before it stands the NT form \??\, and
// on current Windows (seen on Server 2025) a mark like *1 before that, which the
// documentation does not mention.
func pendingPath(from string) string {
	if rest, ok := strings.CutPrefix(from, "*"); ok {
		from = strings.TrimLeft(rest, "0123456789")
	}
	return strings.TrimPrefix(from, `\??\`)
}

// withoutDir drops the entries whose source is dir or lies below it.
func withoutDir(pairs []pendingPair, dir string) (kept []pendingPair, dropped int) {
	want := strings.ToLower(strings.TrimRight(dir, `\`))
	for _, p := range pairs {
		from := strings.ToLower(pendingPath(p.from))
		if from == want || strings.HasPrefix(from, want+`\`) {
			dropped++
			continue
		}
		kept = append(kept, p)
	}
	return kept, dropped
}
