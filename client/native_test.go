package client

import (
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// The page says "scripts only" from this, so no name may hide a program.
func TestNativeCodeIsFound(t *testing.T) {
	file := func(source, target string) []manifest.ManagedPath {
		return []manifest.ManagedPath{{Source: "payload/" + source, Target: target, Strategy: "file"}}
	}
	for name, test := range map[string]struct {
		files map[string]string
		paths []manifest.ManagedPath
		want  bool
	}{
		"scripts":              {map[string]string{"Scripts/main.lua": "print('MZ')", "readme.dll.txt": "M"}, nil, false},
		"DLL":                  {map[string]string{"native/a.DLL": "x"}, nil, true},
		"DLL behind a mapping": {map[string]string{"skin.pak": "x"}, file("skin.pak", win64+"winmm.dll"), true},
		"plugin":               {map[string]string{"skin.pak": "x"}, file("skin.pak", win64+"plugins/skin.ASI"), true},
		"program":              {map[string]string{"tool.exe": "x"}, nil, true},
		"driver":               {map[string]string{"tool.sys": "x"}, nil, true},
		"only the content":     {map[string]string{"skin.pak": "MZ\x90\x00"}, nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			p := mod(modID, "1.0.0")
			p.files, p.paths = test.files, test.paths
			w.publish(repo, "v1.0.0", p)
			info, err := w.ReleaseInfo(t.Context(), repo, "v1.0.0", modID)
			must(t, err)
			if info.HasDLL != test.want {
				t.Fatalf("HasDLL = %t", info.HasDLL)
			}
		})
	}
}
