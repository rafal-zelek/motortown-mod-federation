package release

import (
	"fmt"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/catalog"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// CatalogInput is what a recipe contributes to the mod catalog.
type CatalogInput struct {
	// Mods name the final release, also when a pre-release was asked for.
	Mods []catalog.Source
	// Prerelease is the version or tag that made this a pre-release, if it is one.
	Prerelease string
	// DefaultTag is the final tag when none is given.
	DefaultTag, Tag string
	// Repository is the GitHub address that the release belongs to.
	Repository string
}

// LoadCatalogInput reads the mods of a recipe. version and tag override what
// the recipe says, as for bundle.
func LoadCatalogInput(filename, version, tag string) (CatalogInput, error) {
	var input CatalogInput
	recipe, err := readCreatorRecipe(filename)
	if err != nil {
		return input, err
	}
	input.Repository = recipe.Release.Repository
	if !strings.HasPrefix(input.Repository, "https://") {
		input.Repository = "https://github.com/" + input.Repository
	}
	prefix := fallback(recipe.Release.TagPrefix, "v")
	exact := fallback(version, recipe.Release.Version)
	parsed, err := semver.StrictNewVersion(exact)
	if err != nil || parsed.Metadata() != "" {
		return input, fmt.Errorf("release version %q: expected X.Y.Z", exact)
	}
	if parsed.Prerelease() != "" {
		input.Prerelease = exact
	}
	final := fmt.Sprintf("%d.%d.%d", parsed.Major(), parsed.Minor(), parsed.Patch())
	input.DefaultTag = prefix + final
	input.Tag = input.DefaultTag
	if tag != "" {
		raw, ok := strings.CutPrefix(tag, prefix)
		product, err := semver.StrictNewVersion(raw)
		if !ok || err != nil || product.Metadata() != "" {
			return input, fmt.Errorf("--tag must be %s followed by an exact SemVer", prefix)
		}
		if product.Prerelease() != "" {
			input.Prerelease = tag
		}
		input.Tag = fmt.Sprintf("%s%d.%d.%d", prefix, product.Major(), product.Minor(), product.Patch())
	}
	for i, pkg := range recipe.Packages {
		source := catalog.Source{
			ID: pkg.Manifest.ID, Target: catalog.Dedicated, TestedBuilds: pkg.Manifest.TestedBuilds,
			Release: catalog.Release{Version: final, Tag: input.Tag, Asset: catalog.AssetName},
		}
		targets := pkg.Manifest.Targets
		if len(recipe.mods) > 0 {
			source.Name, targets = recipe.mods[i].Mod.Name, recipe.mods[i].targets
		}
		for _, target := range targets {
			if target == manifest.Client {
				source.Target = catalog.Client
			}
		}
		input.Mods = append(input.Mods, source)
	}
	return input, nil
}

// RepositoryOwner is the GitHub owner of the origin remote of the checkout that
// holds dir, or empty without one.
func RepositoryOwner(dir string) string {
	repository, err := inferRecipeRepository(dir)
	if err != nil {
		return ""
	}
	owner, _, _ := strings.Cut(strings.TrimPrefix(repository, "https://github.com/"), "/")
	return owner
}

// RepositoryRoot is the root of the Git checkout that holds dir, or dir itself
// outside a checkout.
func RepositoryRoot(dir string) string {
	if root, _, err := lookupGitDir(dir); err == nil {
		return root
	}
	return dir
}
