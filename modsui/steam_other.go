//go:build !windows

package modsui

// SteamFolders lists where the game would be in each local Steam library, also
// where it is not installed. It is implemented on Windows only.
func SteamFolders() []string { return nil }
