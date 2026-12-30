package release

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

// DevPackage is a package of an author's working copy. Nothing attests it.
type DevPackage struct {
	Manifest manifest.PackageManifest
	Artifact manifest.ReleaseArtifact
	Archive  []byte
}

// PackDev builds the packages of a creator recipe from the finished files in
// inputDir, as mtmod bundle does, and keeps them in memory. Their version ends in
// -dev. It never contacts VirusTotal and needs no Git commit.
func PackDev(ctx context.Context, recipe, inputDir string) ([]DevPackage, error) {
	history, err := LoadRecipeHistory(recipe, "")
	if err != nil {
		return nil, err
	}
	version, _, _ := strings.Cut(history.Version, "+")
	options := RecipeOptions{Version: version + "-dev", VT: "off"}
	if options.Commit, err = CheckoutCommit(filepath.Dir(recipe)); err != nil {
		// The commit only goes into metadata that is thrown away.
		options.Commit = strings.Repeat("0", 40)
	}
	work, err := os.MkdirTemp("", "mtmod-dev-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	options.OutputDir = filepath.Join(work, "release")
	spec, cleanup, err := LoadCreatorRecipe(recipe, inputDir, options)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	built, err := Bundle(ctx, spec.RecipeInputDir(), spec, BundleOptions{OutputDir: options.OutputDir})
	if err != nil {
		return nil, err
	}
	verified, err := Verify(built.ReleaseRootPath)
	if err != nil {
		return nil, err
	}
	packages := make([]DevPackage, len(verified.Packages))
	for i, artifact := range verified.Root.Artifacts {
		data, err := os.ReadFile(filepath.Join(options.OutputDir, artifact.Asset))
		if err != nil {
			return nil, err
		}
		packages[i] = DevPackage{verified.Packages[i], artifact, data}
	}
	return packages, nil
}
