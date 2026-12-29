package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

const creatorRecipeTemplate = `schema = "motortown/creator/v1"

[release]
repository = %q
version = %q

[bundle]
sign = "if-key"
vt = "off"

[[packages]]
path = %q

[packages.manifest]
id = %q

# Bundle the finished input directory. Set the installation target for your mod.
[[packages.files]]
input = "."
source = "."
target = "payload"

[[packages.manifest.managed_paths]]
source = "payload"
target = %q
strategy = "directory"
`

func releaseInit(args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("release init", flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("file", "creator-release.toml", "new creator recipe")
	id := flags.String("package-id", "", "package ID")
	repo := flags.String("repository", "", "GitHub owner/repository or HTTPS URL")
	version := flags.String("version", "0.1.0", "exact package and release version")
	target := flags.String("target", "", "server directory to own (defaults to the package ID)")
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(positional) != 0 || *id == "" || *repo == "" {
		return errors.New("usage: mtmod release init --package-id ID --repository OWNER/REPO [--target SERVER/PATH]")
	}
	repository := strings.TrimPrefix(*repo, "https://github.com/")
	if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*/[a-zA-Z0-9][a-zA-Z0-9._-]*$`).MatchString(repository) {
		return fmt.Errorf("invalid GitHub repository %q", *repo)
	}
	if *target == "" {
		*target = *id
	}
	pkg := manifest.PackageManifest{
		Schema: "motortown/package/v1", ID: *id, Version: *version,
		Engine:       manifest.Engine{Game: "MotorTown"},
		ManagedPaths: []manifest.ManagedPath{{Source: "payload", Target: *target, Strategy: "directory"}},
	}
	if _, err := manifest.CanonicalPackage(pkg); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*filename), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(*filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, creatorRecipeTemplate, "https://github.com/"+repository, *version, *id, *id, *target)
	if err := errors.Join(err, f.Close()); err != nil {
		os.Remove(*filename)
		return err
	}
	_, err = fmt.Fprintf(out, "Created %s. Put finished files in dist/ and run mtmod bundle ./dist.\n", *filename)
	return err
}
