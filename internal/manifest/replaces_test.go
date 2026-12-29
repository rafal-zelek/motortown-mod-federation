package manifest

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestValidateReplaces(t *testing.T) {
	for _, names := range [][]string{nil, {"ProductionExport", "ProductionExportReload"}, {"a", "my-mod_2.0", strings.Repeat("a", 64)}} {
		if err := ValidateReplaces(names); err != nil {
			t.Errorf("%q: %v", names, err)
		}
	}
	many := make([]string, maxReplaces+1)
	for i := range many {
		many[i] = fmt.Sprintf("mod%d", i)
	}
	bad := [][]string{many, {""}, {"."}, {".."}, {"../x"}, {"a/b"}, {`a\b`}, {"a b"}, {"a;b"}, {"a:1"}, {"a."}, {".a"},
		{"CON"}, {"nul.txt"}, {"mod\x1b"}, {"mod\n"}, {"zażółć"}, {strings.Repeat("a", 65)}, {"Old", "old"}, {"MTModHost"}, {"mtmodhost"}}
	for _, name := range reservedUE4SSMods {
		bad = append(bad, []string{name})
	}
	for _, names := range bad {
		err := ValidateReplaces(names)
		if err == nil {
			t.Errorf("accepted %q", names)
		} else if strings.ContainsAny(err.Error(), "\x1b\n") {
			t.Errorf("unescaped error %q", err)
		}
	}
}

func TestReplacesRoundTrip(t *testing.T) {
	pkg, err := ParsePackage([]byte(fixture(t, "mod.toml")))
	if err != nil {
		t.Fatal(err)
	}
	without, err := CanonicalPackage(pkg)
	if err != nil || bytes.Contains(without, []byte("replaces")) {
		t.Fatalf("absent field changed the manifest: %v", err)
	}
	pkg.Replaces = []string{"ProductionExport"}
	with, err := CanonicalPackage(pkg)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParsePackage(with)
	if err != nil || len(parsed.Replaces) != 1 || parsed.Replaces[0] != "ProductionExport" {
		t.Fatalf("%+v %v", parsed.Replaces, err)
	}
	again, err := CanonicalPackage(parsed)
	if err != nil || !bytes.Equal(with, again) {
		t.Fatalf("round trip: %v", err)
	}
	// The release signs the manifest hash, so the list is covered by it.
	if SHA256(with) == SHA256(without) {
		t.Fatal("replaces is not part of the signed digest")
	}
	// A hand-written manifest is rejected by the parser too.
	pkg.Replaces = []string{"../x"}
	raw, err := toml.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParsePackage(raw); err == nil {
		t.Fatal("accepted traversal")
	}
}
