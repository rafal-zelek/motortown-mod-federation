package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
	hostruntime "github.com/rafal-zelek/motortown-mod-federation/runtime"
)

const usage = "usage: mtmod <init|validate|pack|bundle|publish|release|catalog|compatibility|reload>"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	command, args := args[0], args[1:]
	switch command {
	case "help", "--help", "-h":
		_, err := fmt.Fprintln(out, usage)
		return err
	case "init", "validate", "pack":
		return packageCommand(command, args, out, stderr)
	case "bundle":
		return bundleCommand(ctx, args, out, stderr)
	case "publish":
		return publishCommand(ctx, args, out, stderr)
	case "release":
		return releaseCommand(ctx, args, out, stderr)
	case "catalog":
		return catalogCommand(ctx, args, out, stderr)
	case "reload":
		return reloadCommand(ctx, args, out, stderr)
	case "compatibility":
		return compatibilityCommand(args, out, stderr)
	default:
		return fmt.Errorf("unknown command %q\n%s", command, usage)
	}
}

func packageCommand(command string, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	switch command {
	case "init":
		id := flags.String("package-id", "", "package ID")
		dir := flags.String("directory", "package", "manifest directory")
		version := flags.String("version", "0.1.0", "exact package version")
		positional, err := parse(flags, args)
		if err != nil {
			return err
		}
		if *id == "" || len(positional) != 0 {
			return fmt.Errorf("usage: mtmod init --package-id ID [--directory DIR] [--version VERSION]")
		}
		pkg := manifest.PackageManifest{
			Schema: "motortown/package/v1", ID: *id, Version: *version, Engine: manifest.Engine{Game: "MotorTown"},
		}
		data, err := manifest.CanonicalPackage(pkg)
		if err != nil {
			return err
		}
		if _, err := manifest.ParsePackage(data); err != nil {
			return err
		}
		if err := os.MkdirAll(*dir, 0755); err != nil {
			return err
		}
		path := filepath.Join(*dir, "mod.toml")
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		_, err = file.Write(data)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, path)
		return err
	case "validate":
		root := flags.String("root", "", "built package directory")
		positional, err := parse(flags, args)
		if err != nil {
			return err
		}
		if len(positional) != 1 {
			return fmt.Errorf("usage: mtmod validate MANIFEST [--root DIR]")
		}
		pkg, err := readPackage(positional[0])
		if err != nil {
			return err
		}
		if pkg.NeverStarts() {
			return fmt.Errorf("%s %s", pkg.ID, hostruntime.MissingRequirement())
		}
		if *root != "" {
			dir, err := os.MkdirTemp("", "mtmod-validate-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(dir)
			if _, err := archive.Build(archive.PackSpec{Root: *root, ManifestFile: positional[0], Output: filepath.Join(dir, "package.zip")}); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintf(out, "%s@%s valid\n", pkg.ID, pkg.Version)
		return err
	case "pack":
		manifestFile := flags.String("manifest", "", "source package manifest")
		manifestPath := flags.String("manifest-path", "mod.toml", "embedded package manifest path")
		root := flags.String("root", "", "built package directory")
		output := flags.String("output", "", "output ZIP")
		asset := flags.String("asset", "", "declared release asset basename")
		repro := flags.Bool("repro-check", false, "build twice and verify identical bytes")
		var executables []string
		flags.Func("executable", "mark a package-relative payload path executable (repeatable)", func(value string) error {
			executables = append(executables, value)
			return nil
		})
		positional, err := parse(flags, args)
		if err != nil {
			return err
		}
		if *manifestFile == "" || *root == "" || *output == "" || len(positional) != 0 {
			return fmt.Errorf("usage: mtmod pack --manifest MANIFEST --root DIR --output ZIP [--repro-check] [--executable PATH]")
		}
		if !strings.HasSuffix(strings.ToLower(*output), ".zip") || (*asset != "" && filepath.Base(*output) != *asset) {
			return fmt.Errorf("output must be a ZIP matching the declared asset basename")
		}
		epoch, err := archive.Epoch()
		if err != nil {
			return err
		}
		spec := archive.PackSpec{Root: *root, ManifestFile: *manifestFile, ManifestPath: *manifestPath, Output: *output, Epoch: epoch, Executables: executables}
		if *repro {
			if err := archive.ReproCheck(spec); err != nil {
				return err
			}
		}
		info, err := archive.Build(spec)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%s  %s\n", info.SHA256, *output)
		return err
	default:
		return fmt.Errorf("unknown package command %q", command)
	}
}

type recipeBaselineFetcher func(ctx context.Context, filename, version, output string, trust *attest.Verifier) (string, error)

func bundleCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	return bundleWithBaseline(ctx, args, out, stderr, fetchRecipeBaseline)
}

func bundleWithBaseline(ctx context.Context, args []string, out, stderr io.Writer, fetch recipeBaselineFetcher) error {
	flags := flag.NewFlagSet("bundle", flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("file", "creator-release.toml", "creator release spec")
	output := flags.String("output", "", "release output directory")
	previous := flags.String("previous", "", "previous package manifest")
	trust := trustFlag(flags)
	recipe := recipeFlagsWithPrevious(flags, "previous release directory, or auto for GitHub discovery (use ./auto for a directory named auto)")
	flags.BoolVar(&recipe.Snapshot, "snapshot", false, "derive snapshot version and tag from the source commit")
	fromCandidate := flags.String("from-candidate", "", "verified published RC tag supplying the exact build inputs")
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if (len(positional) != 1 && *fromCandidate == "") || (len(positional) != 0 && *fromCandidate != "") {
		return fmt.Errorf("usage: mtmod bundle [DIR | --from-candidate RC_TAG] [--file SPEC] [--output DIR] [--previous-release auto|DIR]")
	}
	input := ""
	if len(positional) == 1 {
		input = positional[0]
	}
	options := release.BundleOptions{OutputDir: *output, Previous: *previous}
	recipe.OutputDir = *output
	if err := resolveBundleChannel(*filename, recipe); err != nil {
		return err
	}
	if *fromCandidate != "" {
		if recipe.Snapshot || recipe.Tag == "" {
			return fmt.Errorf("--from-candidate requires a stable --tag and cannot be a snapshot")
		}
		if *output == "" {
			return fmt.Errorf("--from-candidate requires --output DIR outside the temporary candidate input")
		}
		candidateInput, cleanupCandidate, err := fetchCandidateInput(ctx, *filename, *fromCandidate, recipe, &github.Client{Trust: trust()})
		if err != nil {
			return err
		}
		defer cleanupCandidate()
		input = candidateInput
	}
	if recipe.PreviousRelease == "auto" {
		if *previous != "" {
			return fmt.Errorf("--previous and --previous-release cannot be combined")
		}
		temp, err := os.MkdirTemp("", "mtmod-baseline-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(temp)
		baseline := filepath.Join(temp, "release")
		tag, err := fetch(ctx, *filename, recipe.Version, baseline, trust())
		if err != nil {
			return fmt.Errorf("discover previous release: %w", err)
		}
		recipe.PreviousRelease = ""
		if tag != "" {
			recipe.PreviousRelease = baseline
		}
	}

	spec, cleanup, err := loadCreatorInput(*filename, input, recipe)
	if err != nil {
		return err
	}
	defer cleanup()
	if stage := spec.RecipeInputDir(); stage != "" {
		if *previous != "" {
			return fmt.Errorf("use --previous-release for a creator recipe")
		}
		options.OutputDir = spec.OutputDirectory(input, options.OutputDir)
		outPath, err := filepath.Abs(options.OutputDir)
		if err != nil {
			return err
		}
		inputPath, err := filepath.Abs(input)
		if err != nil {
			return err
		}
		if filepath.Clean(outPath) == filepath.Clean(inputPath) {
			return fmt.Errorf("release output must differ from bundle input")
		}
		input = stage
	}
	result, err := release.Bundle(ctx, input, spec, options)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "vt_status=%s\n%s\n", result.VTStatus, result.ReleaseRootPath)
	return err
}

func readPackage(filename string) (manifest.PackageManifest, error) {
	file, err := os.ReadFile(filename)
	if err != nil {
		return manifest.PackageManifest{}, err
	}
	return manifest.ParsePackage(file)
}

func showJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// parse allows flags before and after a positional argument.
func parse(flags *flag.FlagSet, args []string) ([]string, error) {
	var options, positional []string
	for i := 0; i < len(args); i++ {
		value := args[i]
		if value == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if value == "-" || !strings.HasPrefix(value, "-") {
			positional = append(positional, value)
			continue
		}
		options = append(options, value)
		name, _, equals := strings.Cut(strings.TrimLeft(value, "-"), "=")
		option := flags.Lookup(name)
		if option == nil || equals {
			continue
		}
		if boolean, ok := option.Value.(interface{ IsBoolFlag() bool }); ok && boolean.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			options = append(options, args[i])
		}
	}
	return positional, flags.Parse(options)
}

func compatibilityCommand(args []string, out, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "check" {
		return fmt.Errorf("usage: mtmod compatibility check MANIFEST [--build BUILD] [--previous MANIFEST]")
	}
	flags := flag.NewFlagSet("compatibility check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("manifest", "", "package manifest")
	previous := flags.String("previous", "", "previous package manifest")
	build := flags.String("build", "", "Motor Town build")
	flags.StringVar(build, "game-build", "", "Motor Town build")
	game := flags.String("game", "MotorTown", "game ID")
	loader := flags.String("loader", "", "target loader")
	loaderVersion := flags.String("loader-version", "", "target loader version")
	platform := flags.String("platform", "", "target platform")
	target := flags.String("target", manifest.Dedicated, "client or dedicated")
	strict := flags.Bool("strict", false, "fail on compatibility warnings")
	positional, err := parse(flags, args[1:])
	if err != nil {
		return err
	}
	if *filename == "" && len(positional) == 1 {
		*filename = positional[0]
	} else if *filename == "" || len(positional) != 0 {
		return fmt.Errorf("compatibility check requires one package manifest")
	}
	candidate, err := readPackage(*filename)
	if err != nil {
		return err
	}
	if *previous != "" {
		prior, err := readPackage(*previous)
		if err != nil {
			return err
		}
		if prior.ID != candidate.ID {
			return fmt.Errorf("compatibility check requires manifests for the same package")
		}
		change, err := compatibility.CompareContract(prior, candidate)
		if err != nil {
			return err
		}
		return showJSON(out, change)
	}
	result := compatibility.Evaluate(candidate, manifest.Target{
		Type: *target, Game: *game, GameBuild: *build, Loader: *loader, LoaderVersion: *loaderVersion, Platform: *platform,
	})
	if err := showJSON(out, result); err != nil {
		return err
	}
	return result.Check(*strict)
}
