package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReloadCodeShipsOnlyWithHotReload(t *testing.T) {
	off, err := Files(false)
	if err != nil {
		t.Fatal(err)
	}
	on, err := Files(true)
	if err != nil {
		t.Fatal(err)
	}
	prefix := "Mods/MTModHost/Scripts/"
	for _, name := range []string{"dev.lua", "native-reload.lua"} {
		if _, ok := off[prefix+name]; ok {
			t.Fatalf("hot_reload = false contains %s", name)
		}
		if _, ok := on[prefix+name]; !ok {
			t.Fatalf("hot_reload = true is missing %s", name)
		}
	}
}

func TestControlLockRecoversExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reload.lock")
	if err := os.WriteFile(path, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	unlock, err := LockControl(path)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := LockControl(path); err == nil {
		second()
		t.Fatal("concurrent owner accepted")
	}
	unlock()
	unlock, err = LockControl(path)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

// The lock pins both values, so a change to the Lua host has to be deliberate.
func TestContractComesFromTheLuaHost(t *testing.T) {
	if Version != "1.1.0" || Protocol != 1 {
		t.Fatalf("runtime %q, protocol %d", Version, Protocol)
	}
}
