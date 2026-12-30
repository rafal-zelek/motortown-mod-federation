package catalog

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"unicode/utf8"
)

// ErrTooNew means that the catalog has a later format than this package reads.
var ErrTooNew = errors.New("the catalog needs a newer version of this program")

// Hidden is a catalog entry that is left out because of an error in it.
type Hidden struct {
	// Index is the place in the list. ID is empty if it is not readable.
	Index  int
	ID     string
	Reason error
}

// Read is Parse for a program that shows a catalog somebody else wrote. The same
// rules apply, but an error in one mod hides only that mod, and a homepage that
// is not a page of owner is dropped. It checks all that Check does without the
// files.
func Read(owner string, data []byte) (Catalog, []Hidden, error) {
	var result Catalog
	if len(data) > MaxSize {
		return result, nil, fmt.Errorf("%s: %w", FileName, tooBig(int64(len(data)), MaxSize))
	}
	if !utf8.Valid(data) || bytes.HasPrefix(data, []byte("\ufeff")) {
		return result, nil, fmt.Errorf("%s: expected UTF-8 without a byte order mark", FileName)
	}
	document, err := parseObject(data)
	if err == nil && !jsontext.Value(data).IsValid() {
		err = errors.New("unexpected data after the catalog")
	}
	if err != nil {
		return result, nil, fmt.Errorf("%s: %w", FileName, err)
	}
	// The version decides before anything else about the format.
	if version, err := strconv.ParseUint(string(document.get("catalog")), 10, 64); err == nil && version > 1 {
		return result, nil, ErrTooNew
	}
	mods := document.get("mods")
	if mods.Kind() != '[' {
		return result, nil, fmt.Errorf("%s: mods is not a list", FileName)
	}
	entries, err := list(mods)
	if err != nil {
		return result, nil, fmt.Errorf("%s: %w", FileName, err)
	}
	if len(entries) > maxMods {
		return result, nil, fmt.Errorf("%s: %d mods, at most %d are allowed", FileName, len(entries), maxMods)
	}
	dropForeignPage(&document, owner)
	parse := func(mods string) (Catalog, error) {
		document.set("mods", jsontext.Value(mods))
		data, err := document.value()
		if err != nil {
			return Catalog{}, err
		}
		return Parse(data)
	}
	if result, err = parse("[]"); err != nil {
		return result, nil, err
	}
	var hidden []Hidden
	seen := make(map[string]bool)
	for i, entry := range entries {
		var id string
		mod, err := func() (Mod, error) {
			fields, err := parseObject(entry)
			if err != nil {
				return Mod{}, err
			}
			_ = json.Unmarshal(fields.get("id"), &id)
			dropForeignPage(&fields, owner)
			value, err := fields.value()
			if err != nil {
				return Mod{}, err
			}
			one, err := parse("[" + string(value) + "]")
			if err != nil {
				return Mod{}, err
			}
			mod := one.Mods[0]
			switch {
			case seen[mod.ID]:
				return mod, errors.New("listed twice")
			case bytes.Contains(entry, []byte(Placeholder)):
				return mod, errors.New("its texts are not written yet")
			case mod.Release.Asset != AssetName:
				return mod, fmt.Errorf("release.asset is not %s", AssetName)
			}
			return mod, errors.Join(mod.checkPrevious()...)
		}()
		if err != nil {
			hidden = append(hidden, Hidden{i, id, err})
			continue
		}
		seen[mod.ID] = true
		result.Mods = append(result.Mods, mod)
	}
	return result, hidden, nil
}

// dropForeignPage removes a homepage that the format or the owner rules out.
func dropForeignPage(fields *object, owner string) {
	address := fields.get("homepage")
	if address == nil {
		return
	}
	c, err := Parse([]byte(`{"catalog":1,"name":"-","mods":[],"homepage":` + string(address) + `}`))
	if err != nil || !ownPage(owner, c.Homepage) {
		fields.remove("homepage")
	}
}
