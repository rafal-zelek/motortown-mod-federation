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
	"unicode"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	hostruntime "github.com/rafal-zelek/motortown-mod-federation/runtime"
)

const creatorRecipeTemplate = `schema = "motortown/creator/v1"

[release]
repository = %q
version = %q

[bundle]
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
	name := flags.String("name", "", "display name (defaults to the package ID)")
	repo := flags.String("repository", "", "GitHub owner/repository or HTTPS URL")
	version := flags.String("version", "0.1.0", "exact package and release version")
	target := flags.String("target", "dedicated", "dedicated, client or client,dedicated; or a directory in the game folder for an explicit recipe")
	lua := flags.String("lua", "", "Lua entrypoint path within the finished build (required unless --target is a directory)")
	native := flags.String("native", "", "native entrypoint path within the finished build")
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(positional) != 0 || *id == "" {
		return errors.New("usage: mtmod release init --package-id ID --lua PATH [--repository OWNER/REPO] [--native PATH]")
	}
	repository := strings.TrimPrefix(*repo, "https://github.com/")
	if repository != "" && !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*/[a-zA-Z0-9][a-zA-Z0-9._-]*$`).MatchString(repository) || *repo != "" && repository == "" {
		return fmt.Errorf("invalid GitHub repository %q", *repo)
	}
	if repository != "" {
		repository = "https://github.com/" + repository
	}
	targets, err := manifest.ParseTargets(strings.Split(*target, ","))
	customTarget := err != nil
	if customTarget && (repository == "" || *lua != "" || *native != "" || *name != "") {
		return errors.New("a custom --target requires --repository and supports the explicit recipe fields")
	}
	if !customTarget && *lua == "" {
		return errors.New("--lua is required: pass the Lua entrypoint within the finished build, e.g. --lua Scripts/main.lua")
	}
	managedTarget := *target
	if !customTarget {
		managedTarget = "mtmod/mods/" + *id
	}
	pkg := manifest.PackageManifest{
		Schema: "motortown/package/v1", ID: *id, Version: *version,
		Engine:       manifest.Engine{Game: "MotorTown"},
		ManagedPaths: []manifest.ManagedPath{{Source: "payload", Target: managedTarget, Strategy: "directory"}},
	}
	if _, err := manifest.CanonicalPackage(pkg); err != nil {
		return err
	}
	var content []byte
	if customTarget {
		content = []byte(fmt.Sprintf(creatorRecipeTemplate, repository, *version, *id, *id, *target))
	} else {
		if err := archive.ValidatePath(managedTarget); err != nil {
			return err
		}
		for _, entry := range []string{*lua, *native} {
			if entry != "" {
				if err := archive.ValidatePath(entry); err != nil {
					return err
				}
			}
		}
		if *name == "" {
			*name = *id
		}
		if strings.TrimSpace(*name) != *name || strings.ContainsFunc(*name, unicode.IsControl) {
			return errors.New("invalid mod name")
		}
		mod := map[string]any{"id": *id, "name": *name, "target": targets[0], "version": *version}
		if len(targets) > 1 {
			mod["target"] = targets
		}
		if repository != "" {
			mod["repository"] = repository
		}
		document := map[string]any{"mod": mod}
		entrypoints := map[string]string{"lua": *lua}
		if *native != "" {
			entrypoints["native"] = *native
		}
		document["entrypoints"] = entrypoints
		document["compatibility"] = map[string]string{"mod_loader": hostruntime.Requirement()}
		content, err = toml.Marshal(document)
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(*filename), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(*filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	if err := errors.Join(err, f.Close()); err != nil {
		os.Remove(*filename)
		return err
	}
	_, err = fmt.Fprintf(out, "Created %s. Put finished files in dist/ and run mtmod bundle ./dist.\n", *filename)
	return err
}
