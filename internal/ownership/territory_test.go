package ownership

import "testing"

func TestTerritory(t *testing.T) {
	const id = "evil.skin"
	for _, test := range []struct {
		path, kind string
		ok         bool
	}{
		{"mtmod/mods/evil.skin", Directory, true},
		{"mtmod/mods/evil.skin/Scripts/main.lua", File, true},
		{"mtmod/config/evil.skin.json", File, true},
		{"mtmod/config/evil.skin/colours.json", File, true},
		{"mtmod/packages/evil.skin", Directory, true},
		{"mtmod/database/cars.json", JSONKeys, true},
		{"MotorTown/Binaries/Win64/ue4ss/Mods/EvilSkin", Directory, true},
		{"MotorTown/Binaries/Win64/ue4ss/Mods/mods.txt", OwnedLines, true},
		{"MotorTown/Binaries/Win64/ue4ss/UE4SS-settings.ini", INIKeys, true},
		{"MotorTown/Content/Paks/skin.pak", File, true},

		{"mtmod/mods/rafal.companion/Scripts/main.lua", File, false},
		{"MTMod/Mods/Rafal.Companion/Scripts/main.lua", File, false},
		{"mtmod/mods/rafal.companion", Directory, false},
		{"mtmod/mods/evil.skin/native/a.mtmod-1.dll", File, false},
		{"mtmod/config/rafal.companion.json", JSONKeys, false},
		{"mtmod/config/rafal.companion/x", File, false},
		{"mtmod/config/evil.skin.json.bak", File, false},
		{"mtmod/data/evil.skin/save", File, false},
		{"mtmod/data/rafal.companion/save", OwnedLines, false},
		{"mtmod/control/request", File, false},
		{"mtmod/runtime-index.json", JSONKeys, false},
		{"mtmod", Directory, false},
		{"mtmod/mods", Directory, false},
		{"mtmod/config", Directory, false},
		{"MotorTown/Binaries/Win64/ue4ss/Mods/MTModHost/Scripts/main.lua", File, false},
		{"motortown/binaries/win64/UE4SS/mods/mtmodhost", Directory, false},
		{"MotorTown/Binaries/Win64/ue4ss/UE4SS.dll", File, false},
		{"MotorTown/Binaries/Win64/dwmapi.dll", File, false},
		{"MotorTown/Binaries/Win64/ue4ss", Directory, false},
		{"MotorTown", Directory, false},
		{".mtpm/ownership.json", JSONKeys, false},
		{"MTPM~1/x", File, false},
		{"mtmod/mods/RAFAL~1.COM/Scripts/main.lua", File, false},
		{"mods/a~12b", File, false},
		{"mods/a.", File, false},
		{"mods/a /b", File, false},
		{"mods/nul.txt", File, false},
	} {
		err := Territory(id, test.path, test.kind)
		if (err == nil) != test.ok {
			t.Errorf("%s (%s): %v", test.path, test.kind, err)
		}
	}
	for _, path := range []string{"backup~", "a~b", "~/x"} {
		if err := ValidatePath(path); err != nil {
			t.Error(err)
		}
	}
}
