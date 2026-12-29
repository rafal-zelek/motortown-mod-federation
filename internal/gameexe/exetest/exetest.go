// Package exetest builds tiny Windows programs for tests.
package exetest

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe"
)

// WriteServer puts a dedicated server program with these imports and code in
// the game folder root.
func WriteServer(t testing.TB, root string, code []byte, imports ...string) {
	t.Helper()
	write(t, root, gameexe.Server, code, imports)
}

// WriteClient is WriteServer for the game client.
func WriteClient(t testing.TB, root string, code []byte, imports ...string) {
	t.Helper()
	write(t, root, gameexe.Client, code, imports)
}

func write(t testing.TB, root, program string, code []byte, imports []string) {
	t.Helper()
	name := filepath.Join(root, filepath.FromSlash(program))
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, build(t, code, imports), 0600); err != nil {
		t.Fatal(err)
	}
}

func build(t testing.TB, code []byte, imports []string) []byte {
	const codeAddress, headers, align = 0x1000, 0x400, 0x200
	// Import section: descriptors, then per DLL its thunks, symbol and name.
	data := make([]byte, 20*(len(imports)+1))
	dataAddress := uint32(codeAddress + (len(code)/0x1000+1)*0x1000)
	for i, library := range imports {
		thunk := dataAddress + uint32(len(data))
		data = binary.LittleEndian.AppendUint64(data, uint64(thunk)+16)
		data = binary.LittleEndian.AppendUint64(data, 0)
		data = append(data, "\x00\x00Function\x00"...)
		name := dataAddress + uint32(len(data))
		data = append(data, library+"\x00"...)
		for field, value := range map[int]uint32{0: thunk, 12: name, 16: thunk} {
			binary.LittleEndian.PutUint32(data[20*i+field:], value)
		}
	}
	size := func(n int) uint32 { return uint32((n + align - 1) / align * align) }
	section := func(name string, address uint32, content []byte, offset, flags uint32) pe.SectionHeader32 {
		header := pe.SectionHeader32{VirtualSize: uint32(len(content)), VirtualAddress: address, SizeOfRawData: size(len(content)), PointerToRawData: offset, Characteristics: flags}
		copy(header.Name[:], name)
		return header
	}
	optional := pe.OptionalHeader64{Magic: 0x20b, ImageBase: 0x140000000, SectionAlignment: 0x1000, FileAlignment: align, SizeOfHeaders: headers, NumberOfRvaAndSizes: 16}
	optional.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT] = pe.DataDirectory{VirtualAddress: dataAddress, Size: uint32(len(data))}

	dos := make([]byte, 0x40)
	copy(dos, "MZ")
	dos[0x3c] = 0x40
	out := bytes.NewBuffer(append(dos, "PE\x00\x00"...))
	for _, header := range []any{
		pe.FileHeader{Machine: pe.IMAGE_FILE_MACHINE_AMD64, NumberOfSections: 2, SizeOfOptionalHeader: uint16(binary.Size(optional)), Characteristics: 0x22},
		optional,
		section(".text", codeAddress, code, headers, 0x60000020),
		section(".rdata", dataAddress, data, headers+size(len(code)), 0x40000040),
	} {
		if err := binary.Write(out, binary.LittleEndian, header); err != nil {
			t.Fatal(err)
		}
	}
	image := make([]byte, headers+size(len(code))+size(len(data)))
	copy(image, out.Bytes())
	copy(image[headers:], code)
	copy(image[headers+size(len(code)):], data)
	return image
}
