package release

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/config"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

const (
	declarativePayload = "payload"
	runtimeDescriptor  = "mtmod-runtime.json"
	settingsSchema     = "config.schema.json"
	settingsDefaults   = "config.defaults.toml"
	settingsTemplate   = "effective-config.json"
)

type declarativeRecipe struct {
	Schema string  `toml:"schema"`
	Mod    modInfo `toml:"mod"`
	modTables

	// prefix is the folder of this mod inside the build input, with its slash.
	// It is empty for the only mod of a [mod] recipe.
	prefix           string
	schema, defaults []byte
	effective        []byte
	targets          []string
}

type modInfo struct {
	ID         string `toml:"id"`
	Name       string `toml:"name"`
	Target     any    `toml:"target"` // one target or a list
	Version    string `toml:"version"`
	Repository string `toml:"repository"`
	License    string `toml:"license"`
	// Standalone UE4SS mod directories this package takes over from.
	Replaces []string `toml:"replaces"`
}

type modTables struct {
	Compatibility struct {
		GameBuilds []string `toml:"game_builds"`
		ClientEXEs []string `toml:"client_exes"`
		ModLoader  string   `toml:"mod_loader"`
	} `toml:"compatibility"`
	Entrypoints struct {
		Lua    *string `toml:"lua"`
		Native *string `toml:"native"`
	} `toml:"entrypoints"`
	NativeReload *nativeReload                 `toml:"native_reload"`
	Features     map[string]declarativeFeature `toml:"features"`
	Config       map[string]any                `toml:"config"`
}

// modListRecipe holds several mods that are released together under one
// version.
type modListRecipe struct {
	Schema     string      `toml:"schema"`
	Version    string      `toml:"version"`
	Repository string      `toml:"repository"`
	Mods       []listedMod `toml:"mods"`
}

type listedMod struct {
	modInfo
	// PackagePath keeps the path a mod had before it joined the list.
	PackagePath string `toml:"package_path"`
	modTables
}

type nativeReload struct {
	Contract string `toml:"contract" json:"contract"`
	Symbol   string `toml:"symbol" json:"symbol"`
}

var nativeSymbol = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type runtimeEntrypoints struct {
	Lua    *string `json:"lua,omitempty"`
	Native *string `json:"native,omitempty"`
}

type declarativeFeature struct {
	Type    string `toml:"type"`
	Default *bool  `toml:"default"`
}

func readDeclarativeRecipe(filename string, data []byte) (creatorRecipe, error) {
	var r declarativeRecipe
	var recipe creatorRecipe
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&r); err != nil {
		return recipe, fmt.Errorf("creator recipe: %w", err)
	}
	if r.Schema != "" && r.Schema != creatorRecipeSchema {
		return recipe, fmt.Errorf("expected creator recipe schema %q", creatorRecipeSchema)
	}
	pkg, err := r.check()
	if err != nil {
		return recipe, err
	}
	recipe.Release.Version = r.Mod.Version
	if recipe.Release.Repository, err = declarativeRepository(filename, r.Mod.Repository); err != nil {
		return recipe, err
	}
	// The first target names the package, so adding one later does not move it.
	recipe.add(&r, pkg, r.targets[0])
	return recipe, nil
}

func readModListRecipe(filename string, data []byte) (creatorRecipe, error) {
	var list modListRecipe
	var recipe creatorRecipe
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&list); err != nil {
		return recipe, fmt.Errorf("creator recipe: %w", err)
	}
	switch {
	case list.Schema != "" && list.Schema != creatorRecipeSchema:
		return recipe, fmt.Errorf("expected creator recipe schema %q", creatorRecipeSchema)
	case len(list.Mods) == 0:
		return recipe, fmt.Errorf("mods: expected at least one [[mods]] table")
	}
	if err := manifest.ValidateExactVersion(list.Version); err != nil {
		return recipe, fmt.Errorf("version: %w", err)
	}
	for i, mod := range list.Mods {
		if mod.Version != "" || mod.Repository != "" {
			return recipe, fmt.Errorf("mods[%d]: version and repository belong at the top of the recipe; all mods are released together", i)
		}
		r := &declarativeRecipe{Mod: mod.modInfo, modTables: mod.modTables, prefix: mod.ID + "/"}
		r.Mod.Version = list.Version
		pkg, err := r.check()
		if err != nil {
			return recipe, fmt.Errorf("mods[%d] %s: %w", i, mod.ID, err)
		}
		recipe.add(r, pkg, fallback(mod.PackagePath, mod.ID))
	}
	recipe.Release.Version = list.Version
	var err error
	recipe.Release.Repository, err = declarativeRepository(filename, list.Repository)
	return recipe, err
}

func declarativeRepository(filename, repository string) (string, error) {
	if repository != "" {
		return repository, nil
	}
	return inferRecipeRepository(filepath.Dir(filename))
}

func (r *creatorRecipe) add(mod *declarativeRecipe, pkg manifest.PackageManifest, packagePath string) {
	source := "."
	if mod.prefix != "" {
		source = mod.Mod.ID
	}
	r.mods = append(r.mods, mod)
	r.Packages = append(r.Packages, recipePackage{
		Path: packagePath, Manifest: pkg,
		Files: []recipeFile{{Input: ".", Source: source, Target: declarativePayload, preserveDirectories: true}},
	})
}

// check validates one mod and returns its package manifest.
func (r *declarativeRecipe) check() (manifest.PackageManifest, error) {
	var none manifest.PackageManifest
	targets, err := recipeTargets(r.Mod.Target)
	if err != nil {
		return none, fmt.Errorf("mod.target: %w", err)
	}
	r.targets = targets
	switch {
	case r.Mod.Name == "" || strings.TrimSpace(r.Mod.Name) != r.Mod.Name || strings.ContainsFunc(r.Mod.Name, unicode.IsControl):
		return none, fmt.Errorf("mod.name: expected a non-empty name")
	case r.Entrypoints.Lua == nil:
		// The runtime host always starts from Lua, which also loads any native library.
		return none, fmt.Errorf("entrypoints.lua: required; add [entrypoints] with lua = \"Scripts/main.lua\" (a Lua file in the build)")
	}
	if err := archive.ValidatePath(r.Mod.ID); err != nil || strings.Contains(r.Mod.ID, "/") {
		return none, fmt.Errorf("mod.id: invalid directory name %q", r.Mod.ID)
	}
	if r.NativeReload != nil {
		if r.Entrypoints.Native == nil || *r.Entrypoints.Native == "" {
			return none, fmt.Errorf("native_reload requires entrypoints.native")
		}
		if r.NativeReload.Contract != "stateless-sampler-v1" {
			return none, fmt.Errorf("native_reload.contract: expected stateless-sampler-v1")
		}
		if !nativeSymbol.MatchString(r.NativeReload.Symbol) {
			return none, fmt.Errorf("native_reload.symbol: expected a native symbol identifier")
		}
	}
	if err := manifest.ValidateExactVersion(r.Mod.Version); err != nil {
		return none, fmt.Errorf("mod.version: %w", err)
	}
	if err := manifest.ValidateReplaces(r.Mod.Replaces); err != nil {
		return none, fmt.Errorf("mod.replaces%w", err)
	}
	return r.packageManifest()
}

// recipeTargets reads mod.target: a name, a list of names, or nothing, which
// means the dedicated server.
func recipeTargets(value any) ([]string, error) {
	var targets []string
	switch value := value.(type) {
	case nil:
		targets = []string{manifest.Dedicated}
	case string:
		targets = []string{value}
	case []any:
		for _, item := range value {
			targets = append(targets, fmt.Sprint(item))
		}
	}
	return manifest.ParseTargets(targets)
}

func inferRecipeRepository(dir string) (string, error) {
	_, gitdir, err := lookupGitDir(dir)
	if err == nil {
		dirs, dirErr := checkoutGitDirs(gitdir)
		if dirErr != nil {
			return "", fmt.Errorf("resolve git origin: %w", dirErr)
		}
		commonDir := dirs[len(dirs)-1]
		value, readErr := readGitOrigin(filepath.Join(commonDir, "config"))
		if readErr != nil && !os.IsNotExist(readErr) {
			return "", fmt.Errorf("read git origin: %w", readErr)
		}
		value = normalizeGitOrigin(value)
		if repositoryPattern.MatchString(value) && !strings.HasSuffix(value, "/.") && !strings.HasSuffix(value, "/..") {
			return value, nil
		}
	}
	return "", fmt.Errorf("cannot infer GitHub repository from git origin; set mod.repository")
}

var originSection = regexp.MustCompile(`^\[\s*(?i:remote)\s+"origin"\s*\]`)

func readGitOrigin(filename string) (string, error) {
	f, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var origin string
	var inOrigin bool
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			inOrigin = originSection.MatchString(line) || strings.HasPrefix(line, "[remote.origin]")
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !inOrigin || !ok || !strings.EqualFold(strings.TrimSpace(key), "url") {
			continue
		}
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, `"`) {
			value, _, _ = strings.Cut(value[1:], `"`)
		} else if comment := strings.IndexAny(value, "#;"); comment >= 0 {
			value = strings.TrimSpace(value[:comment])
		}
		// Git uses the first configured URL when fetching the remote.
		origin = value
		break
	}
	return origin, scanner.Err()
}

func normalizeGitOrigin(value string) string {
	for _, prefix := range []string{"git@github.com:", "ssh://git@github.com/"} {
		if origin, ok := strings.CutPrefix(value, prefix); ok {
			value = "https://github.com/" + origin
			break
		}
	}
	return strings.TrimSuffix(value, ".git")
}

func (r *declarativeRecipe) packageManifest() (manifest.PackageManifest, error) {
	var err error
	r.schema, r.defaults, err = declarativeConfig(r.Config)
	if err != nil {
		return manifest.PackageManifest{}, err
	}
	targetConfig := "mtmod/config/" + r.Mod.ID + ".json"
	pkg := manifest.PackageManifest{
		Schema: "motortown/package/v1", ID: r.Mod.ID, Version: r.Mod.Version, License: r.Mod.License,
		Replaces:     r.Mod.Replaces,
		Engine:       manifest.Engine{Game: "MotorTown", ModLoader: r.Compatibility.ModLoader},
		TestedBuilds: r.Compatibility.GameBuilds,
		Features:     make(map[string]manifest.Feature, len(r.Features)),
		Config: manifest.PackageConfig{
			Schema: settingsSchema, SchemaSHA256: ownership.Hash(r.schema), Defaults: settingsDefaults,
			Render: []manifest.ConfigRender{{
				Path: targetConfig, Format: "json",
				Keys: map[string]string{"/config": "config:", "/features": "feature."},
			}},
		},
		ManagedPaths: []manifest.ManagedPath{
			{Source: declarativePayload, Target: "mtmod/mods/" + r.Mod.ID, Strategy: ownership.Directory},
			{Source: settingsTemplate, Target: targetConfig, Strategy: ownership.JSONKeys, Keys: []string{"/config", "/features"}},
		},
	}
	// A mod for the dedicated server only keeps the bytes it had before there
	// were targets, and every mtpm can read it.
	if slices.Contains(r.targets, manifest.Client) {
		pkg.Targets = r.targets
	}
	// Get-FileHash in PowerShell prints upper case.
	for _, digest := range r.Compatibility.ClientEXEs {
		pkg.TestedClientEXEs = append(pkg.TestedClientEXEs, strings.ToLower(digest))
	}
	for name, feature := range r.Features {
		if feature.Type != "boolean" || feature.Default == nil {
			return pkg, fmt.Errorf("features.%s: expected type = \"boolean\" and a boolean default", name)
		}
		pkg.Features[name] = manifest.Feature{Type: feature.Type, Default: *feature.Default}
	}
	if _, err := manifest.CanonicalPackage(pkg); err != nil {
		return pkg, err
	}
	// The package version comes from the effective release version, including CLI overrides.
	pkg.Version = ""
	resolved, err := config.Resolve(pkg, config.DependencyConfig{Schema: r.schema, Defaults: r.defaults})
	if err != nil {
		return pkg, err
	}
	// mtpm renders the operator's values over this template. Without mtpm it
	// is copied as it is, so it holds the defaults.
	effective, err := json.Marshal(struct {
		Config   map[string]any  `json:"config"`
		Features map[string]bool `json:"features"`
	}{resolved.Values, resolved.Features})
	if err != nil {
		return pkg, err
	}
	r.effective = append(effective, '\n')
	_, err = config.Render(pkg, config.DependencyConfig{Schema: r.schema, Defaults: r.defaults}, manifest.Target{})
	return pkg, err
}

func (r declarativeRecipe) stage(root, version string, inputs *recipeInputs) error {
	entries, err := fs.ReadDir(inputs.input.FS(), path.Clean("./"+r.prefix))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if ownership.Fold(entry.Name()) == runtimeDescriptor {
			return fmt.Errorf("build input %q collides with reserved runtime descriptor", entry.Name())
		}
	}
	entrypoints := runtimeEntrypoints{Lua: r.Entrypoints.Lua, Native: r.Entrypoints.Native}
	for _, entry := range []struct {
		field string
		file  *string
	}{
		{"lua", r.Entrypoints.Lua}, {"native", r.Entrypoints.Native},
	} {
		if entry.file == nil {
			continue
		}
		if err := archive.ValidatePath(*entry.file); err != nil {
			return fmt.Errorf("entrypoints.%s: %w", entry.field, err)
		}
		// Mirrors the path rules of runtime/lua/host.lua.
		if strings.HasPrefix(*entry.file, ".") || strings.Contains(*entry.file, "/..") {
			return fmt.Errorf("entrypoints.%s: %q must not use names starting with a dot", entry.field, *entry.file)
		}
		if !inputs.usedInput[r.prefix+*entry.file] {
			return fmt.Errorf("entrypoints.%s: %q must match a regular build input exactly", entry.field, *entry.file)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(inputs.usedInput)) {
		name, own := strings.CutPrefix(name, r.prefix)
		if !own || entrypoints.Native != nil && *entrypoints.Native == name {
			continue
		}
		native := archive.NativeName(name)
		if !native {
			file, err := inputs.input.Open(filepath.FromSlash(r.prefix + name))
			if err != nil {
				return err
			}
			native, err = archive.NativeContent(file)
			file.Close()
			if err != nil {
				return err
			}
		}
		if native {
			return fmt.Errorf("undeclared DLL or program %q: name it in [entrypoints] native, or keep it out of the build; a mod can have one DLL", name)
		}
	}
	var target any = r.targets[0]
	if len(r.targets) > 1 {
		target = r.targets
	}
	descriptor, err := json.MarshalIndent(struct {
		ID           string             `json:"id"`
		Name         string             `json:"name"`
		Target       any                `json:"target"`
		Version      string             `json:"version"`
		Entrypoints  runtimeEntrypoints `json:"entrypoints"`
		NativeReload *nativeReload      `json:"native_reload,omitempty"`
	}{r.Mod.ID, r.Mod.Name, target, version, entrypoints, r.NativeReload}, "", "  ")
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{
		path.Join(declarativePayload, runtimeDescriptor): append(descriptor, '\n'),
		settingsSchema:   r.schema,
		settingsDefaults: r.defaults,
		settingsTemplate: r.effective,
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), data, 0600); err != nil {
			return err
		}
	}
	return nil
}

func declarativeConfig(fields map[string]any) ([]byte, []byte, error) {
	schema, defaults, err := configObject("config", fields)
	if err != nil {
		return nil, nil, err
	}
	encodedSchema, err := json.Marshal(schema)
	if err != nil {
		return nil, nil, fmt.Errorf("encode config schema: %w", err)
	}
	encodedDefaults, err := toml.Marshal(defaults)
	return encodedSchema, encodedDefaults, err
}

func configObject(location string, fields map[string]any) (map[string]any, map[string]any, error) {
	properties := make(map[string]any, len(fields))
	defaults := make(map[string]any, len(fields))
	for name, raw := range fields {
		scope := location + "." + name
		table, ok := raw.(map[string]any)
		if !ok || name == "" || strings.ContainsFunc(name, unicode.IsControl) {
			return nil, nil, fmt.Errorf("%s: expected a named config table", scope)
		}
		if kind, leaf := table["type"].(string); leaf {
			schema, value, err := configField(scope, kind, table)
			if err != nil {
				return nil, nil, err
			}
			properties[name], defaults[name] = schema, value
			continue
		}
		schema, values, err := configObject(scope, table)
		if err != nil {
			return nil, nil, err
		}
		properties[name], defaults[name] = schema, values
	}
	return map[string]any{"type": "object", "properties": properties, "additionalProperties": false}, defaults, nil
}

func configField(location, kind string, field map[string]any) (map[string]any, any, error) {
	switch kind {
	case "boolean", "string", "number", "integer":
	default:
		return nil, nil, fmt.Errorf("%s.type: unsupported type %q", location, kind)
	}
	value, ok := field["default"]
	if !ok {
		return nil, nil, fmt.Errorf("%s.default: required", location)
	}
	schema := map[string]any{"type": kind}
	for name, constraint := range field {
		switch name {
		case "type", "default":
		case "min", "max":
			if kind != "number" && kind != "integer" {
				return nil, nil, fmt.Errorf("%s.%s: requires a numeric field", location, name)
			}
			keyword := "minimum"
			if name == "max" {
				keyword = "maximum"
			}
			schema[keyword] = constraint
		default:
			return nil, nil, fmt.Errorf("%s.%s: unknown config field option", location, name)
		}
	}
	return schema, value, nil
}
