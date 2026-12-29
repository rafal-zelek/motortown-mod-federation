package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("%s = %q, want %q", path, data, want)
	}
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %q absent, got %v", path, err)
	}
}

func TestInstallConflictAndModifiedUninstall(t *testing.T) {
	root := temp(t)
	target := Target{Root: root}
	ctx := context.Background()
	mapping := []manifest.ManagedPath{{Source: "payload", Target: "Mods/example", Strategy: ownership.Directory}}
	data := map[string]string{"payload/owned.dll": "dll", "payload/keep.dll": "orig"}
	a := fixture(t, "test.a", mapping, data)
	b := fixture(t, "test.b", mapping, data)
	index, err := Apply(ctx, a, target, ConfigValues{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ctx, b, target, ConfigValues{}); err == nil {
		t.Fatal("overlapping root accepted")
	}
	modified := filepath.Join(root, "Mods/example/keep.dll")
	put(t, modified, "modified")
	tx, err := Begin(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	_, warn, err := tx.Prepare(nil, []string{"test.a"}, index)
	if err != nil || len(warn) != 1 || !strings.Contains(warn[0], "keep.dll") {
		t.Fatalf("prepare: %v, %v", warn, err)
	}
	if err := tx.Commit(nil); err != nil {
		t.Fatal(err)
	}
	wantFile(t, modified, "modified")
	absent(t, filepath.Join(root, "Mods/example/owned.dll"))
}

func TestInstallSharedSettings(t *testing.T) {
	root := temp(t)
	ctx := context.Background()
	target := Target{Root: root}
	ini := filepath.Join(root, "ue4ss/settings.ini")
	lines := filepath.Join(root, "ue4ss/mods.txt")
	put(t, ini, "; header\r\n[Debug]\r\nHotReload= 0\r\nOther=yes\r\n")
	put(t, lines, "Existing : 1\n")
	mapping := []manifest.ManagedPath{
		{Source: "default.ini", Target: "ue4ss/settings.ini", Strategy: ownership.INIKeys, Keys: []string{"HotReload"}},
		{Source: "mods.txt", Target: "ue4ss/mods.txt", Strategy: ownership.OwnedLines, Lines: []string{"Existing : 1", "New : 1"}},
	}
	data := map[string]string{"default.ini": "[Debug]\nHotReload=1\n", "mods.txt": "Existing : 1\nNew : 1\n"}
	a := fixture(t, "test.a", mapping, data)
	b := fixture(t, "test.b", mapping[:1], data)
	index, err := Apply(ctx, a, target, ConfigValues{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ctx, b, target, ConfigValues{}); err == nil {
		t.Fatal("overlapping INI key accepted")
	}
	wantFile(t, ini, "; header\r\n[Debug]\r\nHotReload=1\r\nOther=yes\r\n")
	wantFile(t, lines, "Existing : 1\nNew : 1\n")
	put(t, ini, "; header\r\n[Debug]\r\nHotReload=1\r\nOther=changed\r\n")
	if err := Uninstall(ctx, index, target); err != nil {
		t.Fatal(err)
	}
	wantFile(t, ini, "; header\r\n[Debug]\r\nHotReload= 0\r\nOther=changed\r\n")
	wantFile(t, lines, "Existing : 1\n")
}

func TestInterruptedTransactionRecovery(t *testing.T) {
	ctx := context.Background()
	root, project := temp(t), temp(t)
	target := Target{Root: root}
	payload := filepath.Join(root, "Mods/example/file")
	desired := filepath.Join(project, "motortown.toml")
	lock := filepath.Join(project, "motortown.lock")
	put(t, desired, "previous desired")
	put(t, lock, "previous lock")
	tx, err := Begin(ctx, target, desired, lock)
	if err != nil {
		t.Fatal(err)
	}
	changes := []change{{Path: payload, Data: []byte("new payload"), Mode: 0644}, {Path: desired, Data: []byte("new desired"), Mode: 0600}, {Path: lock, Data: []byte("new lock"), Mode: 0600}}
	j, err := tx.makeJournal(changes)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.writeJournal(j); err != nil {
		t.Fatal(err)
	}
	// Recreate the durable state after activating the payload and desired file,
	// ahead of replacing the lock. A new process must roll back both activations.
	for i, entry := range j.Entries {
		if err := os.Mkdir(entry.StateDir, 0700); err != nil {
			t.Fatal(err)
		}
		if entry.Existing {
			if err := copyPath(ctx, entry.Path, entry.Backup); err != nil {
				t.Fatal(err)
			}
		}
		put(t, entry.Stage, string(changes[i].Data))
	}
	j.Phase, j.Count = "activating", 2
	if err := tx.writeJournal(j); err != nil {
		t.Fatal(err)
	}
	for _, parent := range j.Parents {
		if err := os.Mkdir(parent, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range j.Entries[:j.Count] {
		if err := replace(entry.Stage, entry.Path); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Close(); err != nil {
		t.Fatal(err)
	}
	tx, err = Begin(ctx, target, desired, lock)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	absent(t, filepath.Join(root, "Mods"))
	absent(t, filepath.Join(root, ".mtpm", journalName))
	wantFile(t, desired, "previous desired")
	wantFile(t, lock, "previous lock")
	pkg := fixture(t, "test.a", []manifest.ManagedPath{{Source: "file", Target: "Mods/example/file", Strategy: ownership.File}}, map[string]string{"file": "new payload"})
	if _, _, err := tx.Prepare([]Package{{Archive: pkg}}, nil, ownership.Index{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit([]MetadataFile{{Path: desired, Data: []byte("new desired")}, {Path: lock, Data: []byte("new lock")}}); err != nil {
		t.Fatal(err)
	}
	wantFile(t, payload, "new payload")
	wantFile(t, desired, "new desired")
	wantFile(t, lock, "new lock")
}

func TestMetadataPreconditionProtectsTarget(t *testing.T) {
	ctx := context.Background()
	root, project := temp(t), temp(t)
	target := Target{Root: root}
	pkg := fixture(t, "test.a", []manifest.ManagedPath{{Source: "file", Target: "Mods/example/file", Strategy: ownership.File}}, map[string]string{"file": "new payload"})
	desired := filepath.Join(project, "motortown.toml")
	tx, err := Begin(ctx, target, desired)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	if _, _, err := tx.Prepare([]Package{{Archive: pkg}}, nil, ownership.Index{}); err != nil {
		t.Fatal(err)
	}
	put(t, desired, "operator edit")
	expected := ownership.Hash([]byte("previous desired"))
	if err := tx.Commit([]MetadataFile{{Path: desired, Data: []byte("new desired"), ExpectedSHA256: &expected}}); err == nil {
		t.Fatal("changed desired file overwritten")
	}
	absent(t, filepath.Join(root, "Mods"))
	wantFile(t, desired, "operator edit")
}

func TestRejectTargetSymlinkAndOverlappingMappings(t *testing.T) {
	root, outside := temp(t), temp(t)
	if err := os.Symlink(outside, filepath.Join(root, "mods")); err != nil {
		t.Fatal(err)
	}
	target := Target{Root: root}
	ctx := context.Background()
	mapping := manifest.ManagedPath{Source: "file", Target: "mods/file", Strategy: ownership.File}
	files := map[string]string{"file": "payload"}
	pkg := fixture(t, "test.a", []manifest.ManagedPath{mapping}, files)
	if _, err := Apply(ctx, pkg, target, ConfigValues{}); err == nil {
		t.Fatal("symlinked target accepted")
	}
	absent(t, filepath.Join(outside, "file"))
	directory := manifest.ManagedPath{Source: "payload", Target: "other", Strategy: ownership.Directory}
	child := manifest.ManagedPath{Source: "file", Target: "other/file", Strategy: ownership.File}
	pkg = fixture(t, "test.a", []manifest.ManagedPath{directory, child}, map[string]string{
		"payload/file": "directory payload", "file": "independent payload",
	})
	if _, err := Apply(ctx, pkg, target, ConfigValues{}); err == nil || !strings.Contains(err.Error(), "overlapping managed target") {
		t.Fatalf("nested mappings: %v", err)
	}
}

func TestUpgradeDirectoryAndSharedMetadata(t *testing.T) {
	root := temp(t)
	target := Target{Root: root}
	ctx := context.Background()
	mapping := []manifest.ManagedPath{{Source: "payload", Target: "mods/mod", Strategy: ownership.Directory}}
	a := fixture(t, "test.a", mapping, map[string]string{"payload/file": "initial", "payload/stale": "old"})
	b := fixture(t, "test.a", mapping, map[string]string{"payload/file": "upgraded"})
	if _, err := Apply(ctx, a, target, ConfigValues{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ctx, b, target, ConfigValues{}); err != nil {
		t.Fatal(err)
	}
	wantFile(t, filepath.Join(root, "mods/mod/file"), "upgraded")
	absent(t, filepath.Join(root, "mods/mod/stale"))
}

func TestTransactionRejectsUnauthorizedExternalPath(t *testing.T) {
	ctx := context.Background()
	root, project := temp(t), temp(t)
	external := filepath.Join(project, "outside.json")
	put(t, external, "original")
	tx, err := Begin(ctx, Target{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	if _, _, err := tx.Prepare(nil, nil, ownership.Index{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit([]MetadataFile{{Path: external, Data: []byte("overwrite")}}); err == nil {
		t.Fatal("unauthorized external metadata path accepted")
	}
	wantFile(t, external, "original")
}

func TestBinaryPreconditionProtectsOperatorChanges(t *testing.T) {
	ctx := context.Background()
	root := temp(t)
	target := Target{Root: root}
	mapping := []manifest.ManagedPath{{Source: "payload", Target: "mods/mod", Strategy: ownership.Directory}}
	a := fixture(t, "test.a", mapping, map[string]string{"payload/file": "initial"})
	b := fixture(t, "test.a", mapping, map[string]string{"payload/file": "upgraded"})
	index, err := Apply(ctx, a, target, ConfigValues{})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := Begin(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	if _, _, err := tx.Prepare([]Package{{Archive: b}}, nil, index); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "mods/mod/file")
	put(t, file, "operator edit")
	if err := tx.Commit(nil); err == nil {
		t.Fatal("changed binary tree overwritten")
	}
	wantFile(t, file, "operator edit")
}

func TestInstallEffectiveConfigWithDisjointMappings(t *testing.T) {
	root := temp(t)
	target := Target{Root: root}
	ctx := context.Background()
	const id = "test.config"
	const configPath = "mtmod/config/" + id + ".json"
	const schema = `{"type":"object","properties":{"network":{"type":"object","properties":{"port":{"type":"integer"},"host":{"type":"string"}}}}}`
	configFile := filepath.Join(root, configPath)
	put(t, configFile, `{"operator":true}`)
	pkg := manifest.PackageManifest{
		Schema: "motortown/package/v1", ID: id, Version: "1.0.0", Engine: manifest.Engine{Game: "MotorTown"},
		Features: map[string]manifest.Feature{"logging": {Type: "boolean", Default: true}, "debug": {Type: "boolean"}},
		Config: manifest.PackageConfig{
			Schema: "config/schema.json", SchemaSHA256: ownership.Hash([]byte(schema)), Defaults: "config/defaults.toml",
			Render: []manifest.ConfigRender{{Path: configPath, Format: "json", Keys: map[string]string{
				"/config": "config:", "/features": "feature.",
			}}},
		},
		ManagedPaths: []manifest.ManagedPath{
			{Source: "payload", Target: "ue4ss/Mods/Sample", Strategy: ownership.Directory},
			{Source: "wrapper", Target: "sample-wrapper", Strategy: ownership.File},
			{Source: "config/effective.json", Target: configPath, Strategy: ownership.JSONKeys, Keys: []string{"/config", "/features"}},
		},
	}
	path, artifact := writeArchive(t, pkg, map[string]string{
		"payload/Scripts/main.lua": "-- sample",
		"wrapper":                  "wrapper",
		"config/schema.json":       schema,
		"config/defaults.toml":     "[network]\nport = 1000\nhost = 'localhost'\n",
		"config/effective.json":    `{"features":{},"config":{}}`,
	})
	artifact.ConfigSchema = &manifest.ReleaseAsset{Asset: pkg.Config.Schema, Size: int64(len(schema)), SHA256: pkg.Config.SchemaSHA256}
	verified, err := VerifyArchive(path, artifact)
	if err != nil {
		t.Fatal(err)
	}
	index, err := Apply(ctx, verified, target, ConfigValues{
		Values:   map[string]any{"network": map[string]any{"port": 2468}},
		Features: map[string]bool{"debug": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "ue4ss/Mods/Sample/Scripts/main.lua")
	wrapper := filepath.Join(root, "sample-wrapper")
	wantFile(t, script, "-- sample")
	wantFile(t, wrapper, "wrapper")
	wantFile(t, configFile, `{
  "config": {
    "network": {
      "host": "localhost",
      "port": 2468
    }
  },
  "features": {
    "debug": true,
    "logging": true
  },
  "operator": true
}
`)
	if err := Uninstall(ctx, index, target); err != nil {
		t.Fatal(err)
	}
	absent(t, script)
	absent(t, wrapper)
	wantFile(t, configFile, "{\n  \"operator\": true\n}\n")
}

// expiringContext is cancelled after a number of checks, as a signal can arrive
// between any two steps of a commit.
type expiringContext struct {
	context.Context
	checks *int
}

func (c expiringContext) Err() error {
	if *c.checks--; *c.checks < 0 {
		return context.Canceled
	}
	return nil
}

func TestCancelledCommitLeavesNothingHalfDone(t *testing.T) {
	for allowed := range 20 {
		root := temp(t)
		first, second := filepath.Join(root, "a"), filepath.Join(root, "b")
		put(t, first, "old a")
		put(t, second, "old b")
		tx, err := Begin(context.Background(), Target{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := tx.Prepare(nil, nil, ownership.Index{}); err != nil {
			t.Fatal(err)
		}
		checks := allowed
		tx.ctx = expiringContext{context.Background(), &checks}
		err = tx.Commit([]MetadataFile{{Path: first, Data: []byte("new a")}, {Path: second, Data: []byte("new b")}})
		if err := tx.Close(); err != nil {
			t.Fatal(err)
		}
		if err == nil {
			wantFile(t, first, "new a")
			wantFile(t, second, "new b")
			return
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		wantFile(t, first, "old a")
		wantFile(t, second, "old b")
		absent(t, filepath.Join(root, ".mtpm", journalName))
	}
	t.Fatal("commit never completed")
}
