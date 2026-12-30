package release

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	hostruntime "github.com/rafal-zelek/motortown-mod-federation/runtime"
)

const creatorRecipeSchema = "motortown/creator/v1"

type RecipeOptions struct {
	Version, Tag, Commit, PreviousRelease, VT, OutputDir string
	ProductVersion                                       string
	Snapshot                                             bool
	// InputExecutables, when non-nil, replaces the filesystem exec bits of the
	// build inputs. Keys are slash-separated paths relative to the input directory.
	InputExecutables map[string]bool
}

type creatorRecipe struct {
	// mods are the declarative mods, one for each package. It is empty for a
	// [[packages]] recipe.
	mods    []*declarativeRecipe
	Schema  string `toml:"schema"`
	Release struct {
		Repository string `toml:"repository"`
		Version    string `toml:"version"`
		TagPrefix  string `toml:"tag_prefix"`
	} `toml:"release"`
	Defaults struct {
		License string          `toml:"license"`
		Engine  manifest.Engine `toml:"engine"`
	} `toml:"defaults"`
	Bundle struct {
		VT string `toml:"vt"`
	} `toml:"bundle"`
	IgnoreMembers map[string][]string `toml:"ignore_members"`
	Packages      []recipePackage     `toml:"packages"`
}

type recipePackage struct {
	Path      string                   `toml:"path"`
	DependsOn []string                 `toml:"depends_on"`
	Manifest  manifest.PackageManifest `toml:"manifest"`
	Files     []recipeFile             `toml:"files"`
}

type recipeFile struct {
	Input               string   `toml:"input"`
	AlsoFrom            []string `toml:"also_from"`
	Source              string   `toml:"source"`
	Target              string   `toml:"target"`
	preserveDirectories bool
}

func (spec CreatorRelease) RecipeInputDir() string {
	if spec.recipeMaterials == nil {
		return ""
	}
	return filepath.Join(spec.base, "inputs")
}

// LoadCreatorRecipe creates private, temporary inputs for the existing packer.
// The caller owns cleanup after a successful return.
func LoadCreatorRecipe(filename, inputDir string, opts RecipeOptions) (CreatorRelease, func(), error) {
	var spec CreatorRelease
	filename, err := filepath.Abs(filename)
	if err != nil {
		return spec, nil, err
	}
	recipe, err := readCreatorRecipe(filename)
	if err != nil {
		return spec, nil, err
	}
	recipeDir := filepath.Dir(filename)
	inputDir, err = filepath.Abs(inputDir)
	if err != nil {
		return spec, nil, err
	}
	if err := recipe.releaseSpec(&spec, recipeDir, inputDir, opts); err != nil {
		return spec, nil, err
	}
	previous, err := recipe.previousPackages(opts.PreviousRelease, &spec)
	if err != nil {
		return spec, nil, err
	}
	workspace, err := os.MkdirTemp("", "mtmod-creator-")
	if err != nil {
		return spec, nil, err
	}
	cleanup := func() { os.RemoveAll(workspace) }
	spec.base = workspace
	spec.recipeMaterials = make(map[string]string)
	err = recipe.stage(&spec, recipeDir, inputDir, opts.InputExecutables, previous)
	if err == nil {
		err = spec.validate(spec.Output.Directory)
	}
	if err != nil {
		cleanup()
		return CreatorRelease{}, nil, err
	}
	return spec, cleanup, nil
}

func readCreatorRecipe(filename string) (creatorRecipe, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return creatorRecipe{}, err
	}
	var recipe creatorRecipe
	var header struct {
		Mod  map[string]any `toml:"mod"`
		Mods any            `toml:"mods"`
	}
	if err := toml.Unmarshal(data, &header); err != nil {
		return creatorRecipe{}, fmt.Errorf("creator recipe: %w", err)
	}
	if header.Mod != nil {
		return readDeclarativeRecipe(filename, data)
	}
	if header.Mods != nil {
		return readModListRecipe(filename, data)
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&recipe); err != nil {
		return creatorRecipe{}, fmt.Errorf("creator recipe: %w", err)
	}
	if recipe.Schema != creatorRecipeSchema || len(recipe.Packages) == 0 {
		return creatorRecipe{}, fmt.Errorf("expected a %s recipe with at least one package", creatorRecipeSchema)
	}
	return recipe, nil
}

type RecipeHistory struct {
	Repository string
	TagPrefix  string
	Version    string
	// PackageID and PackagePath are set for a recipe with one declarative mod.
	// Its previous release is the one that last carried it. A recipe with
	// several is one product, compared with its previous release as a whole.
	PackageID   string
	PackagePath string
	// Mods are the declarative mods.
	Mods []RecipeMod
}

// RecipeMod is where one declarative mod is released and built from.
type RecipeMod struct {
	ID, PackagePath string
	// Folder is inside the build input; empty for the only mod of a [mod] recipe.
	Folder string
}

// LoadRecipeHistory reads only the inputs needed to discover the previous
// release. It can run before the build.
func LoadRecipeHistory(filename, version string) (RecipeHistory, error) {
	recipe, err := readCreatorRecipe(filename)
	if err != nil {
		return RecipeHistory{}, err
	}
	var spec CreatorRelease
	if err := recipe.releaseIdentity(&spec, version); err != nil {
		return RecipeHistory{}, err
	}
	history := RecipeHistory{Repository: spec.Release.Repository, TagPrefix: fallback(recipe.Release.TagPrefix, "v"), Version: spec.Release.Version}
	for i, mod := range recipe.mods {
		history.Mods = append(history.Mods, RecipeMod{ID: mod.Mod.ID, PackagePath: recipe.Packages[i].Path, Folder: strings.TrimSuffix(mod.prefix, "/")})
	}
	if len(recipe.mods) == 1 {
		history.PackageID, history.PackagePath = history.Mods[0].ID, history.Mods[0].PackagePath
	}
	return history, nil
}

func (r creatorRecipe) releaseIdentity(spec *CreatorRelease, version string) error {
	spec.Release.Repository = r.Release.Repository
	if !strings.HasPrefix(spec.Release.Repository, "https://") {
		spec.Release.Repository = "https://github.com/" + spec.Release.Repository
	}
	if !repositoryPattern.MatchString(spec.Release.Repository) || strings.HasSuffix(spec.Release.Repository, "/.") || strings.HasSuffix(spec.Release.Repository, "/..") {
		return fmt.Errorf("invalid release repository")
	}
	spec.Release.Version = fallback(version, r.Release.Version)
	if err := manifest.ValidateExactVersion(spec.Release.Version); err != nil {
		return err
	}
	return nil
}

func (r creatorRecipe) releaseSpec(spec *CreatorRelease, recipeDir, inputDir string, opts RecipeOptions) error {
	spec.Schema = "motortown/release/v1"
	spec.productVersion = opts.ProductVersion
	if err := r.releaseIdentity(spec, opts.Version); err != nil {
		return err
	}
	spec.Release.Tag = fallback(opts.Tag, fallback(r.Release.TagPrefix, "v")+spec.Release.Version)
	commit, err := CheckoutCommit(recipeDir)
	if err != nil && opts.Commit == "" {
		return fmt.Errorf("cannot determine checkout revision; pass --commit with the source commit: %w", err)
	}
	if opts.Commit != "" && commit != "" && opts.Commit != commit {
		return fmt.Errorf("requested commit differs from the checked-out HEAD")
	}
	spec.Release.Commit = fallback(opts.Commit, commit)
	if !commitPattern.MatchString(spec.Release.Commit) {
		return fmt.Errorf("expected a full source commit hash")
	}
	spec.Release.SourceSnapshot = spec.Release.Commit
	spec.Output.Directory = filepath.Join(inputDir, "release")
	if opts.OutputDir != "" {
		spec.Output.Directory, err = filepath.Abs(opts.OutputDir)
		if err != nil {
			return err
		}
	}
	if spec.Output.Directory == inputDir {
		return fmt.Errorf("release output must differ from bundle input")
	}
	spec.Bundle.VT = fallback(opts.VT, r.Bundle.VT)
	return nil
}

func fallback(value, defaultValue string) string {
	if value == "" {
		return defaultValue
	}
	return value
}

func (r creatorRecipe) previousPackages(directory string, spec *CreatorRelease) (map[string]manifest.PackageManifest, error) {
	if directory == "" {
		return nil, nil
	}
	verified, err := Verify(filepath.Join(directory, RootName))
	if err != nil {
		return nil, fmt.Errorf("previous release: %w", err)
	}
	if !strings.EqualFold(verified.Root.Repository, spec.Release.Repository) {
		return nil, fmt.Errorf("previous release belongs to a different repository")
	}
	r.reuseStableVersion(spec, verified.Root)
	version := spec.Release.Version
	candidate, err := semver.StrictNewVersion(version)
	if err != nil {
		return nil, err
	}
	for _, artifact := range verified.Root.Artifacts {
		baseline, err := semver.StrictNewVersion(artifact.Version)
		if err != nil {
			return nil, err
		}
		if candidate.LessThan(baseline) {
			return nil, fmt.Errorf("candidate version %s predates the published package %s", version, baseline)
		}
	}
	byPath := make(map[string]manifest.PackageManifest)
	spec.previousArchives = make(map[string]string)
	for i, artifact := range verified.Root.Artifacts {
		if _, exists := byPath[artifact.PackagePath]; exists {
			return nil, fmt.Errorf("duplicate previous package path %q", artifact.PackagePath)
		}
		byPath[artifact.PackagePath] = verified.Packages[i]
		spec.previousArchives[artifact.PackagePath] = filepath.Join(directory, artifact.Asset)
	}
	return byPath, nil
}

// reuseStableVersion lets a product RC carry a mod that did not change since
// its stable release. The package is built under the published stable version,
// and prepare then requires its content to equal the published archive.
func (r creatorRecipe) reuseStableVersion(spec *CreatorRelease, previous manifest.ReleaseRoot) {
	stable, channel, ok := strings.Cut(spec.Release.Version, "-")
	if len(r.mods) != 1 || spec.productVersion == "" || !ok || !rcChannel.MatchString(channel) {
		return
	}
	for _, artifact := range previous.Artifacts {
		if artifact.PackagePath == r.Packages[0].Path && artifact.PackageID == r.Packages[0].Manifest.ID && artifact.Version == stable {
			spec.unchangedSince = &unchangedPackage{candidate: spec.Release.Version, tag: previous.Tag}
			spec.Release.Version = stable
			return
		}
	}
}

func (r creatorRecipe) stage(spec *CreatorRelease, recipeDir, inputDir string, executableInputs map[string]bool, previous map[string]manifest.PackageManifest) error {
	ids := make(map[string]string)
	seenIDs := make(map[string]bool)
	for _, pkg := range r.Packages {
		if err := archive.ValidatePath(pkg.Path); err != nil {
			return err
		}
		if pkg.Manifest.ID == "" || seenIDs[pkg.Manifest.ID] || ids[pkg.Path] != "" {
			return fmt.Errorf("missing or duplicate package ID or path: %q, %q", pkg.Manifest.ID, pkg.Path)
		}
		ids[pkg.Path], seenIDs[pkg.Manifest.ID] = pkg.Manifest.ID, true
	}
	inputs, err := openRecipeInputs(recipeDir, inputDir, spec.base, spec.Output.Directory, spec.recipeMaterials)
	if err != nil {
		return err
	}
	defer inputs.close()
	inputs.executables = executableInputs
	for i, pkg := range r.Packages {
		root := filepath.Join(spec.RecipeInputDir(), fmt.Sprint(i))
		if err := os.MkdirAll(root, 0700); err != nil {
			return err
		}
		executables, err := inputs.stageFiles(pkg.Files, root)
		if err != nil {
			return fmt.Errorf("package %s: %w", pkg.Path, err)
		}
		if len(r.mods) > 0 {
			if err := r.mods[i].stage(root, spec.Release.Version, inputs); err != nil {
				return fmt.Errorf("package %s: %w", pkg.Path, err)
			}
		}
		m, err := r.packageManifest(pkg, spec.Release.Version, root, ids)
		if err != nil {
			return fmt.Errorf("package %s: %w", pkg.Path, err)
		}
		artifact := ArtifactSpec{SourceRoot: root, ManifestPath: "mod.toml", PackagePath: pkg.Path,
			Asset: strings.ReplaceAll(pkg.Path, "/", "-") + ".zip", Executables: executables}
		artifact.PackageManifest = filepath.Join(spec.base, fmt.Sprintf("package-%d.toml", i))
		if err := writeRecipeManifest(artifact.PackageManifest, m); err != nil {
			return err
		}
		if prior, ok := previous[pkg.Path]; ok {
			if prior.ID != m.ID {
				return fmt.Errorf("previous package at %q has a different identity", pkg.Path)
			}
			artifact.Previous = filepath.Join(spec.base, fmt.Sprintf("previous-%d.toml", i))
			if err := writeRecipeManifest(artifact.Previous, prior); err != nil {
				return err
			}
		} else {
			for path, prior := range previous {
				if prior.ID == m.ID {
					return fmt.Errorf("previous package %s moved from %q to %q", m.ID, path, pkg.Path)
				}
			}
		}
		spec.Artifacts = append(spec.Artifacts, artifact)
	}
	return inputs.checkUsed(r.IgnoreMembers)
}

func (r creatorRecipe) packageManifest(pkg recipePackage, version, root string, ids map[string]string) (manifest.PackageManifest, error) {
	m := pkg.Manifest
	if m.Schema != "" && m.Schema != "motortown/package/v1" || m.Version != "" && m.Version != version {
		return m, fmt.Errorf("package manifest schema or version conflicts with the release")
	}
	m.Schema, m.Version = "motortown/package/v1", version
	m.License = fallback(m.License, r.Defaults.License)
	m.Engine.Game = fallback(m.Engine.Game, fallback(r.Defaults.Engine.Game, "MotorTown"))
	m.Engine.Loader = fallback(m.Engine.Loader, r.Defaults.Engine.Loader)
	m.Engine.LoaderVersion = fallback(m.Engine.LoaderVersion, r.Defaults.Engine.LoaderVersion)
	if m.Engine.Platforms == nil {
		m.Engine.Platforms = r.Defaults.Engine.Platforms
	}
	if m.NeverStarts() {
		return m, fmt.Errorf("%s %s", m.ID, hostruntime.MissingRequirement())
	}
	if m.Dependencies == nil {
		m.Dependencies = make(map[string]string)
	}
	for _, path := range pkg.DependsOn {
		id := ids[path]
		if id == "" || m.Dependencies[id] != "" {
			return m, fmt.Errorf("unknown or duplicate dependency %q", path)
		}
		m.Dependencies[id] = version
	}
	if schema := m.Config.Schema; schema != "" {
		if err := archive.ValidatePath(schema); err != nil {
			return m, err
		}
		info, err := archive.Digest(filepath.Join(root, filepath.FromSlash(schema)))
		if err != nil {
			return m, err
		}
		if m.Config.SchemaSHA256 != "" && m.Config.SchemaSHA256 != info.SHA256 {
			return m, fmt.Errorf("config schema differs from declared hash")
		}
		m.Config.SchemaSHA256 = info.SHA256
	}
	return m, nil
}

func writeRecipeManifest(filename string, m manifest.PackageManifest) error {
	data, err := manifest.CanonicalPackage(m)
	if err != nil {
		return err
	}
	return os.WriteFile(filename, data, 0600)
}
