package ownership

import "testing"

func TestOwnershipConflicts(t *testing.T) {
	for name, claims := range map[string][]Claim{
		"binary ancestor":   {{Package: "a", Path: "mods/Example", Kind: Directory}, {Package: "b", Path: "mods/Example/settings.ini", Kind: INIKeys, Key: "debug\noption"}},
		"case alias parent": {{Package: "a", Path: "Mods/A", Kind: Directory}, {Package: "b", Path: "mods/B", Kind: Directory}},
		"ini key alias":     {{Package: "a", Path: "settings.ini", Kind: INIKeys, Key: "debug\noption"}, {Package: "b", Path: "settings.ini", Kind: INIKeys, Key: "Debug\nOption"}},
		"json ancestor":     {{Package: "a", Path: "settings.json", Kind: JSONKeys, Key: "/option"}, {Package: "b", Path: "settings.json", Kind: JSONKeys, Key: "/option/nested"}},
	} {
		t.Run(name, func(t *testing.T) {
			if CheckConflict(Index{}, claims) == nil {
				t.Fatal("accepted overlapping claims")
			}
		})
	}
	disjoint := []Claim{{Package: "a", Path: "mods/a", Kind: Directory}, {Package: "a", Path: "mods/a/file", Kind: File}, {Package: "b", Path: "mods/b", Kind: Directory}, {Package: "a", Path: "settings.ini", Kind: INIKeys, Key: "debug\nfirst"}, {Package: "b", Path: "settings.ini", Kind: INIKeys, Key: "debug\nsecond"}}
	if err := CheckConflict(Index{}, disjoint); err != nil {
		t.Fatal(err)
	}
}

func TestJSONPreservesUnownedValues(t *testing.T) {
	doc, err := ParseShared(JSONKeys, []byte(`{"operator":{"enabled":true},"package":{"count":5}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Set("/package/count", []byte("11"), true); err != nil {
		t.Fatal(err)
	}
	value, exists, err := doc.Get("/operator/enabled")
	if err != nil || !exists || string(value) != "true" {
		t.Fatalf("changed operator setting: %s, %v, %v", value, exists, err)
	}
	if _, err := ParseShared(JSONKeys, []byte(`{"key":1,"key":2}`)); err == nil {
		t.Fatal("accepted ambiguous duplicate keys")
	}
}
