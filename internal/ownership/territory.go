package ownership

import (
	"fmt"
	"regexp"
	"strings"
)

// TerritoryError means that a package wants to write something that is not its
// own.
type TerritoryError struct {
	Package, Path, Owner string
}

func (e *TerritoryError) Error() string {
	return fmt.Sprintf("%s may not write %q: it belongs to %s", e.Package, e.Path, e.Owner)
}

const loaderRoot = "motortown/binaries/win64/"

// reserved are the folded paths, with everything below them, that only the
// installer writes.
var reserved = []struct{ path, owner string }{
	{"mtmod/control", "the runtime"},
	{"mtmod/runtime-index.json", "the runtime"},
	{DataRoot, "the mods' saved data"},
	{loaderRoot + "ue4ss/mods/mtmodhost", "the Lua host"},
	{loaderRoot + "ue4ss/ue4ss.dll", "UE4SS"},
	{loaderRoot + "version.dll", "UE4SS"},
	{loaderRoot + "dwmapi.dll", "UE4SS"},
}

var nativeCopy = regexp.MustCompile(`(?i)\.mtmod-[0-9]+\.dll$`)

// NativeCopy reports whether a file has the name of a copy that the Lua host makes of a
// mod's DLL for hot reload, in the folder of the DLL: runtime/lua/native-reload.lua. The
// host writes a copy before it loads one, so a file that lies there is never run. No
// package may bring such a name, and the checks for unowned files ignore it.
func NativeCopy(path string) bool { return nativeCopy.MatchString(path) }

// Territory refuses a path that the package id may not claim: the installer's
// files, those of the shared runtime, and the folder and settings of another
// mod. The index finds conflicts only between installed packages, so it cannot
// protect what is installed later or is no package at all.
func Territory(id, path, kind string) error {
	if err := ValidatePath(path); err != nil {
		return err
	}
	if NativeCopy(path) {
		return &TerritoryError{id, path, "the Lua host"}
	}
	folded := Fold(path)
	// A shared file is edited in place, everything else replaces what is there.
	inside := func(root string) bool {
		return folded == root || strings.HasPrefix(folded, root+"/") || !Shared(kind) && strings.HasPrefix(root, folded+"/")
	}
	for _, item := range reserved {
		if inside(item.path) {
			return &TerritoryError{id, path, item.owner}
		}
	}
	for _, folder := range []string{"mtmod/mods", "mtmod/config"} {
		if !inside(folder) {
			continue
		}
		rest, _ := strings.CutPrefix(folded, folder+"/")
		first, _, below := strings.Cut(rest, "/")
		own := first == Fold(id) || folder == "mtmod/config" && !below && first == Fold(id)+".json"
		if folded == folder || !strings.HasPrefix(folded, folder+"/") || !own {
			return &TerritoryError{id, path, "another mod"}
		}
	}
	return nil
}
