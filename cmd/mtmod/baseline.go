package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func baselineCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("release baseline", flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("file", "creator-release.toml", "creator release recipe")
	output := flags.String("output", "", "new directory for the verified previous release")
	version := flags.String("version", "", "override the candidate release version")
	keyringPath := flags.String("keyring", "", "trusted publisher keyring")
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(positional) != 0 || *output == "" {
		return fmt.Errorf("usage: mtmod release baseline --output NEW_DIRECTORY [--file RECIPE] [--version VERSION] [--keyring FILE]")
	}
	tag, err := fetchRecipeBaseline(ctx, *filename, *version, *keyringPath, *output)
	if err != nil {
		return err
	}
	if tag == "" {
		_, err = fmt.Fprintln(out, "No earlier published release")
	} else {
		_, err = fmt.Fprintf(out, "Verified previous release %s in %s\n", tag, *output)
	}
	return err
}

func fetchRecipeBaseline(ctx context.Context, filename, version, keyringPath, output string) (string, error) {
	if keyringPath == "" {
		keyringPath = os.Getenv("MTMOD_TRUSTED_KEYRING")
	}
	history, err := release.LoadRecipeHistory(filename, version, keyringPath)
	if err != nil {
		return "", err
	}
	client := github.Client{Keyring: history.Keyring}
	if history.PackageID != "" {
		return client.FetchPackageBaseline(ctx, history.Repository, history.Version, history.PackageID, history.PackagePath, output)
	}
	return client.FetchBaseline(ctx, history.Repository, history.TagPrefix, history.Version, output)
}
