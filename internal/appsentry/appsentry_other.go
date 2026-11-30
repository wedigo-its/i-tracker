//go:build !windows

// appsentry_other.go
// No list of installed apps outside Windows: every function does nothing

package appsentry

// Write does nothing outside Windows.
func Write(Entry) error { return nil }

// Remove does nothing outside Windows.
func Remove() error { return nil }

// InstallLocation is always empty outside Windows.
func InstallLocation() string { return "" }

// SyncVersion does nothing outside Windows.
func SyncVersion(string) error { return nil }
