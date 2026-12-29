package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

type DependencyConfig struct {
	Features map[string]bool
	Values   map[string]any
	Schema   []byte
	Defaults []byte
}

func Validate(m manifest.PackageManifest, values DependencyConfig) error {
	_, err := Resolve(m, values)
	return err
}

type noSchemaLoader struct{}

func (noSchemaLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("external schema reference is forbidden: %s", url)
}

func Resolve(m manifest.PackageManifest, input DependencyConfig) (DependencyConfig, error) {
	result := input
	result.Features = make(map[string]bool, len(m.Features))
	for key, feature := range m.Features {
		result.Features[key] = feature.Default
	}
	for key, value := range input.Features {
		if _, ok := m.Features[key]; !ok {
			return result, fmt.Errorf("unknown feature %q in %s", key, m.ID)
		}
		result.Features[key] = value
	}
	for key, feature := range m.Features {
		if !result.Features[key] {
			continue
		}
		for _, required := range feature.RequiresFeatures {
			if !result.Features[required] {
				return result, fmt.Errorf("feature %q requires %q", key, required)
			}
		}
		for _, conflict := range feature.ConflictsWith {
			if result.Features[conflict] {
				return result, fmt.Errorf("feature %q conflicts with %q", key, conflict)
			}
		}
	}
	if m.Config.Schema == "" {
		if len(input.Values)+len(input.Defaults)+len(input.Schema) != 0 {
			return result, fmt.Errorf("%s has no config schema", m.ID)
		}
		return result, nil
	}
	defaults, compiled, err := loadArtifacts(m, input)
	if err != nil {
		return result, err
	}
	supplied := make(map[string]any)
	maps.Copy(supplied, input.Values)
	for _, migration := range m.Config.Migrations {
		renamed := make(map[string]any)
		for _, previous := range sortedKeys(migration.Rename) {
			next := migration.Rename[previous]
			if _, chained := migration.Rename[next]; chained {
				return result, fmt.Errorf("config migration to %q also renames that key", next)
			}
			value, ok := supplied[previous]
			if !ok {
				continue
			}
			if _, exists := supplied[next]; exists {
				return result, fmt.Errorf("config migration from %q would overwrite %q", previous, next)
			}
			if _, exists := renamed[next]; exists {
				return result, fmt.Errorf("config migration has duplicate destination %q", next)
			}
			renamed[next] = value
			delete(supplied, previous)
		}
		maps.Copy(supplied, renamed)
	}
	result.Values = merge(defaults, supplied)
	if err := rejectNonJSON(result.Values); err != nil {
		return result, err
	}
	// Normalize TOML number representations without losing integer precision.
	data, err := json.Marshal(result.Values)
	if err != nil {
		return result, fmt.Errorf("encode config for %s: %w", m.ID, err)
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return result, err
	}
	if err := compiled.Validate(instance); err != nil {
		return result, fmt.Errorf("validate config for %s: %w", m.ID, err)
	}
	return result, nil
}

// ValidateArtifacts checks a schema and its defaults before operator inputs exist.
func ValidateArtifacts(m manifest.PackageManifest, input DependencyConfig) error {
	if m.Config.Schema == "" {
		if len(input.Schema)+len(input.Defaults) > 0 {
			return fmt.Errorf("%s has no config schema", m.ID)
		}
		return nil
	}
	_, _, err := loadArtifacts(m, input)
	return err
}

func loadArtifacts(m manifest.PackageManifest, input DependencyConfig) (map[string]any, *jsonschema.Schema, error) {
	if ownership.Hash(input.Schema) != m.Config.SchemaSHA256 {
		return nil, nil, fmt.Errorf("config schema digest mismatch for %s", m.ID)
	}
	defaults := make(map[string]any)
	if len(input.Defaults) > 0 {
		if err := toml.Unmarshal(input.Defaults, &defaults); err != nil {
			return nil, nil, fmt.Errorf("decode defaults for %s: %w", m.ID, err)
		}
	}
	if err := rejectNonJSON(defaults); err != nil {
		return nil, nil, err
	}
	schema, err := jsonschema.UnmarshalJSON(bytes.NewReader(input.Schema))
	if err != nil {
		return nil, nil, fmt.Errorf("decode schema for %s: %w", m.ID, err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(noSchemaLoader{})
	const schemaURL = "https://mtpm.invalid/config.schema.json"
	if err := compiler.AddResource(schemaURL, schema); err != nil {
		return nil, nil, err
	}
	compiled, err := compiler.Compile(schemaURL)
	if err != nil {
		return nil, nil, fmt.Errorf("compile schema for %s: %w", m.ID, err)
	}

	return defaults, compiled, nil
}

func rejectNonJSON(value any) error {
	switch v := value.(type) {
	case time.Time, toml.LocalDate, toml.LocalTime, toml.LocalDateTime:
		return fmt.Errorf("config has a TOML date or time where a JSON value is required")
	case map[string]any:
		for _, item := range v {
			if err := rejectNonJSON(item); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range v {
			if err := rejectNonJSON(item); err != nil {
				return err
			}
		}
	}
	return nil
}

func merge(defaults, overrides map[string]any) map[string]any {
	result := make(map[string]any, len(defaults)+len(overrides))
	maps.Copy(result, defaults)
	for key, value := range overrides {
		nested, ok := value.(map[string]any)
		old, isMap := result[key].(map[string]any)
		if ok && isMap {
			value = merge(old, nested)
		}
		result[key] = value
	}
	return result
}

func Digest(m manifest.PackageManifest, input DependencyConfig) (string, error) {
	values, err := Resolve(m, input)
	if err != nil {
		return "", err
	}
	files, err := render(m, values)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(struct {
		Features map[string]bool
		Values   map[string]any
		Files    []RenderedFile
	}{values.Features, values.Values, files})
	if err != nil {
		return "", err
	}
	return ownership.Hash(data), nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func Lookup(values map[string]any, key string) (any, bool) {
	if value, ok := values[key]; ok {
		return value, true
	}
	head, tail, ok := strings.Cut(key, ".")
	if !ok {
		return nil, false
	}
	nested, ok := values[head].(map[string]any)
	if !ok {
		return nil, false
	}
	return Lookup(nested, tail)
}
