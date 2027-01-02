package runtimevendor

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"regexp"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// bridgeSource is the only file that knows names inside UE4SS.dll.
const bridgeSource = "../../runtime/native/mtmod.c"

// Authors copy a whole example folder, so each one carries its own copy of the headers.
func TestExamplesHaveTheCurrentHeaders(t *testing.T) {
	for _, header := range []string{"mtmod.h", "mtmod.hpp"} {
		want, err := os.ReadFile("../../native/" + header)
		if err != nil {
			t.Fatal(err)
		}
		for _, example := range []string{"hello-native", "hello-worker"} {
			name := "examples/" + example + "/src/" + header
			got, err := os.ReadFile("../../" + name)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs from native/%s; copy it again", name, header)
			}
		}
	}
}

func TestPinnedUE4SSExportsTheBridgeSymbols(t *testing.T) {
	localZIP := os.Getenv("MTMOD_UE4SS_TEST_ARCHIVE")
	if localZIP == "" {
		t.Skip("set MTMOD_UE4SS_TEST_ARCHIVE to the pinned official UE4SS archive to check the symbols of mtmod.c")
	}
	source, err := os.ReadFile(bridgeSource)
	if err != nil {
		t.Fatal(err)
	}
	symbols := regexp.MustCompile(`"(\?[^"]+)"`).FindAllSubmatch(source, -1)
	entries := regexp.MustCompile(`(?m)^    X\(`).FindAll(source, -1)
	if len(symbols) == 0 || len(symbols) != len(entries) {
		t.Fatalf("found %d symbols in %d entries of mtmod.c", len(symbols), len(entries))
	}
	files, err := Files(t.Context(), manifest.Client, t.TempDir(), localZIP)
	if err != nil {
		t.Fatal(err)
	}
	exported := exportedNames(t, files[Win64Path+"/ue4ss/UE4SS.dll"])
	for _, symbol := range symbols {
		if !exported[string(symbol[1])] {
			t.Errorf("UE4SS %s does not export %s", Version, symbol[1])
		}
	}
}

func exportedNames(t *testing.T, dll []byte) map[string]bool {
	t.Helper()
	file, err := pe.NewFile(bytes.NewReader(dll))
	if err != nil {
		t.Fatal(err)
	}
	at := func(address uint32) []byte {
		for _, section := range file.Sections {
			if address >= section.VirtualAddress && address-section.VirtualAddress < section.Size {
				return dll[section.Offset+address-section.VirtualAddress:]
			}
		}
		t.Fatalf("address %#x is outside the file", address)
		return nil
	}
	header, ok := file.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		t.Fatal("not a 64-bit DLL")
	}
	// IMAGE_EXPORT_DIRECTORY: NumberOfNames at 24, AddressOfNames at 32.
	directory := at(header.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_EXPORT].VirtualAddress)
	names := at(binary.LittleEndian.Uint32(directory[32:]))
	result := map[string]bool{}
	for i := range binary.LittleEndian.Uint32(directory[24:]) {
		name, _, _ := bytes.Cut(at(binary.LittleEndian.Uint32(names[4*i:])), []byte{0})
		result[string(name)] = true
	}
	return result
}
