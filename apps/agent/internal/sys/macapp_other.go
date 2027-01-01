//go:build !darwin

package sys

import "os"

// Portable staging for installer fixtures on non-Mac build hosts.
func swapBundle(a, b string) error {
	if err := os.Rename(b, a+".old"); err != nil {
		return err
	}
	if err := os.Rename(a, b); err != nil {
		_ = os.Rename(a+".old", b)
		return err
	}
	return os.Rename(a+".old", a)
}
