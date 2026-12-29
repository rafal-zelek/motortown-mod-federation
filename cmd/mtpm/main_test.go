package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	for _, command := range []string{"init", "plan", "verify"} {
		if err := run(context.Background(), []string{command, "--file", path}, os.Stdin, &out, &out); err != nil {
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
