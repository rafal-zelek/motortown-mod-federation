// Package runtime embeds the shared UE4SS host. The UE4SS binaries are acquired
// separately from the pinned official release by the installer.
package runtime

import (
	"embed"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

//go:embed lua/*.lua entrypoints/*.lua
var files embed.FS

// ServerProxy is the version.dll that starts UE4SS in the dedicated server.
//
//go:embed proxy/version.dll
var ServerProxy []byte

// nativeBridge connects the DLLs of mods with UE4SS's Lua.
//
//go:embed native/mtmod.dll
var nativeBridge []byte

// Version and Protocol are the runtime contract declared by the Lua host.
var (
	Version  = hostConstant(`VERSION = "([0-9.]+)"`)
	Protocol = protocolNumber(hostConstant(`PROTOCOL = ([0-9]+)`))
)

// Requirement is the mod_loader range of a mod written for this host.
func Requirement() string {
	major, _, _ := strings.Cut(Version, ".")
	return major + ".x"
}

// MissingRequirement tells an author or operator about a mod without a
// mod_loader range, which the host never starts.
func MissingRequirement() string {
	return fmt.Sprintf("declares no mod_loader, so it would be installed but never started; add mod_loader = %q under [compatibility] in the recipe (engine.mod_loader in a hand-written manifest)", Requirement())
}

func hostConstant(declaration string) string {
	source, err := files.ReadFile("lua/host.lua")
	if err != nil {
		panic(err)
	}
	match := regexp.MustCompile(`(?m)^Host\.` + declaration + `\r?$`).FindSubmatch(source)
	if match == nil {
		panic("lua/host.lua lacks the runtime constant " + declaration)
	}
	return string(match[1])
}

func protocolNumber(value string) int {
	number, err := strconv.Atoi(value)
	if err != nil {
		panic(err)
	}
	return number
}

// Files returns host-owned files relative to the UE4SS directory. Without
// hotReload the reload modules are left out and startup never polls for requests.
// Settings and mods.txt are deliberately excluded: installers must merge their
// owned values.
func Files(hotReload bool) (map[string][]byte, error) {
	result := map[string][]byte{"Mods/MTModHost/Scripts/mtmod.dll": nativeBridge}
	entries, err := files.ReadDir("lua")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		// dev.lua is the reload poller; mtmod reload looks for it by this name.
		if !hotReload && (entry.Name() == "dev.lua" || entry.Name() == "native-reload.lua") {
			continue
		}
		data, err := files.ReadFile("lua/" + entry.Name())
		if err != nil {
			return nil, err
		}
		result["Mods/MTModHost/Scripts/"+entry.Name()] = data
	}
	entrypoint := "entrypoints/static.lua"
	if hotReload {
		entrypoint = "entrypoints/hot-reload.lua"
	}
	main, err := files.ReadFile(entrypoint)
	if err != nil {
		return nil, err
	}
	result["Mods/MTModHost/Scripts/main.lua"] = main
	return result, nil
}
