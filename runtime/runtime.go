// Package runtime embeds the shared UE4SS host. The UE4SS binaries are acquired
// separately from the pinned official release by the installer.
package runtime

import (
	"embed"
	"fmt"
)

const Version = "1.0.0"
const Protocol = 1

//go:embed lua/*.lua profiles/*/*.lua
var files embed.FS

// Files returns host-owned files relative to the UE4SS directory. Settings and
// mods.txt are deliberately excluded: installers must merge their owned values.
func Files(profile string) (map[string][]byte, error) {
	if profile != "prod" && profile != "dev" {
		return nil, fmt.Errorf("unknown runtime profile %q", profile)
	}
	result := map[string][]byte{}
	entries, err := files.ReadDir("lua")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if profile == "prod" && (entry.Name() == "dev.lua" || entry.Name() == "native-dev.lua") {
			continue
		}
		data, err := files.ReadFile("lua/" + entry.Name())
		if err != nil {
			return nil, err
		}
		result["Mods/MTModHost/Scripts/"+entry.Name()] = data
	}
	main, err := files.ReadFile("profiles/" + profile + "/main.lua")
	if err != nil {
		return nil, err
	}
	result["Mods/MTModHost/Scripts/main.lua"] = main
	return result, nil
}
