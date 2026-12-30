//go:build !windows

package gameexe

// Running is implemented on Windows only. Elsewhere it always reports false.
func (p Program) Running() (bool, error) { return false, nil }
