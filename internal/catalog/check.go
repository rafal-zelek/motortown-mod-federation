package catalog

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // screenshots
	_ "image/png"  // icons and screenshots
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Masterminds/semver/v3"
)

const (
	maxIcon       = 256 << 10
	minIconSide   = 128
	maxIconSide   = 512
	maxScreenshot = 2 << 20
	minWidth      = 1280
	minHeight     = 720
	maxWidth      = 3840
	maxHeight     = 2160
	maxChangelog  = 64 << 10
)

// Check validates the catalog and every file it names. root is the root of the
// repository and owner its GitHub owner. All problems with the files and links
// are reported together.
func Check(root, owner string, data []byte) (Catalog, error) {
	c, err := Parse(data)
	if err != nil {
		return c, err
	}
	var problems []error
	report := func(format string, args ...any) { problems = append(problems, fmt.Errorf(format, args...)) }
	if bytes.Contains(data, []byte(Placeholder)) {
		report("%s still has %s placeholders; write those texts", FileName, Placeholder)
	}
	homepage := func(where, address string) {
		rest, _ := strings.CutPrefix(address, "https://github.com/")
		switch linked, _, _ := strings.Cut(rest, "/"); {
		case address == "":
		case owner == "":
			report("%s: homepage cannot be checked without the owner of this repository; pass --owner", where)
		case !strings.EqualFold(linked, owner):
			report("%s: homepage must be a page of the repository owner: https://github.com/%s/...", where, owner)
		}
	}
	homepage(FileName, c.Homepage)
	ids := make(map[string]bool)
	for _, mod := range c.Mods {
		if ids[mod.ID] {
			report("%s: listed twice", mod.ID)
		}
		ids[mod.ID] = true
		homepage(mod.ID, mod.Homepage)
		newer, err := semver.StrictNewVersion(mod.Release.Version)
		if err != nil {
			return c, err
		}
		for _, old := range mod.Previous {
			version, err := semver.StrictNewVersion(old.Version)
			if err != nil {
				return c, err
			}
			if !version.LessThan(newer) {
				report("%s: previous must hold older releases, newest first and each once; %s follows %s", mod.ID, version, newer)
			}
			newer = version
		}
		if mod.Icon != "" {
			if err := checkImage(root, mod.Icon, maxIcon, func(format string, width, height int) error {
				if format != "png" || width != height || width < minIconSide || width > maxIconSide {
					return fmt.Errorf("an icon is a square PNG of %d to %d px, this is %s %dx%d", minIconSide, maxIconSide, format, width, height)
				}
				return nil
			}); err != nil {
				report("%s: icon %s: %w", mod.ID, mod.Icon, err)
			}
		}
		for _, shot := range mod.Screenshots {
			want := "jpeg"
			if strings.EqualFold(path.Ext(shot.File), ".png") {
				want = "png"
			}
			if err := checkImage(root, shot.File, maxScreenshot, func(format string, width, height int) error {
				if format != want {
					return fmt.Errorf("the name says %s, the content is %s", want, format)
				}
				if width < minWidth || height < minHeight || width > maxWidth || height > maxHeight {
					return fmt.Errorf("a screenshot is %dx%d to %dx%d px, this is %dx%d", minWidth, minHeight, maxWidth, maxHeight, width, height)
				}
				return nil
			}); err != nil {
				report("%s: screenshot %s: %w", mod.ID, shot.File, err)
			}
		}
		if mod.Changelog != "" {
			text, err := readFile(root, mod.Changelog, maxChangelog)
			if err == nil && !utf8.Valid(text) {
				err = errors.New("expected UTF-8 text")
			}
			if err != nil {
				report("%s: changelog %s: %w", mod.ID, mod.Changelog, err)
			}
		}
	}
	return c, errors.Join(problems...)
}

func checkImage(root, name string, limit int64, accept func(format string, width, height int) error) error {
	data, err := readFile(root, name, limit)
	if err != nil {
		return err
	}
	header, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return errors.New("not a PNG or JPEG image")
	}
	return accept(format, header.Width, header.Height)
}

// readFile reads a regular file as GitHub serves it: the letter case must match
// and a symbolic link is not followed.
func readFile(root, name string, limit int64) ([]byte, error) {
	current := root
	var info fs.FileInfo
	for _, part := range strings.Split(name, "/") {
		entries, err := os.ReadDir(current)
		if err != nil {
			return nil, errors.New("file not found")
		}
		i := slices.IndexFunc(entries, func(e os.DirEntry) bool { return e.Name() == part })
		if i < 0 {
			if slices.ContainsFunc(entries, func(e os.DirEntry) bool { return strings.EqualFold(e.Name(), part) }) {
				return nil, fmt.Errorf("file not found; the letter case of %q differs", part)
			}
			return nil, errors.New("file not found")
		}
		if info, err = entries[i].Info(); err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, errors.New("symbolic links are not served by GitHub")
		}
		current = filepath.Join(current, part)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%d bytes, at most %d are allowed", info.Size(), limit)
	}
	file, err := os.Open(current)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, limit))
}

// Source is what a recipe says about one mod for the final release.
type Source struct {
	ID, Name, Target string
	Release          Release
	TestedBuilds     []string
}

// Outdated lists where the catalog differs from the recipe. A mod that runs only
// on a dedicated server need not be listed.
func (c Catalog) Outdated(sources []Source) []string {
	var differences []string
	for _, source := range sources {
		i := slices.IndexFunc(c.Mods, func(m Mod) bool { return m.ID == source.ID })
		if i < 0 {
			if source.Target == Client {
				differences = append(differences, source.ID+": not in the catalog")
			}
			continue
		}
		mod := c.Mods[i]
		for _, field := range []struct{ name, have, want string }{
			{"release.version", mod.Release.Version, source.Release.Version},
			{"release.tag", mod.Release.Tag, source.Release.Tag},
			{"release.asset", mod.Release.Asset, source.Release.Asset},
		} {
			if field.have != field.want {
				differences = append(differences, fmt.Sprintf("%s: %s is %s, the recipe gives %s", source.ID, field.name, field.have, field.want))
			}
		}
		if !slices.Equal(mod.TestedBuilds, source.TestedBuilds) {
			differences = append(differences, fmt.Sprintf("%s: testedBuilds is %q, the recipe gives %q", source.ID, mod.TestedBuilds, source.TestedBuilds))
		}
	}
	return differences
}
