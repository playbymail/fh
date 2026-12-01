//go:build !unix

package store

// writable cannot check permissions here; creating the file reports a
// directory that is not writable.
func writable(dir string) error {
	return nil
}
