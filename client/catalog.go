package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/rafal-zelek/motortown-mod-federation/internal/catalog"
)

// The catalog types are those of the author's tool, with the same rules.
type (
	Mod         = catalog.Mod
	Screenshot  = catalog.Screenshot
	Release     = catalog.Release
	Translation = catalog.Translation
	// HiddenMod is a catalog entry that is left out because of an error in it.
	HiddenMod = catalog.Hidden
)

// Catalog is what a repository offers. It is the author's word: nothing in it
// is attested.
type Catalog struct {
	// Repository is "owner/name".
	Repository string
	Name       string
	// Homepage is empty unless it is a page of the repository's owner on GitHub.
	Homepage string
	// Mods are those for the game client.
	Mods   []Mod
	Hidden []HiddenMod
	// ServerMods counts the mods for dedicated servers, which are left out.
	ServerMods int
	// Checked is when GitHub last confirmed this catalog.
	Checked time.Time
}

// Find returns the entry of a mod.
func (c *Catalog) Find(id string) (Mod, bool) {
	for _, mod := range c.Mods {
		if mod.ID == id {
			return mod, true
		}
	}
	return Mod{}, false
}

func rawURL(repository, path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return "https://" + rawHost + "/" + repository + "/HEAD/" + strings.Join(parts, "/")
}

// Catalog downloads the catalog of a repository, "owner/name" or a link. An
// unchanged one costs an empty answer. GitHub serves a new version up to about
// five minutes late.
//
// Kinds: InvalidLink, NotFound, Offline, Invalid, TooNew, ServerOnly, Canceled.
func (c *Client) Catalog(ctx context.Context, repository string) (*Catalog, error) {
	name, err := ParseRepository(repository)
	if err != nil {
		return nil, err
	}
	address := rawURL(name, catalog.FileName)
	saved, entry, ok := c.catalogs.load(address)
	resp, err := c.fetch.get(ctx, address, catalog.MaxSize, entry.ETag, nil)
	if err != nil {
		return nil, fileError(err)
	}
	if resp.unchanged && ok {
		result, err := readCatalog(name, saved)
		if err == nil {
			c.catalogs.touch(entry)
			result.Checked = time.Now()
		}
		return result, err
	}
	result, err := readCatalog(name, resp.data)
	if err != nil {
		return nil, err
	}
	// Only a usable catalog replaces the saved one.
	c.catalogs.store(address, resp.etag, resp.data)
	result.Checked = time.Now()
	return result, nil
}

// SavedCatalog returns the last catalog that was downloaded, without using the
// network, or KindNotFound.
func (c *Client) SavedCatalog(repository string) (*Catalog, error) {
	name, err := ParseRepository(repository)
	if err != nil {
		return nil, err
	}
	saved, entry, ok := c.catalogs.load(rawURL(name, catalog.FileName))
	if !ok {
		return nil, &Error{Kind: KindNotFound, Err: errors.New("no saved catalog")}
	}
	result, err := readCatalog(name, saved)
	if err != nil {
		return nil, err
	}
	result.Checked = entry.Checked
	return result, nil
}

// fileError maps a failed download of a small file. Only a missing file says
// something about the repository.
func fileError(err error) error {
	var typed *Error
	if errors.As(err, &typed) && typed.Kind == KindDownloadFailed {
		typed.Kind = KindOffline
		if typed.HTTPStatus == http.StatusNotFound || typed.HTTPStatus == http.StatusGone {
			typed.Kind = KindNotFound
		}
	}
	return err
}

func readCatalog(repository string, data []byte) (*Catalog, error) {
	owner, _, _ := strings.Cut(repository, "/")
	read, hidden, err := catalog.Read(owner, data)
	if errors.Is(err, catalog.ErrTooNew) {
		return nil, &Error{Kind: KindTooNew, Err: err}
	}
	if err != nil {
		return nil, &Error{Kind: KindInvalid, Err: err}
	}
	result := &Catalog{Repository: repository, Name: plain(read.Name), Homepage: read.Homepage, Hidden: hidden}
	for _, mod := range read.Mods {
		if mod.Target != catalog.Client {
			result.ServerMods++
			continue
		}
		result.Mods = append(result.Mods, plainMod(mod))
	}
	switch {
	case len(result.Mods) > 0 || len(read.Mods)+len(hidden) == 0:
		return result, nil
	case len(hidden) > 0:
		return nil, &Error{Kind: KindInvalid, Err: hidden[0].Reason}
	}
	return nil, &Error{Kind: KindServerOnly}
}

// plain removes characters that reorder or hide the text around them.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, text)
}

func plainList(texts []string) []string {
	var result []string
	for _, text := range texts {
		result = append(result, plain(text))
	}
	return result
}

func plainMod(mod Mod) Mod {
	mod.Name, mod.Summary, mod.Description = plain(mod.Name), plain(mod.Summary), plain(mod.Description)
	mod.Changes, mod.Tags = plainList(mod.Changes), plainList(mod.Tags)
	for i := range mod.Screenshots {
		mod.Screenshots[i].Caption = plain(mod.Screenshots[i].Caption)
	}
	for language, texts := range mod.Translations {
		texts.Summary, texts.Description = plain(texts.Summary), plain(texts.Description)
		texts.Changes, texts.Captions = plainList(texts.Changes), plainList(texts.Captions)
		mod.Translations[language] = texts
	}
	return mod
}

// File is a checked file that a catalog names: an image or a changelog.
type File struct {
	// MediaType is image/png, image/jpeg or text/markdown.
	MediaType string
	// Data of an image is encoded again, so it holds nothing but the picture.
	Data []byte
	// Width and Height are 0 for a changelog.
	Width, Height int
}

type role struct {
	name  string
	limit int64
	check func([]byte) error
}

func roleOf(c *Catalog, path string) (role, bool) {
	for _, mod := range c.Mods {
		if mod.Icon == path {
			return role{"icon", catalog.MaxIcon, catalog.CheckIcon}, true
		}
		for _, shot := range mod.Screenshots {
			if shot.File == path {
				return role{"screenshot", catalog.MaxScreenshot, func(data []byte) error { return catalog.CheckScreenshot(path, data) }}, true
			}
		}
		if mod.Changelog == path {
			return role{"changelog", catalog.MaxChangelog, catalog.CheckChangelog}, true
		}
	}
	return role{}, false
}

// CatalogFile downloads one file that the last loaded catalog of the repository
// names. Nothing is downloaded before it is asked for. A saved copy is used
// when GitHub cannot be reached.
//
// Kinds: InvalidLink, NotFound, Offline, Invalid, Canceled.
func (c *Client) CatalogFile(ctx context.Context, repository, path string) (*File, error) {
	name, err := ParseRepository(repository)
	if err != nil {
		return nil, err
	}
	listed, err := c.SavedCatalog(name)
	if KindOf(err) == KindNotFound {
		listed, err = c.Catalog(ctx, name)
	}
	if err != nil {
		return nil, err
	}
	role, ok := roleOf(listed, path)
	if !ok {
		return nil, &Error{Kind: KindInvalid, Files: []string{path}, Err: errors.New("the catalog does not name this file")}
	}
	address := rawURL(name, path)
	// The cache holds the checked and encoded file of this role.
	key := address + "#" + role.name
	saved, entry, ok := c.images.load(key)
	resp, err := c.fetch.get(ctx, address, role.limit, entry.ETag, nil)
	if err != nil {
		if err = fileError(err); KindOf(err) != KindOffline || !ok {
			return nil, err
		}
		return describeFile(role.name, saved)
	}
	if resp.unchanged && ok {
		c.images.touch(entry)
		return describeFile(role.name, saved)
	}
	data, err := cleanFile(role, resp.data)
	if err != nil {
		return nil, &Error{Kind: KindInvalid, Files: []string{path}, Err: err}
	}
	c.images.store(key, resp.etag, data)
	return describeFile(role.name, data)
}

// cleanFile checks the size and the image header before it decodes any pixels.
func cleanFile(role role, data []byte) ([]byte, error) {
	if err := role.check(data); err != nil {
		return nil, err
	}
	if role.name == "changelog" {
		return []byte(plain(string(data))), nil
	}
	var out bytes.Buffer
	if isPNG(data) {
		picture, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("damaged PNG: %w", err)
		}
		return encoded(&out, png.Encode(&out, picture))
	}
	picture, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("damaged JPEG: %w", err)
	}
	return encoded(&out, jpeg.Encode(&out, picture, &jpeg.Options{Quality: 90}))
}

func encoded(out *bytes.Buffer, err error) ([]byte, error) { return out.Bytes(), err }

func isPNG(data []byte) bool { return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) }

func describeFile(role string, data []byte) (*File, error) {
	if role == "changelog" {
		return &File{MediaType: "text/markdown", Data: data}, nil
	}
	header, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, &Error{Kind: KindInvalid, Err: err}
	}
	return &File{MediaType: "image/" + format, Data: data, Width: header.Width, Height: header.Height}, nil
}
