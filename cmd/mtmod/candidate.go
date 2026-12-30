package main

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func fetchCandidateInput(ctx context.Context, filename, tag string, opts *release.RecipeOptions, client *github.Client) (string, func(), error) {
	base, err := semver.StrictNewVersion(opts.ProductVersion)
	if err != nil || base.Prerelease() != "" || base.Metadata() != "" {
		return "", nil, fmt.Errorf("--from-candidate requires a stable product --tag")
	}
	candidate, err := semver.StrictNewVersion(strings.TrimPrefix(tag, "v"))
	if err != nil || tag != "v"+candidate.String() || candidate.Prerelease() == "" || candidate.Metadata() != "" ||
		candidate.Major() != base.Major() || candidate.Minor() != base.Minor() || candidate.Patch() != base.Patch() ||
		!strings.HasPrefix(candidate.Prerelease(), "rc.") {
		return "", nil, fmt.Errorf("candidate tag %q must be an RC of %s", tag, opts.Tag)
	}
	history, err := release.LoadRecipeHistory(filename, opts.Version)
	if err != nil {
		return "", nil, err
	}
	if len(history.Mods) == 0 {
		return "", nil, fmt.Errorf("--from-candidate requires a declarative [mod] or [[mods]] recipe")
	}
	commit, err := release.CheckoutCommit(filepath.Dir(filename))
	if err != nil {
		return "", nil, err
	}
	if opts.Commit != "" && !strings.EqualFold(opts.Commit, commit) {
		return "", nil, fmt.Errorf("requested commit differs from checked-out HEAD")
	}
	if err := release.RequireCommittedRecipe(filename); err != nil {
		return "", nil, err
	}
	temp, err := os.MkdirTemp("", "mtmod-candidate-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(temp) }
	directory := filepath.Join(temp, "release")
	verified, err := client.FetchRelease(ctx, history.Repository, tag, directory)
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("fetch candidate: %w", err)
	}
	if !strings.EqualFold(verified.Root.Commit, commit) || verified.Root.Release != candidate.String() {
		cleanup()
		return "", nil, fmt.Errorf("candidate release version or commit differs from the requested stable release")
	}
	input := filepath.Join(temp, "input")
	if history.Mods[0].Folder != "" {
		if err := os.Mkdir(input, 0755); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	packageCore, err := semver.StrictNewVersion(opts.Version)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	executables := make(map[string]bool)
	for _, mod := range history.Mods {
		artifact, found, err := release.ExtractCandidateInput(directory, verified, mod.PackagePath, mod.ID, filepath.Join(input, mod.Folder))
		if err != nil {
			cleanup()
			return "", nil, err
		}
		for name := range found {
			executables[path.Join(mod.Folder, name)] = true
		}
		if len(history.Mods) == 1 && artifact.Version == packageCore.String() {
			// The RC reused an unchanged stable package. Promote those exact bytes
			// unless the caller selected another baseline.
			if opts.PreviousRelease == "" {
				opts.PreviousRelease = directory
			}
		} else if artifact.Version != packageCore.String()+"-"+candidate.Prerelease() {
			cleanup()
			return "", nil, fmt.Errorf("candidate package %s version %s does not match expected %s-%s", mod.ID, artifact.Version, packageCore, candidate.Prerelease())
		}
	}
	opts.InputExecutables = executables
	return input, cleanup, nil
}
