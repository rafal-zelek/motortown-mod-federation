package release

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

var rcChannel = regexp.MustCompile(`^rc\.(0|[1-9][0-9]*)$`)

// ResolveRecipeChannel binds product release identity separately from package version.
func ResolveRecipeChannel(filename string, opts *RecipeOptions) error {
	recipe, err := readCreatorRecipe(filename)
	if err != nil {
		return err
	}
	if len(recipe.mods) == 0 {
		if opts.Snapshot {
			return fmt.Errorf("--snapshot requires a declarative [mod] or [[mods]] recipe")
		}
		return nil
	}
	if opts.Snapshot && opts.Tag != "" {
		return fmt.Errorf("--snapshot and --tag cannot be combined")
	}
	base := fallback(opts.Version, recipe.Release.Version)
	v, err := semver.StrictNewVersion(base)
	if err != nil || v.Prerelease() != "" || v.Metadata() != "" {
		return fmt.Errorf("mod version must be a stable exact SemVer before applying a release channel")
	}
	if opts.Snapshot {
		commit, err := CheckoutCommit(filepath.Dir(filename))
		if err != nil && opts.Commit == "" {
			return fmt.Errorf("cannot determine checkout revision; pass --commit: %w", err)
		}
		if opts.Commit != "" && commit != "" && !strings.EqualFold(opts.Commit, commit) {
			return fmt.Errorf("requested commit differs from checked-out HEAD")
		}
		commit = fallback(opts.Commit, commit)
		if !commitPattern.MatchString(commit) {
			return fmt.Errorf("expected a full source commit hash")
		}
		commit = strings.ToLower(commit)
		opts.Commit = commit
		opts.Version = base + "-snapshot.g" + commit
		opts.ProductVersion = opts.Version
		opts.Tag = "ci-" + commit
		return nil
	}
	if opts.Tag == "" {
		opts.Version = base
		opts.ProductVersion = base
		return nil
	}
	product, err := semver.StrictNewVersion(strings.TrimPrefix(opts.Tag, "v"))
	if err != nil || opts.Tag != "v"+product.String() {
		return fmt.Errorf("--tag must be v followed by an exact SemVer")
	}
	if product.Metadata() != "" {
		return fmt.Errorf("--tag must not contain build metadata")
	}
	if product.Prerelease() != "" {
		if !rcChannel.MatchString(product.Prerelease()) {
			return fmt.Errorf("--tag prerelease must use rc.N")
		}
		base += "-" + product.Prerelease()
	}
	opts.Version, opts.ProductVersion = base, product.String()
	return nil
}
