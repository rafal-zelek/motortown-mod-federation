//go:build !linux && !darwin

package install

import "errors"

const hasDirectoryExchange = false

// Without directory exchange, move the current tree out of the way first.
// The journal retains a separate backup and restores it if either move fails.
func exchangeDirs(source, target string) error {
	displaced := source + "-displaced"
	if err := renamePath(target, displaced); err != nil {
		return err
	}
	if err := renamePath(source, target); err != nil {
		return errors.Join(err, renamePath(displaced, target))
	}
	return nil
}
