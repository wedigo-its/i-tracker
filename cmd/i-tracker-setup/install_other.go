//go:build !windows

// install_other.go
// The setup exists on Windows only; Linux installs with "i-tracker service install"

package main

import (
	"fmt"
	"io"
)

func install(_ content, _ options, stderr io.Writer) int {
	fmt.Fprintf(stderr, "%s: only on Windows\n", name)
	return 1
}

func runUninstall(_ options, stderr io.Writer) int {
	fmt.Fprintf(stderr, "%s: only on Windows\n", name)
	return 1
}
