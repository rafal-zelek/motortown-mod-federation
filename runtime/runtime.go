// Package runtime embeds the shared UE4SS host. The UE4SS binaries are acquired
// separately from the pinned official release by the installer.
package runtime

import (
	"embed"
	"regexp"
	"strconv"
)

//go:embed lua/*.lua entrypoints/*.lua
var files embed.FS

// ServerProxy is the version.dll that starts UE4SS in the dedicated server.
//
//go:embed proxy/version.dll
var ServerProxy []byte

// Version and Protocol are the runtime contract declared by the Lua host.
var (
	Version  = hostConstant(`VERSION = "([0-9.]+)"`)
	Protocol = protocolNumber(hostConstant(`PROTOCOL = ([0-9]+)`))
)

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
	result := map[string][]byte{}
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
