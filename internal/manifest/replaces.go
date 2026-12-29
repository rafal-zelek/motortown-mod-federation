package manifest

import (
	"fmt"
	"regexp"
	"strings"
)

const maxReplaces = 16

// A directory name UE4SS can list in mods.txt: it ignores spaces and treats ';'
// as a comment. Keep in step with schemas/mod.toml.schema.json.
var ue4ssModName = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9._-]{0,62}[A-Za-z0-9_-])?$`)

// The Federation host and the mods shipped in the pinned UE4SS archive.
var reservedUE4SSMods = []string{
	"MTModHost", "BPML_GenericFunctions", "BPModLoaderMod", "CheatManagerEnablerMod", "ConsoleCommandsMod",
	"ConsoleEnablerMod", "Keybinds", "LineTraceMod", "SplitScreenMod", "shared",
}

// ValidateReplaces checks the standalone UE4SS mod directories a package
// replaces. Names compare without case, as Wine resolves them.
func ValidateReplaces(names []string) error {
	if len(names) > maxReplaces {
		return fmt.Errorf(": at most %d entries", maxReplaces)
	}
	for i, name := range names {
		// ValidateRelativePath also rejects names Windows reserves, such as CON.
		if !ue4ssModName.MatchString(name) || ValidateRelativePath(name) != nil {
			return fmt.Errorf("[%d]: %q is not a UE4SS mod directory name (letters, digits, '_', '-' and inner '.', at most 64)", i, name)
		}
		for _, reserved := range reservedUE4SSMods {
			if strings.EqualFold(name, reserved) {
				return fmt.Errorf("[%d]: %q is part of UE4SS or the Federation runtime", i, name)
			}
		}
		for _, previous := range names[:i] {
			if strings.EqualFold(name, previous) {
				return fmt.Errorf("[%d]: duplicate entry %q", i, name)
			}
		}
	}
	return nil
}
