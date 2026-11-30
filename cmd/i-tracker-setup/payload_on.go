//go:build itracker_payload

// payload_on.go
// The embedded payload of a real setup; cmd/i-tracker-setup-build puts it there

package main

// Behind a build tag, because go:embed fails without the files and they only
// exist during that build.

import (
	"embed"
	"io/fs"
)

//go:embed payload
var embedded embed.FS

var payloadFS fs.FS = embedded
