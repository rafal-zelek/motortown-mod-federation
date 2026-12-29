// Package gameexe checks that the game's own program can start UE4SS.
package gameexe

import (
	"bytes"
	"debug/pe"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Server is the dedicated server's program, relative to the game root.
const Server = "MotorTown/Binaries/Win64/MotorTownServer-Win64-Shipping.exe"

// HasServer reports whether root is the folder of a dedicated server.
func HasServer(root string) (bool, error) {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(Server)))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a regular file", Server)
	}
	return true, nil
}

// CheckServer refuses a server that does not load dll at startup, or in which
// one of the UE4SS signature scripts does not match exactly once. It writes
// nothing.
func CheckServer(root, dll string, signatures map[string][]byte) error {
	file, err := os.Open(filepath.Join(root, filepath.FromSlash(Server)))
	if err != nil {
		return err
	}
	defer file.Close()
	if err := check(file, dll, signatures); err != nil {
		return fmt.Errorf("%s: %w; nothing was installed", Server, err)
	}
	return nil
}

func check(file io.ReaderAt, dll string, signatures map[string][]byte) error {
	program, err := pe.NewFile(file)
	if err != nil {
		return fmt.Errorf("cannot be read as a Windows program: %w", err)
	}
	// ImportedLibraries is not implemented for PE files; the symbols name their
	// DLL. Delay-loaded DLLs are not listed, and would load too late.
	symbols, err := program.ImportedSymbols()
	if err != nil {
		return fmt.Errorf("its list of imported DLLs cannot be read: %w", err)
	}
	if !slices.ContainsFunc(symbols, func(symbol string) bool {
		_, library, _ := strings.Cut(symbol, ":")
		return strings.EqualFold(library, dll)
	}) {
		return fmt.Errorf("expected it to import %s, which starts UE4SS, but it does not, so no mod would run", dll)
	}
	for _, name := range slices.Sorted(maps.Keys(signatures)) {
		pattern, err := parseSignature(signatures[name])
		if err != nil {
			return fmt.Errorf("UE4SS signature %s: %w", name, err)
		}
		count, err := pattern.count(program.Sections)
		if err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("expected the UE4SS signature %s to match once, but it matches %d times, so UE4SS would fail on this game version", name, count)
		}
	}
	return nil
}

// signature is a byte pattern; -1 stands for any byte.
type signature struct {
	bytes []int
	// The longest run without wildcards is searched for first.
	literal []byte
	offset  int
}

var registered = regexp.MustCompile(`(?m)^[^\n"]*?\breturn\s+"([^"\n]*)"`)

// parseSignature reads the pattern that a script's Register function returns.
func parseSignature(script []byte) (signature, error) {
	var result signature
	var code []byte
	for line := range bytes.Lines(script) {
		if !bytes.HasPrefix(bytes.TrimSpace(line), []byte("--")) {
			code = append(code, line...)
		}
	}
	match := registered.FindSubmatch(code)
	if match == nil {
		return result, errors.New("no pattern found")
	}
	start := 0
	for i, field := range strings.Fields(string(match[1])) {
		if field == "?" || field == "??" {
			result.bytes = append(result.bytes, -1)
			start = i + 1
			continue
		}
		value, err := strconv.ParseUint(field, 16, 8)
		if err != nil || len(field) != 2 {
			return result, fmt.Errorf("unsupported pattern %q", match[1])
		}
		result.bytes = append(result.bytes, int(value))
		if i+1-start > len(result.literal) {
			result.offset = start
			result.literal = result.literal[:0]
			for _, b := range result.bytes[start:] {
				result.literal = append(result.literal, byte(b))
			}
		}
	}
	if len(result.literal) == 0 {
		return result, errors.New("no pattern found")
	}
	return result, nil
}

func (s signature) matches(data []byte) bool {
	for i, want := range s.bytes {
		if want >= 0 && data[i] != byte(want) {
			return false
		}
	}
	return true
}

// count reads the sections in small blocks, as the game's program is large.
func (s signature) count(sections []*pe.Section) (int, error) {
	total, overlap := 0, len(s.bytes)-1
	buffer := make([]byte, 1<<20+overlap)
	for _, section := range sections {
		// UE4SS sees the loaded section, without the padding in the file.
		reader := io.NewSectionReader(section, 0, int64(min(section.Size, section.VirtualSize)))
		kept := 0
		for {
			n, err := io.ReadFull(reader, buffer[kept:])
			data := buffer[:kept+n]
			for at := s.offset; at < len(data); at++ {
				next := bytes.Index(data[at:], s.literal)
				if next < 0 {
					break
				}
				at += next
				if start := at - s.offset; start+len(s.bytes) <= len(data) && s.matches(data[start:]) {
					total++
				}
			}
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			if err != nil {
				return 0, err
			}
			kept = copy(buffer, data[len(data)-overlap:])
		}
	}
	return total, nil
}
