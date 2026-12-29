package config

import (
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

func TestTypedRenderAndMigration(t *testing.T) {
	schema := []byte(`{"type":"object","properties":{"port":{"type":"integer","minimum":1}},"required":["port"],"additionalProperties":false}`)
	pkg := manifest.PackageManifest{ID: "test.config", Features: map[string]manifest.Feature{"enabled": {Type: "boolean", Default: true}}, Config: manifest.PackageConfig{
		Schema: "config/schema.json", SchemaSHA256: ownership.Hash(schema),
		Migrations: []manifest.ConfigMigration{{Rename: map[string]string{"old_port": "port"}}},
		Render:     []manifest.ConfigRender{{Path: "settings.ini", Format: "ini", Section: "server", Keys: map[string]string{"port": "port", "enabled": "feature.enabled"}}},
	}}
	values := DependencyConfig{Schema: schema, Values: map[string]any{"old_port": int64(2456)}}
	files, err := Render(pkg, values, manifest.Target{})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || len(files[0].Edits) != 2 || string(files[0].Edits[0].Value) != "true" || string(files[0].Edits[1].Value) != "2456" {
		t.Fatalf("unexpected render: %#v", files)
	}
	if err := ValidateArtifacts(pkg, DependencyConfig{Schema: schema}); err != nil {
		t.Fatal(err)
	}
	values.Values["old_port"] = "2456"
	if err := Validate(pkg, values); err == nil {
		t.Fatal("accepted a string port")
	}
	values.Values = map[string]any{"port": 1, "unknown": true}
	if err := Validate(pkg, values); err == nil {
		t.Fatal("accepted an unknown config key")
	}
	values.Features = map[string]bool{"unknown": true}
	if err := Validate(pkg, values); err == nil || !strings.Contains(err.Error(), "unknown feature") {
		t.Fatalf("unexpected feature validation: %v", err)
	}
}

func TestSchemaCannotFetchRemoteRefs(t *testing.T) {
	schema := []byte(`{"$ref":"https://untrusted.invalid/schema.json"}`)
	pkg := manifest.PackageManifest{ID: "test.config", Config: manifest.PackageConfig{Schema: "config/schema.json", SchemaSHA256: ownership.Hash(schema)}}
	if err := ValidateArtifacts(pkg, DependencyConfig{Schema: schema}); err == nil || !strings.Contains(err.Error(), "external schema reference is forbidden") {
		t.Fatalf("unexpected validation: %v", err)
	}
}
