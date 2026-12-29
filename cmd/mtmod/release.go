package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

type evidenceRefs []string

func (e *evidenceRefs) String() string { return fmt.Sprint([]string(*e)) }
func (e *evidenceRefs) Set(value string) error {
	*e = append(*e, value)
	return nil
}

func releaseCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mtmod release <init|baseline|validate|inspect|build|sign|verify|diff|registry-entry|attest|ack>")
	}
	command := args[0]
	if command == "baseline" {
		return baselineCommand(ctx, args[1:], out, stderr)
	}
	if command == "init" {
		return releaseInit(args[1:], out, stderr)
	}
	if command == "compatibility" {
		return compatibilityCommand(args[1:], out, stderr)
	}
	flags := flag.NewFlagSet("release "+command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	specPath := flags.String("file", "creator-release.toml", "creator release spec")
	output := flags.String("output", "", "release output directory")
	directory := flags.String("directory", "", "directory containing release artifacts")
	var previous, keyFile, keyringPath, oldPath, newPath, finding, claim, rationale string
	var recipe *release.RecipeOptions
	var input string
	var virustotal bool
	var evidence evidenceRefs
	switch command {
	case "validate", "build":
		recipe = recipeFlags(flags)
		flags.StringVar(&input, "input", "dist", "directory of finished build inputs")
		flags.StringVar(&previous, "previous", "", "previous package manifest")
	case "sign":
		recipe = recipeFlags(flags)
		flags.StringVar(&input, "input", "dist", "directory of finished build inputs")
		flags.StringVar(&keyFile, "key-file", "", "external Ed25519 signing key")
	case "verify":
		flags.StringVar(&keyringPath, "keyring", "", "trusted keyring path")
	case "diff":
		flags.StringVar(&keyringPath, "keyring", "", "trusted keyring path")
		flags.StringVar(&oldPath, "old", "", "old release-manifest.json")
		flags.StringVar(&newPath, "new", "", "new release-manifest.json")
	case "attest":
		flags.BoolVar(&virustotal, "virustotal", false, "collect a VirusTotal publisher snapshot")
	case "ack":
		flags.StringVar(&finding, "finding", "", "finding fingerprint")
		flags.StringVar(&claim, "claim", "", "publisher claim")
		flags.StringVar(&rationale, "rationale-file", "", "publisher rationale text file")
		flags.Var(&evidence, "evidence", "repeatable evidence reference")
	case "registry-entry", "inspect":
	default:
		return fmt.Errorf("unknown release command %q", command)
	}
	positional, err := parse(flags, args[1:])
	if err != nil {
		return err
	}
	if len(positional) != 0 {
		return fmt.Errorf("unexpected positional arguments to release %s", command)
	}
	if keyringPath == "" {
		keyringPath = os.Getenv("MTMOD_TRUSTED_KEYRING")
	}
	if command == "diff" {
		if oldPath == "" || newPath == "" || keyringPath == "" {
			return fmt.Errorf("release diff requires --old, --new and a trusted --keyring")
		}
		keyring, err := signing.LoadKeyring(keyringPath)
		if err != nil {
			return err
		}
		result, err := release.Diff(oldPath, newPath, keyring)
		if err != nil {
			return err
		}
		return showJSON(out, result)
	}
	var spec release.CreatorRelease
	needsSpec := command == "build" || command == "validate"
	explicitSpec := flags.Lookup("file").Value.String() != flags.Lookup("file").DefValue
	if needsSpec || explicitSpec || command == "sign" || (*directory == "" && *output == "") {
		schema, readErr := creatorSchema(*specPath)
		if readErr != nil && (needsSpec || explicitSpec || !os.IsNotExist(readErr)) {
			return readErr
		}
		if readErr == nil {
			if schema == "motortown/creator/v1" && recipe == nil {
				// Commands working on finished outputs do not require the input build.
				spec.Output.Directory = filepath.Join("dist", "release")
			} else {
				if recipe == nil {
					recipe = new(release.RecipeOptions)
				}
				recipe.KeyFile = keyFile
				recipe.OutputDir = *output
				var cleanup func()
				spec, cleanup, err = loadCreatorInput(*specPath, input, recipe)
				if err != nil {
					return err
				}
				defer cleanup()
				if spec.RecipeInputDir() != "" && previous != "" {
					return fmt.Errorf("use --previous-release for a creator recipe")
				}
			}
		}
	}
	path := spec.OutputDirectory("", *output)
	if *directory != "" {
		path = *directory
	}
	switch command {
	case "validate":
		root, err := release.Validate(spec, release.BundleOptions{OutputDir: path, Previous: previous})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%s release valid (%d assets)\n", root.Tag, len(root.Artifacts))
		return err
	case "build":
		result, err := release.Build(spec, release.BundleOptions{OutputDir: path, Previous: previous})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, result.ReleaseRootPath)
		return err
	case "inspect":
		root, err := release.Inspect(path)
		if os.IsNotExist(err) && *directory == "" {
			root, err = release.Validate(spec, release.BundleOptions{OutputDir: path})
		}
		if err != nil {
			return err
		}
		return showJSON(out, root)
	case "sign":
		return release.Sign(path, spec, keyFile)
	case "verify":
		if keyringPath == "" {
			return fmt.Errorf("release verify requires a trusted --keyring")
		}
		keyring, err := signing.LoadKeyring(keyringPath)
		if err != nil {
			return err
		}
		result, err := release.Verify(filepath.Join(path, release.RootName), keyring)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "PASS %s %s (%d packages)\n", result.Root.Repository, result.Root.Tag, len(result.Packages))
		return err
	case "registry-entry":
		entry, err := release.RegistryEntry(path)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(entry))
		return err
	case "attest":
		if !virustotal {
			return fmt.Errorf("release attest requires --virustotal")
		}
		status, err := release.Attest(ctx, path)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "vt_status=%s\n", status)
		return err
	case "ack":
		if finding == "" || claim == "" || rationale == "" {
			return fmt.Errorf("release ack requires --finding, --claim and --rationale-file")
		}
		body, err := os.ReadFile(rationale)
		if err != nil {
			return err
		}
		return release.Ack(path, finding, claim, string(body), evidence)
	}
	return nil
}
