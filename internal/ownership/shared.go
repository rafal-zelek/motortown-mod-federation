package ownership

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

type SharedFile struct {
	kind   string
	lines  []string
	object map[string]any
	eol    string
	// Ownership keys are case-folded; names keeps each INI key as declared,
	// because some readers (UE4SS among them) match case-sensitively.
	names map[string]string
}

func ParseShared(kind string, data []byte) (*SharedFile, error) {
	doc := &SharedFile{kind: kind, eol: "\n"}
	switch kind {
	case INIKeys, OwnedLines:
		if bytes.IndexByte(data, 0) >= 0 {
			return nil, fmt.Errorf("NUL in shared text file")
		}
		if bytes.Contains(data, []byte("\r\n")) {
			doc.eol = "\r\n"
		}
		if len(data) > 0 {
			doc.lines = strings.SplitAfter(string(data), "\n")
			if doc.lines[len(doc.lines)-1] == "" {
				doc.lines = doc.lines[:len(doc.lines)-1]
			}
		}
	case JSONKeys:
		if len(bytes.TrimSpace(data)) == 0 {
			doc.object = make(map[string]any)
			break
		}
		value, err := decodeJSON(data)
		if err != nil {
			return nil, err
		}
		var ok bool
		doc.object, ok = value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("shared JSON root must be an object")
		}
	default:
		return nil, fmt.Errorf("invalid shared file strategy %q", kind)
	}
	return doc, nil
}

func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	value, err := readJSON(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("extra data after JSON value")
	}
	return value, nil
}

func readJSON(dec *json.Decoder, depth int) (any, error) {
	if depth > 128 {
		return nil, fmt.Errorf("shared JSON exceeds maximum depth")
	}
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		object := make(map[string]any)
		for dec.More() {
			field, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, ok := field.(string)
			if !ok {
				return nil, fmt.Errorf("invalid JSON key")
			}
			if _, exists := object[key]; exists {
				return nil, fmt.Errorf("duplicate JSON key %q", key)
			}
			object[key], err = readJSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
		}
		_, err = dec.Token()
		return object, err
	case json.Delim('['):
		array := []any{}
		for dec.More() {
			item, err := readJSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
			array = append(array, item)
		}
		_, err = dec.Token()
		return array, err
	default:
		return token, nil
	}
}

func body(line string) string { return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") }

func iniToken(line string) (key, section string, isSection bool) {
	trimmed := strings.TrimSpace(body(line))
	if strings.HasPrefix(trimmed, "[") {
		end := strings.IndexByte(trimmed, ']')
		if end > 0 {
			return "", strings.TrimSpace(trimmed[1:end]), true
		}
	}
	if trimmed == "" || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") {
		return "", "", false
	}
	key, _, ok := strings.Cut(trimmed, "=")
	if !ok {
		return "", "", false
	}
	return strings.TrimSpace(key), "", false
}

// Spell records the "section\nkey" spelling Set writes for that INI key.
func (doc *SharedFile) Spell(spelling string) string {
	section, name, _ := strings.Cut(spelling, "\n")
	key := Fold(section) + "\n" + Fold(name)
	if doc.names == nil {
		doc.names = make(map[string]string)
	}
	doc.names[key] = spelling
	return key
}

// Spelling returns the recorded spelling of an INI key, or "".
func (doc *SharedFile) Spelling(key string) string { return doc.names[key] }

func (doc *SharedFile) FindINIKey(declaration string) (string, error) {
	if section, key, qualified := strings.Cut(declaration, "."); qualified {
		return doc.Spell(section + "\n" + key), nil
	}
	section := ""
	var result, spelling string
	for _, line := range doc.lines {
		key, newSection, isSection := iniToken(line)
		if isSection {
			section = newSection
		}
		if key != "" && Fold(key) == Fold(declaration) {
			if result != "" {
				return "", fmt.Errorf("ambiguous INI key %q, specify section.key", declaration)
			}
			result = Fold(section) + "\n" + Fold(key)
			spelling = section + "\n" + key
		}
	}
	if result == "" {
		return "", fmt.Errorf("missing INI key %q", declaration)
	}
	doc.Spell(spelling)
	return result, nil
}

func (doc *SharedFile) iniLocation(key string) (index, insertion int, err error) {
	section, want, ok := strings.Cut(key, "\n")
	if !ok || want == "" || strings.ContainsAny(key, "\r\x00") {
		return -1, -1, fmt.Errorf("invalid INI ownership key %q", key)
	}
	index, insertion = -1, -1
	current := ""
	if section == "" {
		insertion = 0
	}
	for i, line := range doc.lines {
		found, next, isSection := iniToken(line)
		if isSection {
			current = Fold(next)
		}
		if current != section {
			continue
		}
		insertion = i + 1
		if found != "" && Fold(found) == want {
			if index >= 0 {
				return -1, -1, fmt.Errorf("duplicate INI key %q", key)
			}
			index = i
		}
	}
	return index, insertion, nil
}

func (doc *SharedFile) lineLocation(key string) (int, error) {
	if strings.ContainsAny(key, "\r\n\x00") || key == "" {
		return -1, fmt.Errorf("invalid owned line")
	}
	found := -1
	for i, line := range doc.lines {
		if body(line) == key {
			if found >= 0 {
				return -1, fmt.Errorf("duplicate owned line %q", key)
			}
			found = i
		}
	}
	return found, nil
}

func (doc *SharedFile) jsonLocation(key string, create bool) (map[string]any, string, error) {
	if !strings.HasPrefix(key, "/") {
		return nil, "", fmt.Errorf("invalid JSON pointer %q", key)
	}
	parts := strings.Split(key[1:], "/")
	object := doc.object
	for i, part := range parts {
		var decoded strings.Builder
		for j := 0; j < len(part); j++ {
			ch := part[j]
			if ch == '~' {
				j++
				if j == len(part) || (part[j] != '0' && part[j] != '1') {
					return nil, "", fmt.Errorf("invalid JSON pointer %q", key)
				}
				ch = '~'
				if part[j] == '1' {
					ch = '/'
				}
			}
			decoded.WriteByte(ch)
		}
		field := decoded.String()
		if i == len(parts)-1 {
			return object, field, nil
		}
		value, exists := object[field]
		if !exists {
			if !create {
				return nil, "", nil
			}
			nested := make(map[string]any)
			object[field] = nested
			object = nested
			continue
		}
		next, ok := value.(map[string]any)
		if !ok {
			return nil, "", fmt.Errorf("JSON pointer %q traverses non-object", key)
		}
		object = next
	}
	panic("empty JSON pointer parts")
}

func (doc *SharedFile) Get(key string) ([]byte, bool, error) {
	switch doc.kind {
	case INIKeys:
		index, _, err := doc.iniLocation(key)
		if index < 0 || err != nil {
			return nil, false, err
		}
		_, value, _ := strings.Cut(body(doc.lines[index]), "=")
		return []byte(value), true, nil
	case OwnedLines:
		index, err := doc.lineLocation(key)
		if index < 0 || err != nil {
			return nil, false, err
		}
		return []byte(key), true, nil
	case JSONKeys:
		object, field, err := doc.jsonLocation(key, false)
		if err != nil {
			return nil, false, err
		}
		value, ok := object[field]
		if !ok {
			return nil, false, nil
		}
		data, err := json.Marshal(value)
		return data, true, err
	}
	panic("invalid shared file kind")
}

func (doc *SharedFile) Set(key string, value []byte, exists bool) error {
	switch doc.kind {
	case INIKeys:
		index, insertion, err := doc.iniLocation(key)
		if err != nil {
			return err
		}
		if !exists {
			doc.deleteLine(index)
			return nil
		}
		if strings.ContainsAny(string(value), "\r\n\x00") {
			return fmt.Errorf("invalid INI value")
		}
		section, name, _ := strings.Cut(key, "\n")
		if strings.ContainsAny(section+name, "[]=;#") {
			return fmt.Errorf("invalid INI key or section")
		}
		spelledSection, spelledName, spelled := strings.Cut(doc.names[key], "\n")
		if spelled {
			section, name = spelledSection, spelledName
			doc.spellSection(section)
		}
		if index >= 0 {
			line := doc.lines[index]
			prefix, _, _ := strings.Cut(line, "=")
			if spelled {
				prefix = strings.Replace(prefix, strings.TrimSpace(prefix), name, 1)
			}
			doc.lines[index] = prefix + "=" + string(value) + line[len(body(line)):]
		} else {
			if insertion < 0 {
				doc.insertLine(len(doc.lines), "["+section+"]")
				insertion = len(doc.lines)
			}
			doc.insertLine(insertion, name+"="+string(value))
		}
	case OwnedLines:
		index, err := doc.lineLocation(key)
		if err != nil {
			return err
		}
		if !exists {
			doc.deleteLine(index)
		} else if index < 0 {
			doc.insertLine(len(doc.lines), key)
		}
	case JSONKeys:
		object, field, err := doc.jsonLocation(key, exists)
		if err != nil {
			return err
		}
		if !exists {
			delete(object, field)
			return nil
		}
		decoded, err := decodeJSON(value)
		if err != nil {
			return err
		}
		object[field] = decoded
	}
	return nil
}

// spellSection rewrites headers naming the section in another case.
func (doc *SharedFile) spellSection(section string) {
	for i, line := range doc.lines {
		if _, found, isSection := iniToken(line); isSection && found != section && Fold(found) == Fold(section) {
			doc.lines[i] = strings.Replace(line, found, section, 1)
		}
	}
}

func (doc *SharedFile) deleteLine(index int) {
	if index >= 0 {
		doc.lines = append(doc.lines[:index], doc.lines[index+1:]...)
	}
}
func (doc *SharedFile) insertLine(index int, line string) {
	if index > 0 && !strings.HasSuffix(doc.lines[index-1], "\n") {
		doc.lines[index-1] += doc.eol
	}
	doc.lines = append(doc.lines, "")
	copy(doc.lines[index+1:], doc.lines[index:])
	doc.lines[index] = line + doc.eol
}

func (doc *SharedFile) Bytes() ([]byte, error) {
	if doc.kind != JSONKeys {
		return []byte(strings.Join(doc.lines, "")), nil
	}
	data, err := json.MarshalIndent(doc.object, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// Empty reports whether nothing but blank lines and INI section names is left.
func (doc *SharedFile) Empty() bool {
	if doc.kind == JSONKeys {
		return false
	}
	return !slices.ContainsFunc(doc.lines, func(line string) bool {
		if doc.kind == INIKeys {
			if _, _, isSection := iniToken(line); isSection {
				return false
			}
		}
		return strings.TrimSpace(line) != ""
	})
}

// How an installed file differs from its claim.
const (
	Missing  = "missing"
	Modified = "modified"
	Added    = "unowned"
	badType  = "unexpected file type"
)

// Change is one difference between the target and the ownership index.
type Change struct {
	Package, Path, Key, Kind string
}

// Drift describes Changes in text.
func Drift(root string, index Index) ([]string, error) {
	changes, err := Changes(root, index)
	var drift []string
	for _, change := range changes {
		line := change.Kind + " " + change.Path
		if change.Kind == Modified {
			line += " " + change.Key
		}
		drift = append(drift, line)
	}
	return drift, err
}

// Changes compares the target with the claims of the index.
func Changes(root string, index Index) ([]Change, error) {
	var drift []Change
	for _, claim := range index.Claims {
		path, err := SafePath(root, claim.Path)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			drift = append(drift, Change{claim.Package, claim.Path, claim.Key, Missing})
			continue
		}
		if err != nil {
			return nil, err
		}
		if claim.Kind == Directory && info.IsDir() {
			continue
		}
		if !info.Mode().IsRegular() {
			drift = append(drift, Change{claim.Package, claim.Path, claim.Key, badType})
			continue
		}
		if claim.Kind == File {
			digest, err := HashFile(path)
			if err != nil {
				return nil, err
			}
			if digest == claim.SHA256 {
				continue
			}
		} else if Shared(claim.Kind) {
			if info.Size() > 16<<20 {
				return nil, fmt.Errorf("shared file %q too large", claim.Path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			doc, err := ParseShared(claim.Kind, data)
			if err != nil {
				return nil, err
			}
			value, exists, err := doc.Get(claim.Key)
			if err != nil {
				return nil, err
			}
			if exists && Hash(value) == claim.SHA256 {
				continue
			}
		}
		drift = append(drift, Change{claim.Package, claim.Path, claim.Key, Modified})
	}
	unowned, err := Unowned(root, index.Claims)
	if err != nil {
		return nil, err
	}
	for _, path := range unowned {
		change := Change{Path: path, Kind: Added}
		for _, claim := range index.Claims {
			if claim.Kind == Directory && strings.HasPrefix(path, claim.Path+"/") {
				change.Package = claim.Package
			}
		}
		drift = append(drift, change)
	}
	return drift, nil
}
