//go:build !linux && !darwin && !freebsd && !dragonfly

package config

// lockUserConfigFile is a no-op where flock is unavailable: writes still
// serialize in-process on saveUserConfigValueMu.
func lockUserConfigFile(path string) (func(), error) {
	return func() {}, nil
}
