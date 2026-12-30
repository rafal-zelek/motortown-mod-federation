package modsui

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// SteamFolders lists where the game would be in each local Steam library, also
// where it is not installed. It is implemented on Windows only.
func SteamFolders() []string {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer key.Close()
	root, _, err := key.GetStringValue("SteamPath")
	if err != nil {
		return nil
	}
	// Without the list, only the main library is searched.
	vdf, _ := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"))
	return steamGames(root, vdf)
}
