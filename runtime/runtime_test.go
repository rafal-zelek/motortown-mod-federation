package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProfilesKeepDevelopmentCodeOutOfProduction(t *testing.T) {
	prod, err := Files("prod")
	if err != nil {
		t.Fatal(err)
	}
	dev, err := Files("dev")
	if err != nil {
		t.Fatal(err)
	}
	prefix := "Mods/MTModHost/Scripts/"
	for _, name := range []string{"dev.lua", "native-dev.lua"} {
		if _, ok := prod[prefix+name]; ok {
			t.Fatalf("production contains %s", name)
		}
		if _, ok := dev[prefix+name]; !ok {
			t.Fatalf("development missing %s", name)
		}
	}
	if _, err := Files("unknown"); err == nil {
		t.Fatal("unknown profile accepted")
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
