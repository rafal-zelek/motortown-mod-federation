package commands

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/termtext"
)

func replacedMods(packages []install.Package) map[string][]string {
	result := make(map[string][]string)
	for _, pkg := range packages {
		if names := pkg.Archive.Manifest.Replaces; len(names) > 0 {
			result[pkg.Archive.Manifest.ID] = names
		}
	}
	return result
}

// rejectLegacyMods fails while UE4SS would load a standalone mod that a package
// replaces, because that mod would run twice. It only reads: the legacy
// directories and mods.txt belong to the operator. A disabled leftover is
// reported and allowed.
func (s Service) rejectLegacyMods(root string, replaces map[string][]string) error {
	if len(replaces) == 0 {
		return nil
	}
	folders, lists, err := modSources(root)
	if err != nil {
		return err
	}
	var offenders, paths []string
	for _, folder := range folders {
		modsDir, err := ownership.SafePath(root, folder)
		if err != nil {
			return err
		}
		entries, err := os.ReadDir(modsDir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, id := range slices.Sorted(maps.Keys(replaces)) {
			// The lock and the ownership index are local files, so check their
			// names again.
			if err := manifest.ValidateReplaces(replaces[id]); err != nil {
				return fmt.Errorf("%s: replaces%w", termtext.Line(id), err)
			}
			for _, name := range replaces[id] {
				// Names are only compared; the paths use what the directory lists.
				for _, entry := range entries {
					if !strings.EqualFold(entry.Name(), name) {
						continue
					}
					// UE4SS follows a symlinked mod directory, so Stat does too.
					dir := filepath.Join(modsDir, entry.Name())
					info, err := os.Stat(dir)
					if os.IsNotExist(err) || err == nil && !info.IsDir() {
						continue
					}
					if err != nil {
						return err
					}
					var reasons []string
					for _, list := range lists {
						for _, line := range modsTxtLines(list.data, name) {
							reasons = append(reasons, fmt.Sprintf("%s line %d (%s : 1)", list.name, line, name))
						}
					}
					files, err := os.ReadDir(dir)
					if err != nil {
						return err
					}
					for _, file := range files {
						if strings.EqualFold(file.Name(), "enabled.txt") {
							reasons = append(reasons, folder+"/"+entry.Name()+"/"+file.Name())
						}
					}
					if len(reasons) == 0 {
						s.printf("Notice: %s/%s, replaced by %s, is still present but disabled\n", folder, entry.Name(), id)
						continue
					}
					paths = append(paths, folder+"/"+entry.Name())
					offenders = append(offenders, termtext.Line(fmt.Sprintf("  %s replaces %s, enabled by %s", id, entry.Name(), strings.Join(reasons, " and "))))
				}
			}
		}
	}
	if len(offenders) == 0 {
		return nil
	}
	return &ConflictError{paths, "UE4SS would load legacy standalone mods next to the packages that replace them, so they would run twice:\n" +
		strings.Join(offenders, "\n") +
		"\nStop the server. For each mod listed, remove its directory, or set \"<name> : 0\" in mods.txt and delete its enabled.txt. To run one next to the package on purpose, add keep_replaced = [\"<name>\"] to that package's dependency table in the profile and run install. Then run the command again. mtpm does not change these files."}
}
