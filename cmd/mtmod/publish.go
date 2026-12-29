package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

func publishCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("publish", flag.ContinueOnError)
	flags.SetOutput(stderr)
	to := flags.String("to", "", "publication service (github)")
	create := flags.Bool("create-release", false, "create a standalone GitHub Release if absent")
	keyringPath := flags.String("keyring", "", "trusted publisher keyring")
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || *to != "github" {
		return fmt.Errorf("usage: mtmod publish RELEASE_DIR --to github [--keyring FILE] [--create-release]")
	}
	if *keyringPath == "" {
		*keyringPath = os.Getenv("MTMOD_TRUSTED_KEYRING")
	}
	var keyring *signing.Keyring
	if *keyringPath == "" {
		if _, statErr := os.Stat("creator-release.toml"); statErr == nil {
			root, inspectErr := release.Inspect(positional[0])
			if inspectErr != nil {
				return inspectErr
			}
			history, historyErr := release.LoadRecipeHistory("creator-release.toml", root.Release, "")
			if historyErr != nil {
				return fmt.Errorf("load creator recipe trust policy: %w", historyErr)
			}
			if history.Repository != root.Repository {
				return fmt.Errorf("creator recipe repository differs from release")
			}
			keyring = history.Keyring
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
	}
	if keyring == nil {
		if *keyringPath == "" {
			*keyringPath = "keyring.json"
		}
		keyring, err = signing.LoadKeyring(*keyringPath)
		if err != nil {
			return fmt.Errorf("load trusted publisher keyring %s: %w", *keyringPath, err)
		}
	}
	client := &github.Client{Keyring: keyring}
	publish := client.Publish
	if *create {
		publish = client.PublishCreatingRelease
	}
	result, err := publish(ctx, positional[0])
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s %s %s sha256:%s\n", result.Status, result.Tag, github.EnvelopeName, result.SHA256)
	return err
}
