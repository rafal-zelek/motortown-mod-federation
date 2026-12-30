package catalog

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/Masterminds/semver/v3"
)

// verbatim keeps strings as the author escaped them.
var verbatim = jsontext.PreserveRawStrings(true)

// object is a JSON object that keeps the order of its members and the exact
// text of the values nobody changes.
type object []member

type member struct {
	name  string
	value jsontext.Value
}

func parseObject(value jsontext.Value) (object, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(value))
	if token, err := decoder.ReadToken(); err != nil || token.Kind() != '{' {
		return nil, errors.Join(errors.New("expected a JSON object"), err)
	}
	var result object
	for decoder.PeekKind() != '}' {
		token, err := decoder.ReadToken()
		if err != nil {
			return nil, err
		}
		name := token.String()
		raw, err := decoder.ReadValue()
		if err != nil {
			return nil, err
		}
		result = append(result, member{name, raw.Clone()})
	}
	if _, err := decoder.ReadToken(); err != nil {
		return nil, err
	}
	if _, err := decoder.ReadToken(); err == nil {
		return nil, errors.New("unexpected data after the JSON object")
	}
	return result, nil
}

func (o object) index(name string) int {
	return slices.IndexFunc(o, func(m member) bool { return m.name == name })
}

func (o object) get(name string) jsontext.Value {
	if i := o.index(name); i >= 0 {
		return o[i].value
	}
	return nil
}

// set replaces a member, or adds it behind the last of the after members.
func (o *object) set(name string, value jsontext.Value, after ...string) {
	if i := o.index(name); i >= 0 {
		(*o)[i].value = value
		return
	}
	at := -1
	for _, previous := range after {
		at = max(at, o.index(previous))
	}
	if at < 0 {
		at = len(*o) - 1
	}
	*o = slices.Insert(*o, at+1, member{name, value})
}

func (o *object) remove(name string) {
	if i := o.index(name); i >= 0 {
		*o = slices.Delete(*o, i, i+1)
	}
}

func (o object) value() (jsontext.Value, error) {
	var out bytes.Buffer
	encoder := jsontext.NewEncoder(&out, verbatim)
	if err := encoder.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	for _, m := range o {
		if err := encoder.WriteToken(jsontext.String(m.name)); err != nil {
			return nil, err
		}
		if err := encoder.WriteValue(m.value); err != nil {
			return nil, err
		}
	}
	if err := encoder.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(out.Bytes()), nil
}

func encode(value any) (jsontext.Value, error) {
	data, err := json.Marshal(value, verbatim)
	return jsontext.Value(data), err
}

func list(value jsontext.Value) ([]jsontext.Value, error) {
	var result []jsontext.Value
	if value == nil {
		return nil, nil
	}
	err := json.Unmarshal(value, &result)
	return result, err
}

// Update writes the releases and tested builds of the sources into a catalog.
// data is nil if there is no catalog yet. Everything the author wrote stays.
// The result is nil if nothing changes. The notes say what was done.
func Update(data []byte, sources []Source) (result []byte, notes []string, err error) {
	created := data == nil
	if created {
		if !slices.ContainsFunc(sources, func(s Source) bool { return s.Target == Client }) {
			return nil, []string{"No mod of this recipe runs on a client, and a launcher shows only those. No " + FileName + " was created."}, nil
		}
		data = []byte(`{"catalog":1,"name":"` + Placeholder + `NAME","mods":[]}`)
	}
	if !utf8.Valid(data) || bytes.HasPrefix(data, []byte("\ufeff")) {
		return nil, nil, fmt.Errorf("%s: expected UTF-8 without a byte order mark", FileName)
	}
	document, err := parseObject(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", FileName, err)
	}
	if format := string(document.get("catalog")); format != "1" {
		return nil, nil, fmt.Errorf("%s: expected \"catalog\": 1, got %q", FileName, format)
	}
	mods, err := list(document.get("mods"))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: mods: %w", FileName, err)
	}
	changed := created
	for _, source := range sources {
		at := -1
		var entry object
		for i, raw := range mods {
			candidate, err := parseObject(raw)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: mods[%d]: %w", FileName, i, err)
			}
			var id string
			if raw := candidate.get("id"); raw != nil && json.Unmarshal(raw, &id) == nil && id == source.ID {
				at, entry = i, candidate
				break
			}
		}
		var note []string
		if at < 0 {
			if source.Target != Client {
				notes = append(notes, source.ID+": runs only on a dedicated server, not added")
				continue
			}
			if len(mods) >= maxMods {
				return nil, nil, fmt.Errorf("%s: already lists %d mods", FileName, maxMods)
			}
			entry, err = newEntry(source)
			if err != nil {
				return nil, nil, err
			}
			note = []string{"added " + source.ID + " " + source.Release.Version + "; write its summary"}
		} else {
			note, err = entry.update(source)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %s: %w", FileName, source.ID, err)
			}
		}
		if len(note) == 0 {
			continue
		}
		raw, err := entry.value()
		if err != nil {
			return nil, nil, err
		}
		if at < 0 {
			mods = append(mods, raw)
		} else {
			mods[at] = raw
		}
		notes, changed = append(notes, note...), true
	}
	if !changed {
		return nil, notes, nil
	}
	encoded, err := encode(mods)
	if err != nil {
		return nil, nil, err
	}
	document.set("mods", encoded)
	out, err := document.value()
	if err != nil {
		return nil, nil, err
	}
	if err := out.Indent(jsontext.WithIndent("  "), verbatim); err != nil {
		return nil, nil, err
	}
	return append(out, '\n'), notes, nil
}

func newEntry(source Source) (object, error) {
	name := source.Name
	if name == "" || utf8.RuneCountInString(name) > 60 {
		name = Placeholder + "NAME"
	}
	var entry object
	for _, field := range []struct {
		name  string
		value any
	}{
		{"id", source.ID}, {"target", source.Target}, {"name", name},
		{"summary", Placeholder + "SUMMARY"}, {"release", source.Release},
	} {
		value, err := encode(field.value)
		if err != nil {
			return nil, err
		}
		entry.set(field.name, value)
	}
	if len(source.TestedBuilds) > 0 {
		value, err := encode(source.TestedBuilds)
		if err != nil {
			return nil, err
		}
		entry.set("testedBuilds", value)
	}
	return entry, nil
}

// update moves the entry to the release of the source.
func (entry *object) update(source Source) ([]string, error) {
	var notes []string
	var current Release
	currentRaw := entry.get("release")
	if currentRaw != nil {
		if err := json.Unmarshal(currentRaw, &current); err != nil {
			return nil, fmt.Errorf("release: %w", err)
		}
	}
	if current != source.Release {
		if err := entry.rotate(currentRaw, source.Release.Version); err != nil {
			return nil, err
		}
		value, err := encode(source.Release)
		if err != nil {
			return nil, err
		}
		entry.set("release", value)
		notes = append(notes, fmt.Sprintf("%s: release %s (%s) -> %s (%s)", source.ID, current.Version, current.Tag, source.Release.Version, source.Release.Tag))
	}
	var builds []string
	if raw := entry.get("testedBuilds"); raw != nil {
		if err := json.Unmarshal(raw, &builds); err != nil {
			return nil, fmt.Errorf("testedBuilds: %w", err)
		}
	}
	if !slices.Equal(builds, source.TestedBuilds) {
		if len(source.TestedBuilds) == 0 {
			entry.remove("testedBuilds")
		} else {
			value, err := encode(source.TestedBuilds)
			if err != nil {
				return nil, err
			}
			entry.set("testedBuilds", value, "release", "previous")
		}
		notes = append(notes, source.ID+": testedBuilds updated")
	}
	return notes, nil
}

// rotate puts the release being replaced into previous, which holds only
// releases older than the new one, newest first and each version once.
func (entry *object) rotate(current jsontext.Value, next string) error {
	limit, err := semver.StrictNewVersion(next)
	if err != nil {
		return err
	}
	older, err := list(entry.get("previous"))
	if err != nil {
		return fmt.Errorf("previous: %w", err)
	}
	if current != nil {
		older = append([]jsontext.Value{current}, older...)
	}
	type item struct {
		version *semver.Version
		raw     jsontext.Value
	}
	var kept []item
	for _, raw := range older {
		var release Release
		if err := json.Unmarshal(raw, &release); err != nil {
			return fmt.Errorf("previous: %w", err)
		}
		version, err := semver.StrictNewVersion(release.Version)
		if err != nil {
			return fmt.Errorf("previous: version %q: %w", release.Version, err)
		}
		if version.LessThan(limit) && !slices.ContainsFunc(kept, func(i item) bool { return i.version.Equal(version) }) {
			kept = append(kept, item{version, raw})
		}
	}
	slices.SortStableFunc(kept, func(a, b item) int { return b.version.Compare(a.version) })
	if len(kept) == 0 {
		entry.remove("previous")
		return nil
	}
	values := make([]jsontext.Value, 0, maxPrevious)
	for _, i := range kept[:min(len(kept), maxPrevious)] {
		values = append(values, i.raw)
	}
	encoded, err := encode(values)
	if err != nil {
		return err
	}
	entry.set("previous", encoded, "release")
	return nil
}
