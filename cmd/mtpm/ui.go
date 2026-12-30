package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/rafal-zelek/motortown-mod-federation/modsui"
)

const uiUsage = `Usage: mtpm ui [options]

  --game <folder>       the folder that contains MotorTown, for a game that is not
                        in a Steam library on Windows
  --dir <folder>        records and downloads; use one per game folder
  --listen <address>    loopback address, default 127.0.0.1:0 (any free port)
  --no-browser          only print the address
`

// showUI serves the Mods screens for the game client until ctx ends.
func showUI(ctx context.Context, args []string, out, stderr io.Writer, open func(string) error) error {
	flags := flag.NewFlagSet("ui", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(out, uiUsage) }
	game := flags.String("game", "", "game folder")
	dir := flags.String("dir", "", "records and downloads")
	listen := flags.String("listen", "127.0.0.1:0", "loopback address")
	noBrowser := flags.Bool("no-browser", false, "only print the address")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return errors.New("ui does not take positional arguments")
	}
	options := modsui.Options{App: "mtpm", Dir: *dir}
	if options.Dir == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("%w; choose a folder with --dir", err)
		}
		options.Dir = filepath.Join(config, "mtpm", "ui")
	}
	if *game != "" {
		root, err := filepath.Abs(*game)
		if err != nil {
			return err
		}
		if _, err := modsui.FindGame([]string{root}); err != nil {
			return fmt.Errorf("%s does not contain the game client", root)
		}
		options.FindGame = func() (string, error) { return modsui.FindGame([]string{root}) }
	} else if _, err := modsui.FindGame(modsui.SteamFolders()); err != nil {
		fmt.Fprintln(stderr, err, "Nothing can be installed without --game <folder>.")
	}
	return modsui.Serve(ctx, *listen, options, func(url string) {
		fmt.Fprintf(out, "%s\nKeep this running while you use the page. Ctrl-C stops it.\n", url)
		if *noBrowser {
			return
		}
		if err := open(url); err != nil {
			fmt.Fprintln(stderr, "Open the address in a browser:", err)
		}
	})
}
