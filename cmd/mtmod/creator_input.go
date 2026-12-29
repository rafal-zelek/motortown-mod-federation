package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func recipeFlags(flags *flag.FlagSet) *release.RecipeOptions {
	return recipeFlagsWithPrevious(flags, "directory of the previous signed release")
}

func recipeFlagsWithPrevious(flags *flag.FlagSet, previousHelp string) *release.RecipeOptions {
	opts := new(release.RecipeOptions)
	flags.StringVar(&opts.Version, "version", "", "override the recipe release version")
	flags.StringVar(&opts.Tag, "tag", "", "override the release tag")
	flags.StringVar(&opts.Commit, "commit", "", "immutable source revision (default: checked-out HEAD)")
	flags.StringVar(&opts.Keyring, "keyring", "", "trusted publisher keyring")
	flags.StringVar(&opts.PreviousRelease, "previous-release", "", previousHelp)
	flags.StringVar(&opts.VT, "vt", "", "override the recipe VirusTotal policy")
	return opts
}

func creatorSchema(filename string) (string, error) {
	var header struct {
		Schema string
		Mod    map[string]any `toml:"mod"`
	}
	raw, err := os.ReadFile(filename)
	if err != nil {
		return "", err
	}
	if err := toml.Unmarshal(raw, &header); err != nil {
		return "", err
	}
	if header.Mod != nil {
		return "motortown/creator/v1", nil
	}
	return header.Schema, nil
}

func loadCreatorInput(filename, input string, opts *release.RecipeOptions) (release.CreatorRelease, func(), error) {
	schema, err := creatorSchema(filename)
	if errors.Is(err, os.ErrNotExist) {
		return release.CreatorRelease{}, nil, fmt.Errorf("%w; initialize a recipe with mtmod release init --package-id ID", err)
	}
	if err != nil {
		return release.CreatorRelease{}, nil, err
	}
	if schema == "motortown/creator/v1" {
		if opts.Keyring == "" {
			opts.Keyring = os.Getenv("MTMOD_TRUSTED_KEYRING")
		}
		return release.LoadCreatorRecipe(filename, input, *opts)
	}
	if opts.Version != "" || opts.Tag != "" || opts.Commit != "" || opts.Keyring != "" || opts.PreviousRelease != "" || opts.VT != "" {
		return release.CreatorRelease{}, nil, fmt.Errorf("recipe overrides require schema motortown/creator/v1")
	}
	spec, err := release.LoadSpec(filename)
	return spec, func() {}, err
}
