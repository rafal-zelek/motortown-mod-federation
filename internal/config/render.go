package config

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

type RenderedFile struct {
	Path  string
	Kind  string
	Edits []Edit
}

type Edit struct {
	Key   string
	Value []byte
}

// Render produces deterministic edits. No files are modified by this function.
func Render(m manifest.PackageManifest, input DependencyConfig, _ manifest.Target) ([]RenderedFile, error) {
	resolved, err := Resolve(m, input)
	if err != nil {
		return nil, err
	}
	return render(m, resolved)
}

func INIKey(section, key string) string { return ownership.Fold(section) + "\n" + ownership.Fold(key) }

func JSONKey(key string) string {
	if strings.HasPrefix(key, "/") {
		return key
	}
	return "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

func render(m manifest.PackageManifest, values DependencyConfig) ([]RenderedFile, error) {
	result := make([]RenderedFile, 0, len(m.Config.Render))
	for _, rule := range m.Config.Render {
		file := RenderedFile{Path: rule.Path}
		switch rule.Format {
		case "ini", ownership.INIKeys:
			file.Kind = ownership.INIKeys
		case "json", ownership.JSONKeys:
			file.Kind = ownership.JSONKeys
		default:
			return nil, fmt.Errorf("unsupported config render format %q", rule.Format)
		}
		for _, output := range sortedKeys(rule.Keys) {
			ref := rule.Keys[output]
			value, found := Lookup(values.Values, ref)
			switch {
			case ref == "feature." && file.Kind == ownership.JSONKeys:
				value, found = values.Features, true
			case strings.HasPrefix(ref, "feature."):
				value, found = values.Features[strings.TrimPrefix(ref, "feature.")]
			case file.Kind == ownership.JSONKeys && !found:
				if pointer, ok := strings.CutPrefix(ref, "config:"); ok {
					value, found = lookupConfigPointer(values.Values, pointer)
				}
			}
			if !found {
				return nil, fmt.Errorf("render value %q is undefined in %s", ref, m.ID)
			}
			edit := Edit{Key: JSONKey(output)}
			if file.Kind == ownership.JSONKeys {
				var err error
				edit.Value, err = json.Marshal(value)
				if err != nil {
					return nil, err
				}
			} else {
				if !validININame(rule.Section, true) || !validININame(output, false) {
					return nil, fmt.Errorf("invalid INI key or section")
				}
				edit.Key = INIKey(rule.Section, output)
				switch value.(type) {
				case string, bool, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
					edit.Value = []byte(fmt.Sprint(value))
				default:
					return nil, fmt.Errorf("INI key %q requires a scalar value", output)
				}
				if strings.ContainsAny(string(edit.Value), "\r\n\x00") {
					return nil, fmt.Errorf("INI key %q has an invalid value", output)
				}
			}
			file.Edits = append(file.Edits, edit)
		}
		result = append(result, file)
	}
	return result, nil
}

// lookupConfigPointer addresses object members, including names with dots
// and names requiring JSON pointer escapes. The empty pointer selects the root.
func lookupConfigPointer(values map[string]any, pointer string) (any, bool) {
	if pointer == "" {
		if values == nil {
			return map[string]any{}, true
		}
		return values, true
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, false
	}
	var value any = values
	for _, part := range strings.Split(pointer[1:], "/") {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		for i := 0; i < len(part); i++ {
			if part[i] == '~' {
				i++
				if i == len(part) || (part[i] != '0' && part[i] != '1') {
					return nil, false
				}
			}
		}
		field := strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		value, ok = object[field]
		if !ok {
			return nil, false
		}
	}
	return value, true
}

func validININame(value string, emptyAllowed bool) bool {
	return (value != "" || emptyAllowed) && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\r\n\x00[]=;#")
}
