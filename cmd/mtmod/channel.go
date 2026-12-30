package main

import (
	"fmt"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func resolveBundleChannel(filename string, opts *release.RecipeOptions) error {
	schema, err := creatorSchema(filename)
	if err != nil {
		return err
	}
	if schema != "motortown/creator/v1" {
		if opts.Snapshot {
			return fmt.Errorf("--snapshot requires a declarative [mod] or [[mods]] recipe")
		}
		return nil
	}
	return release.ResolveRecipeChannel(filename, opts)
}
