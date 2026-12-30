package commands

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

// The directory UE4SS resolves the relative paths of its settings against.
const ue4ssDir = "MotorTown/Binaries/Win64/ue4ss"

// readSmallFile reads a small file below the game root, if present.
func readSmallFile(root, name string) ([]byte, bool, error) {
	filename, err := ownership.SafePath(root, name)
	if err != nil {
		return nil, false, err
	}
	info, err := os.Stat(filename)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, false, fmt.Errorf("%s must be a regular file no larger than 1 MiB", filepath.ToSlash(filename))
	}
	data, err := os.ReadFile(filename)
	return data, true, err
}

// modsTxt is one list UE4SS starts mods from.
type modsTxt struct {
	name string
	data []byte
}

// modSources returns the directories UE4SS loads mods from and the mods.txt
// files it reads, as the [Overrides] section of its settings names them. All
// paths are relative to the game root. The default Mods directory is always
// included.
func modSources(root string) (folders []string, lists []modsTxt, err error) {
	settings, _, err := readSmallFile(root, runtimePrefix+"UE4SS-settings.ini")
	if err != nil {
		return nil, nil, err
	}
	var added, removed []string
	controlling, section := "", ""
	for _, line := range strings.Split(strings.TrimPrefix(string(settings), "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section, _, _ = strings.Cut(line[1:], "]")
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		value, _, _ = strings.Cut(value, ";")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || value == "" || strings.HasPrefix(key, ";") || !strings.EqualFold(strings.TrimSpace(section), "Overrides") {
			continue
		}
		// A relative ModsFolderPath is resolved against the process working
		// directory, which is not known: check both likely ones.
		bases := []string{ue4ssDir}
		switch {
		case strings.EqualFold(key, "ModsFolderPath"):
			bases = append(bases, path.Dir(ue4ssDir))
		case strings.EqualFold(key, "+ModsFolderPaths"), strings.EqualFold(key, "-ModsFolderPaths"), strings.EqualFold(key, "ControllingModsTxt"):
		default:
			continue
		}
		for _, base := range bases {
			resolved, err := settingsPath(root, base, value)
			if err != nil {
				return nil, nil, fmt.Errorf("%sUE4SS-settings.ini sets %s = %s, which cannot be checked for standalone mods: %w; use a relative path inside the game root or remove the setting", runtimePrefix, key, value, err)
			}
			switch {
			case strings.HasPrefix(key, "-"):
				removed = append(removed, resolved)
			case strings.EqualFold(key, "ControllingModsTxt"):
				controlling = resolved
			default:
				added = append(added, resolved)
			}
		}
	}
	folders = []string{ue4ssDir + "/Mods"}
	for _, folder := range added {
		if !containsName(folders, folder) && !containsName(removed, folder) {
			folders = append(folders, folder)
		}
	}
	// UE4SS reads only a controlling list when one is set.
	names := []string{controlling}
	if controlling == "" {
		names = names[:0]
		for _, folder := range folders {
			names = append(names, folder+"/mods.txt")
		}
	}
	for _, name := range names {
		data, exists, err := readSmallFile(root, name)
		if err != nil {
			return nil, nil, err
		}
		if exists {
			lists = append(lists, modsTxt{name, data})
		}
	}
	return slices.Clip(folders), lists, nil
}

// settingsPath resolves a path from the settings to one relative to the game
// root. An absolute path is a Windows or Wine path, which cannot be mapped.
func settingsPath(root, base, value string) (string, error) {
	value = strings.ReplaceAll(value, `\`, "/")
	if strings.HasPrefix(value, "/") || strings.Contains(value, ":") {
		return "", errors.New("it is an absolute path")
	}
	resolved := path.Join(base, value)
	if resolved == "." || resolved == ".." || strings.HasPrefix(resolved, "../") {
		return "", errors.New("it leads outside the game root")
	}
	if _, err := ownership.SafePath(root, resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

// rejectDebugMods refuses an install while UE4SS would start one of debugMods,
// through mods.txt or an enabled.txt marker.
func rejectDebugMods(root string) error {
	folders, lists, err := modSources(root)
	if err != nil {
		return err
	}
	for _, mod := range debugMods {
		for _, list := range lists {
			if len(modsTxtLines(list.data, mod)) > 0 {
				return &ConflictError{[]string{list.name}, fmt.Sprintf("the shared runtime refuses the UE4SS built-in mod %s enabled in %s; set it to %s : 0", mod, list.name, mod)}
			}
		}
		for _, folder := range folders {
			marker := folder + "/" + mod + "/enabled.txt"
			if _, exists, err := readSmallFile(root, marker); err != nil {
				return err
			} else if exists {
				return &ConflictError{[]string{marker}, fmt.Sprintf("the shared runtime refuses the UE4SS built-in mod %s; remove %s", mod, marker)}
			}
		}
	}
	return nil
}
