//go:build !windows

package autostart

// IsEnabled is a no-op stub on non-Windows platforms.
func IsEnabled() bool {
	return false
}

// SetEnabled is a no-op stub on non-Windows platforms.
func SetEnabled(_ bool) error {
	return nil
}
