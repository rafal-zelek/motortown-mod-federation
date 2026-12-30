package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/termtext"
	hostruntime "github.com/rafal-zelek/motortown-mod-federation/runtime"
)

// reloadCommand is dispatched by `case "reload": return reloadCommand(ctx,args,out,stderr)`.
func reloadCommand(ctx context.Context, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("reload", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "game root")
	timeout := flags.Duration("timeout", 10*time.Second, "acknowledgement timeout")
	positional, err := parse(flags, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || *timeout <= 0 {
		return errors.New("usage: mtmod reload ID [--root DIR] [--timeout 10s]")
	}
	id := positional[0]
	if strings.ContainsAny(id, "/\\:") || strings.Contains(id, "..") || id == "" {
		return errors.New("invalid mod id")
	}
	// This module is installed only with hot_reload; never enable a watcher here.
	dev := filepath.Join(*root, "MotorTown", "Binaries", "Win64", "ue4ss", "Mods", "MTModHost", "Scripts", "dev.lua")
	if _, err := os.Stat(dev); err != nil {
		return errors.New("reload requires [runtime] hot_reload = true in motortown.toml; run mtpm install and restart the game or server")
	}
	directory := filepath.Join(*root, "mtmod", "control")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	unlock, err := hostruntime.LockControl(filepath.Join(directory, "reload.lock"))
	if err != nil {
		return fmt.Errorf("another reload is pending: %w", err)
	}
	defer unlock()

	// A mod that mtpm installed from a working copy gets its files first.
	synced, err := commands.Service{}.SyncDev(ctx, *root, id)
	if err != nil {
		return err
	}
	if synced.Path != "" {
		fmt.Fprintln(out, termtext.Line(id+" "+synced.String()))
	}

	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	token := hex.EncodeToString(nonce)
	data, _ := json.Marshal(struct {
		Protocol int    `json:"protocol"`
		ID       string `json:"id"`
		Token    string `json:"token"`
		Expires  int64  `json:"expires"`
	}{hostruntime.Protocol, id, token, time.Now().Add(*timeout).Unix() + 1})
	staged := filepath.Join(directory, "reload-request.tmp")
	request := filepath.Join(directory, "reload-request.json")
	if err := os.WriteFile(staged, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(staged, request); err != nil {
		return err
	}
	defer os.Remove(request)
	reply := filepath.Join(directory, "reload-"+token+".json")
	defer os.Remove(reply)
	timer := time.NewTimer(*timeout)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var malformed error
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			if malformed != nil {
				return malformed
			}
			return errors.New("reload acknowledgement unavailable; no successful reload confirmed")
		case <-ticker.C:
			data, err := os.ReadFile(reply)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			var result struct {
				Protocol int    `json:"protocol"`
				Token    string `json:"token"`
				ID       string `json:"id"`
				Status   string `json:"status"`
				Message  string `json:"message"`
			}
			if err := json.Unmarshal(data, &result); err != nil {
				// The host may still be writing the file: read it again until the timeout.
				malformed = fmt.Errorf("malformed runtime acknowledgement: %w", err)
				continue
			}
			if result.Protocol != hostruntime.Protocol {
				return fmt.Errorf("runtime protocol mismatch: CLI requires %d, host reports %d; update the CLI or runtime", hostruntime.Protocol, result.Protocol)
			}
			if result.Token != token || result.ID != id {
				return errors.New("runtime acknowledgement does not match the requested token and exact mod id")
			}
			if result.Status != "ok" {
				return fmt.Errorf("runtime refused reload: %s", result.Message)
			}
			_, err = fmt.Fprintf(out, "%s reloaded\n", id)
			return err
		}
	}
}
