package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe"
)

func TestUI(t *testing.T) {
	game := t.TempDir()
	program := filepath.Join(game, filepath.FromSlash(gameexe.Client))
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, []byte("game"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	opened := make(chan string, 1)
	done := make(chan error, 1)
	var out bytes.Buffer
	go func() {
		done <- showUI(ctx, []string{"--game", game, "--dir", t.TempDir()}, &out, io.Discard, func(url string) error { opened <- url; return nil })
	}()
	var address string
	select {
	case address = <-opened:
	case err := <-done:
		t.Fatal(err)
	}
	response, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 200 || !strings.Contains(string(page), "app.js") {
		t.Fatal(response.Status, string(page))
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), address+"\n") {
		t.Fatal(out.String())
	}
}

func TestUIRefusals(t *testing.T) {
	for _, args := range [][]string{{"--game", t.TempDir()}, {"--listen", "0.0.0.0:0"}, {"extra"}} {
		err := showUI(t.Context(), append([]string{"--dir", t.TempDir()}, args...), io.Discard, io.Discard, func(string) error {
			t.Error("opened a page with", args)
			return nil
		})
		if err == nil {
			t.Error("accepted", args)
		}
	}
}
