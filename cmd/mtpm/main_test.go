package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe/exetest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

func TestAssetFlagRejected(t *testing.T) {
	var out bytes.Buffer
	err := run(context.Background(), []string{
		"add", "https://github.com/publisher/repository/runtime@1.0.0", "--asset", "demo.zip",
	}, os.Stdin, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "flag provided but not defined: -asset") {
		t.Fatalf("add accepted legacy asset selection: %v", err)
	}
}

func TestInitAndReadOnlyPlan(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "server.toml")
	var out bytes.Buffer
	for _, command := range [][]string{{"init", "--target", "dedicated"}, {"plan"}, {"verify"}} {
		if err := run(context.Background(), append(command, "--file", path), os.Stdin, &out, &out); err != nil {
			t.Fatalf("%s: %v", command, err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "server.toml" {
		t.Fatalf("read-only commands created files: %v", entries)
	}
}

func TestInitChoosesTarget(t *testing.T) {
	for name, test := range map[string]struct {
		client, server bool
		args           []string
		want, problem  string
	}{
		"client found":  {client: true, want: "client"},
		"server found":  {server: true, want: "dedicated"},
		"flag wins":     {client: true, server: true, args: []string{"--target", "client"}, want: "client"},
		"flag alone":    {args: []string{"--target=dedicated"}, want: "dedicated"},
		"both found":    {client: true, server: true, problem: "pass --target client or --target dedicated"},
		"none found":    {problem: "pass --target client or --target dedicated"},
		"unknown value": {client: true, args: []string{"--target", "server"}, problem: `unknown target "server"`},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if test.client {
				exetest.WriteClient(t, root, nil)
			}
			if test.server {
				exetest.WriteServer(t, root, nil)
			}
			path := filepath.Join(root, "motortown.toml")
			var out bytes.Buffer
			err := run(context.Background(), append([]string{"init", "--file", path}, test.args...), os.Stdin, &out, &out)
			data, readErr := os.ReadFile(path)
			if test.problem != "" {
				if err == nil || !strings.Contains(err.Error(), test.problem) || !os.IsNotExist(readErr) {
					t.Fatalf("init: %v, file: %v", err, readErr)
				}
				return
			}
			if err != nil || readErr != nil {
				t.Fatal(err, readErr)
			}
			if project, err := manifest.ParseProject(data); err != nil || project.Target.Type != test.want {
				t.Fatalf("target %q, %v", project.Target.Type, err)
			}
		})
	}
}

func TestAllowNeedsCommandThatRecordsIt(t *testing.T) {
	for _, args := range [][]string{
		{"install", "--locked", "--allow", "no-scan"},
		{"install", "--locked", "--accept-finding", "abc"}, // the older name
		{"update", "--check", "--allow", "no-scan"},
	} {
		var out bytes.Buffer
		if err := run(context.Background(), args, os.Stdin, &out, &out); err == nil || !strings.Contains(err.Error(), "--allow records a decision") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

func TestAddDevArguments(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "motortown.toml")
	var out bytes.Buffer
	if err := run(context.Background(), []string{"init", "--target", "dedicated", "--file", path}, os.Stdin, &out, &out); err != nil {
		t.Fatal(err)
	}
	for want, args := range map[string][]string{
		"not both":              {"--dev", root, "you/mod@latest"},
		"--build goes with":     {"--build", "out", "you/mod@latest"},
		"a DEV mod has none":    {"--dev", root, "--allow", "no-scan"},
		"hot_reload = true":     {"--dev", root},
		"requires one argument": {},
	} {
		err := run(context.Background(), append([]string{"add", "--file", path}, args...), os.Stdin, &out, &out)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: got %v, want %s", args, err, want)
		}
	}
}
