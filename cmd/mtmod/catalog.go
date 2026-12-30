package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/catalog"
	"github.com/rafal-zelek/motortown-mod-federation/internal/release"
)

func catalogCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("catalog", flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("file", "creator-release.toml", "creator release recipe")
	check := flags.Bool("check", false, "check the catalog and change nothing")
	online := flags.Bool("online", false, "with --check, also check that the release files are on github.com")
	version := flags.String("version", "", "override the recipe release version")
	tag := flags.String("tag", "", "tag of the release, if it is not the one the recipe gives")
	owner := flags.String("owner", "", "GitHub owner of the repository (default: from the Git remote origin)")
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if *online && !*check {
		return errors.New("--online goes with --check")
	}
	if len(positional) != 0 {
		return fmt.Errorf("usage: mtmod catalog [--check [--online]] [--file RECIPE] [--version VERSION] [--tag TAG] [--owner OWNER]")
	}
	recipe, err := filepath.Abs(*filename)
	if err != nil {
		return err
	}
	root := release.RepositoryRoot(filepath.Dir(recipe))
	target := filepath.Join(root, catalog.FileName)
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		if *check {
			_, err = fmt.Fprintf(out, "No %s, nothing to check\n", catalog.FileName)
			return err
		}
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", target)
	} else if info.Size() > catalog.MaxSize {
		return fmt.Errorf("%s is %d bytes, at most %d are allowed", catalog.FileName, info.Size(), catalog.MaxSize)
	}
	input, err := release.LoadCatalogInput(recipe, *version, *tag)
	if err != nil {
		return err
	}
	var data []byte
	if info != nil {
		if data, err = os.ReadFile(target); err != nil {
			return err
		}
	}
	if *check {
		if *owner == "" {
			*owner = release.RepositoryOwner(root)
		}
		parsed, err := catalog.Check(root, *owner, data)
		if err != nil {
			return err
		}
		if differences := parsed.Outdated(input.Mods); len(differences) > 0 {
			return fmt.Errorf("%s is out of date:\n  %s\nRun this in the root of the repository, then commit the file:\n  %s",
				catalog.FileName, strings.Join(differences, "\n  "), fixCommand(root, recipe, *version, input))
		}
		if _, err = fmt.Fprintf(out, "%s is valid and matches the recipe\n", catalog.FileName); err != nil {
			return err
		}
		if input.Prerelease != "" {
			if _, err = fmt.Fprintf(out, "Note: %s is a pre-release and the catalog lists only final releases. It points at %s: until that is published, players cannot install from this catalog.\n", input.Prerelease, input.Tag); err != nil {
				return err
			}
		}
		if !*online {
			return nil
		}
		address := githubAddress + strings.TrimPrefix(input.Repository, "https://github.com")
		if err := checkReleaseFiles(ctx, address, parsed.Mods); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "All release files that it names are on GitHub")
		return err
	}
	if input.Prerelease != "" {
		_, err = fmt.Fprintf(out, "%s is a pre-release. The catalog lists only final releases, so %s is unchanged.\n", input.Prerelease, catalog.FileName)
		return err
	}
	result, notes, err := catalog.Update(data, input.Mods)
	if err != nil {
		return err
	}
	for _, note := range notes {
		if _, err := fmt.Fprintln(out, note); err != nil {
			return err
		}
	}
	if result == nil {
		if data != nil {
			_, err = fmt.Fprintf(out, "%s is unchanged\n", catalog.FileName)
		}
		return err
	}
	if err := writeFile(target, result); err != nil {
		return err
	}
	if data == nil {
		_, err = fmt.Fprintf(out, "Created %s. Replace every %s value with your own text, then run mtmod catalog --check.\n", target, catalog.Placeholder)
		return err
	}
	_, err = fmt.Fprintf(out, "Updated %s\n", target)
	return err
}

// githubAddress is a variable for the tests.
var githubAddress = "https://github.com"

// checkReleaseFiles asks github.com, not its API, for each release file that the
// catalog names. It downloads nothing.
func checkReleaseFiles(ctx context.Context, repository string, mods []catalog.Mod) error {
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(request *http.Request, via []*http.Request) error {
		// GitHub sends a file that exists to its storage host, and a renamed
		// repository to its new name.
		if request.URL.Host != via[0].URL.Host {
			return http.ErrUseLastResponse
		}
		if len(via) > 5 {
			return errors.New("too many redirects")
		}
		return nil
	}}
	seen := make(map[string]bool)
	var missing []string
	for _, mod := range mods {
		address := repository + "/releases/download/" + url.PathEscape(mod.Release.Tag) + "/" + url.PathEscape(mod.Release.Asset)
		if seen[address] {
			continue
		}
		seen[address] = true
		request, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err != nil {
			return fmt.Errorf("cannot check the release file: %w", err)
		}
		response.Body.Close()
		switch response.StatusCode {
		case http.StatusOK, http.StatusFound:
		case http.StatusNotFound:
			missing = append(missing, address)
		default:
			return fmt.Errorf("cannot check the release file: %s answers %s", address, response.Status)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s names release files that do not exist, so players cannot install:\n  %s\nPublish the release, or name one that exists", catalog.FileName, strings.Join(missing, "\n  "))
	}
	return nil
}

// fixCommand is the call, from the repository root, that brings the catalog up
// to date.
func fixCommand(root, recipe, version string, input release.CatalogInput) string {
	command := "mtmod catalog"
	if relative, err := filepath.Rel(root, recipe); err == nil && relative != "creator-release.toml" {
		command += " --file " + filepath.ToSlash(relative)
	}
	// A pre-release changes nothing, so name its final release.
	if version != "" {
		command += " --version " + input.Mods[0].Release.Version
	}
	if input.Tag != input.DefaultTag {
		command += " --tag " + input.Tag
	}
	return command
}

// writeFile replaces a file in one step, so an interrupted run cannot leave half
// of the author's texts behind.
func writeFile(name string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(name), ".mtmod-catalog-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	if err := errors.Join(err, temp.Chmod(0644), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), name)
}
