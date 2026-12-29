package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func baselineCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("release baseline", flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("file", "creator-release.toml", "creator release recipe")
	output := flags.String("output", "", "new directory for the verified previous release")
	version := flags.String("version", "", "override the candidate release version")
	trust := trustFlag(flags)
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(positional) != 0 || *output == "" {
		return fmt.Errorf("usage: mtmod release baseline --output NEW_DIRECTORY [--file RECIPE] [--version VERSION] [--trusted-root FILE]")
	}
	tag, err := fetchRecipeBaseline(ctx, *filename, *version, *output, trust())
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

// trustFlag adds --trusted-root. The result verifies attestations with Sigstore's
// current trusted root, or with the given file.
func trustFlag(flags *flag.FlagSet) func() *attest.Verifier {
	name := flags.String("trusted-root", "", "Sigstore trusted root to use instead of the current one")
	return func() *attest.Verifier { return attest.NewVerifier(attest.Roots{Override: *name}) }
}

func fetchRecipeBaseline(ctx context.Context, filename, version, output string, trust *attest.Verifier) (string, error) {
	history, err := release.LoadRecipeHistory(filename, version)
	if err != nil {
		return "", err
	}
	client := github.Client{Trust: trust}
	if history.PackageID != "" {
		return client.FetchPackageBaseline(ctx, history.Repository, history.Version, history.PackageID, history.PackagePath, output)
	}
	return client.FetchBaseline(ctx, history.Repository, history.TagPrefix, history.Version, output)
}
