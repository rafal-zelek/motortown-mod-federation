// Package catalog reads, checks and updates mtmod-catalog.json, the file in a
// mod repository that a launcher shows mods from. The format is
// schemas/mtmod-catalog.schema.json. The file is presentation only: what gets
// installed is decided by the attested release.
package catalog

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/rafal-zelek/motortown-mod-federation/schemas"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	// FileName is the catalog's name in the root of the repository.
	FileName = "mtmod-catalog.json"
	// AssetName is the release asset that holds a mod.
	AssetName = "mtmod-federation.zip"

	MaxSize = 256 << 10

	Client    = "client"
	Dedicated = "dedicated"

	// Placeholder starts every value the author still has to write.
	Placeholder = "TODO_FILL_"

	maxPrevious = 10
	maxMods     = 50
)

type Catalog struct {
	Catalog  int    `json:"catalog"`
	Name     string `json:"name"`
	Homepage string `json:"homepage,omitempty"`
	Mods     []Mod  `json:"mods"`
}

type Mod struct {
	ID           string                 `json:"id"`
	Target       string                 `json:"target"`
	Name         string                 `json:"name"`
	Summary      string                 `json:"summary"`
	Description  string                 `json:"description,omitempty"`
	Changes      []string               `json:"changes,omitempty"`
	Icon         string                 `json:"icon,omitempty"`
	Screenshots  []Screenshot           `json:"screenshots,omitempty"`
	Tags         []string               `json:"tags,omitempty"`
	Homepage     string                 `json:"homepage,omitempty"`
	Release      Release                `json:"release"`
	Previous     []Release              `json:"previous,omitempty"`
	TestedBuilds []string               `json:"testedBuilds,omitempty"`
	Changelog    string                 `json:"changelog,omitempty"`
	Translations map[string]Translation `json:"translations,omitempty"`
}

type Screenshot struct {
	File    string `json:"file"`
	Caption string `json:"caption,omitempty"`
}

type Release struct {
	Version string `json:"version"`
	Tag     string `json:"tag"`
	Asset   string `json:"asset"`
}

type Translation struct {
	Summary     string   `json:"summary,omitempty"`
	Description string   `json:"description,omitempty"`
	Changes     []string `json:"changes,omitempty"`
	Captions    []string `json:"captions,omitempty"`
}

var compiledSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	const name = "mtmod-catalog.schema.json"
	f, err := schemas.Files.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	document, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(name, document); err != nil {
		return nil, err
	}
	return compiler.Compile(name)
})

// Parse validates a catalog against the schema and decodes it. It does not look
// at the files the catalog names.
func Parse(data []byte) (Catalog, error) {
	var result Catalog
	if len(data) > MaxSize {
		return result, fmt.Errorf("%s is %d bytes, at most %d are allowed", FileName, len(data), MaxSize)
	}
	if !utf8.Valid(data) || bytes.HasPrefix(data, []byte("\ufeff")) {
		return result, fmt.Errorf("%s: expected UTF-8 without a byte order mark", FileName)
	}
	// Unlike encoding/json, this refuses duplicate names and matches them
	// exactly, so an unknown field cannot stand in for a validated one.
	var document any
	if err := json.Unmarshal(data, &document); err != nil {
		return result, fmt.Errorf("%s: %w", FileName, err)
	}
	schema, err := compiledSchema()
	if err != nil {
		return result, err
	}
	// The validator wants numbers as encoding/json.Number.
	strict, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return result, fmt.Errorf("%s: %w", FileName, err)
	}
	if err := schema.Validate(strict); err != nil {
		return result, describe(err)
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return result, fmt.Errorf("%s: %w", FileName, err)
	}
	return result, nil
}

// describe lists each violation with its place in the document.
func describe(err error) error {
	var invalid *jsonschema.ValidationError
	if !errors.As(err, &invalid) {
		return err
	}
	var lines []string
	seen := make(map[string]bool)
	var walk func(*jsonschema.ValidationError)
	walk = func(node *jsonschema.ValidationError) {
		if len(node.Causes) > 0 {
			for _, cause := range node.Causes {
				walk(cause)
			}
			return
		}
		location := "/" + strings.Join(node.InstanceLocation, "/")
		message := node.Error()
		if _, after, ok := strings.Cut(message, "': "); ok {
			message = after
		}
		last := ""
		if n := len(node.InstanceLocation); n > 0 {
			last = node.InstanceLocation[n-1]
		}
		switch last {
		case "icon":
			message = "expected a relative path to a .png file, without .. \\ : ? # % or a leading slash"
		case "file":
			message = "expected a relative path to a .png or .jpg file, without .. \\ : ? # % or a leading slash"
		case "changelog":
			message = "expected a relative path, without .. \\ : ? # % or a leading slash"
		case "homepage":
			message = "expected https://github.com/<owner of this repository>/..., without % \\ or dot segments"
		}
		if line := location + ": " + message; !seen[line] {
			seen[line] = true
			lines = append(lines, line)
		}
	}
	walk(invalid)
	return fmt.Errorf("%s does not match the format:\n  %s", FileName, strings.Join(lines, "\n  "))
}
