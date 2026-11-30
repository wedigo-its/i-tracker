//go:build !itracker_payload

// payload_off.go
// A build without payload, for go build ./... and --demo

package main

import "io/fs"

var payloadFS fs.FS
