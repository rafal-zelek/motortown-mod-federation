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
	MaxIcon       = 256 << 10
	minIconSide   = 128
	maxIconSide   = 512
	MaxScreenshot = 2 << 20
	minWidth      = 1280
	minHeight     = 720
	maxWidth      = 3840
	maxHeight     = 2160
	MaxChangelog  = 64 << 10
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
		switch {
		case address == "":
		case owner == "":
			report("%s: homepage cannot be checked without the owner of this repository; pass --owner", where)
		case !ownPage(owner, address):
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
		for _, err := range mod.checkPrevious() {
			report("%s: %w", mod.ID, err)
		}
		if mod.Icon != "" {
			data, err := readFile(root, mod.Icon, MaxIcon)
			if err == nil {
				err = CheckIcon(data)
			}
			if err != nil {
				report("%s: icon %s: %w", mod.ID, mod.Icon, err)
			}
		}
		for _, shot := range mod.Screenshots {
			data, err := readFile(root, shot.File, MaxScreenshot)
			if err == nil {
				err = CheckScreenshot(shot.File, data)
			}
			if err != nil {
				report("%s: screenshot %s: %w", mod.ID, shot.File, err)
			}
		}
		if mod.Changelog != "" {
			text, err := readFile(root, mod.Changelog, MaxChangelog)
			if err == nil {
				err = CheckChangelog(text)
			}
			if err != nil {
				report("%s: changelog %s: %w", mod.ID, mod.Changelog, err)
			}
		}
	}
	return c, errors.Join(problems...)
}

// ownPage reports whether address, which matches the schema, is a page of owner.
func ownPage(owner, address string) bool {
	rest, _ := strings.CutPrefix(address, "https://github.com/")
	linked, _, _ := strings.Cut(rest, "/")
	return owner != "" && strings.EqualFold(linked, owner)
}

func (m Mod) checkPrevious() (problems []error) {
	newer, err := semver.StrictNewVersion(m.Release.Version)
	if err != nil {
		return []error{err}
	}
	for _, old := range m.Previous {
		version, err := semver.StrictNewVersion(old.Version)
		if err != nil {
			return append(problems, err)
		}
		if !version.LessThan(newer) {
			problems = append(problems, fmt.Errorf("previous must hold older releases, newest first and each once; %s follows %s", version, newer))
		}
		newer = version
	}
	return problems
}

// CheckIcon checks the size and the header of an icon. It decodes no pixels.
func CheckIcon(data []byte) error {
	format, width, height, err := imageHeader(data, MaxIcon)
	if err == nil && (format != "png" || width != height || width < minIconSide || width > maxIconSide) {
		err = fmt.Errorf("an icon is a square PNG of %d to %d px, this is %s %dx%d", minIconSide, maxIconSide, format, width, height)
	}
	return err
}

// CheckScreenshot is CheckIcon for a screenshot with this file name.
func CheckScreenshot(name string, data []byte) error {
	want := "jpeg"
	if strings.EqualFold(path.Ext(name), ".png") {
		want = "png"
	}
	format, width, height, err := imageHeader(data, MaxScreenshot)
	switch {
	case err != nil:
		return err
	case format != want:
		return fmt.Errorf("the name says %s, the content is %s", want, format)
	case width < minWidth || height < minHeight || width > maxWidth || height > maxHeight:
		return fmt.Errorf("a screenshot is %dx%d to %dx%d px, this is %dx%d", minWidth, minHeight, maxWidth, maxHeight, width, height)
	}
	return nil
}

func CheckChangelog(text []byte) error {
	if len(text) > MaxChangelog {
		return tooBig(int64(len(text)), MaxChangelog)
	}
	if !utf8.Valid(text) {
		return errors.New("expected UTF-8 text")
	}
	return nil
}

func imageHeader(data []byte, limit int64) (string, int, int, error) {
	if int64(len(data)) > limit {
		return "", 0, 0, tooBig(int64(len(data)), limit)
	}
	header, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", 0, 0, errors.New("not a PNG or JPEG image")
	}
	return format, header.Width, header.Height, nil
}

func tooBig(size, limit int64) error {
	return fmt.Errorf("%d bytes, at most %d are allowed", size, limit)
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
		return nil, tooBig(info.Size(), limit)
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
