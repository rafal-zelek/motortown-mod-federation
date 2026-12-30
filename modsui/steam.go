package modsui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe"
)

var libraryPath = regexp.MustCompile(`"path"\s+"([^"]+)"`)

// steamGames lists where the game would be in each library of libraryfolders.vdf.
func steamGames(root string, vdf []byte) []string {
	paths := []string{root}
	for _, m := range libraryPath.FindAllSubmatch(vdf, -1) {
		path := strings.ReplaceAll(string(m[1]), `\\`, `\`)
		if !strings.EqualFold(filepath.Clean(path), filepath.Clean(root)) {
			paths = append(paths, path)
		}
	}
	var dirs []string
	for _, path := range paths {
		if filepath.IsAbs(path) && !strings.HasPrefix(path, `\\`) {
			dirs = append(dirs, filepath.Join(path, "steamapps", "common", "Motor Town"))
		}
	}
	return dirs
}

// FindGame returns the only one of the folders that holds the game. Its errors
// are written for the player.
func FindGame(folders []string) (string, error) {
	found := ""
	for _, dir := range folders {
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(gameexe.Client))); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("Motor Town is installed twice, in %s and %s. Uninstall one copy in Steam.", found, dir)
		}
		found = dir
	}
	if found == "" {
		return "", errors.New("Motor Town was not found on this computer.")
	}
	return found, nil
}
