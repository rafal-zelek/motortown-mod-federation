package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
)

func publishCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("publish", flag.ContinueOnError)
	flags.SetOutput(stderr)
	to := flags.String("to", "", "publication service (github)")
	create := flags.Bool("create-release", false, "create a standalone GitHub Release if absent")
	makeLatest := flags.Bool("make-latest", true, "allow this release to become the repository's latest release")
	trust := trustFlag(flags)
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || *to != "github" {
		return fmt.Errorf("usage: mtmod publish RELEASE_DIR --to github [--create-release] [--make-latest=false] [--trusted-root FILE]")
	}
	client := &github.Client{Trust: trust(), NeverLatest: !*makeLatest}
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
