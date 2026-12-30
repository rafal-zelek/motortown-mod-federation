package install

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"golang.org/x/sys/windows"
)

// A game keeps the DLL of a mod mapped. Windows then refuses to replace the file
// or to move the folder around it.
func TestInPlaceNextToLoadedDLL(t *testing.T) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	library, err := os.ReadFile(filepath.Join(system, "version.dll"))
	if err != nil {
		t.Fatal(err)
	}
	root := temp(t)
	index, _, err := syncDemo(t, root, ownership.Index{}, false, demo(t, map[string]string{"a.lua": "one", "a.dll": string(library)}))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.LoadLibrary(filepath.Join(root, filepath.FromSlash(demoRoot), "a.dll"))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.FreeLibrary(handle)
	index, _, err = syncDemo(t, root, index, true, demo(t, map[string]string{"a.lua": "two", "a.dll": string(library)}))
	if err != nil {
		t.Fatalf("Lua next to a loaded DLL: %v", err)
	}
	wantFile(t, filepath.Join(root, filepath.FromSlash(demoRoot), "a.lua"), "two")
	var busy *InUseError
	if _, _, err := syncDemo(t, root, index, true, demo(t, map[string]string{"a.lua": "three", "a.dll": "new"})); !errors.As(err, &busy) {
		t.Fatalf("got %v", err)
	}
	wantFile(t, filepath.Join(root, filepath.FromSlash(demoRoot), "a.lua"), "two")
	consistent(t, root, index)
}
