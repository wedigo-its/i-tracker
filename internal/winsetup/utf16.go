// utf16.go
// UTF-16 for pending.go from the standard library, so it builds and tests everywhere
// Version: 2026.11.30

package winsetup

import "unicode/utf16"

func utf16ToString(s []uint16) string { return string(utf16.Decode(s)) }

func utf16FromString(s string) []uint16 { return utf16.Encode([]rune(s)) }
