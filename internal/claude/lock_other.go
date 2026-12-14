//go:build !linux

package claude

// lockFile is a no-op on platforms without the Linux flock build.
func lockFile(path string) (func(), error) {
	return func() {}, nil
}
