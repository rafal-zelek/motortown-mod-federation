package client_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/rafal-zelek/motortown-mod-federation/client"
)

// installFirst installs the first mod of a repository. accept asks the player
// about one blocker.
func installFirst(ctx context.Context, mods *client.Client, game, link string, accept func(client.Blocker) bool) error {
	catalog, err := mods.Catalog(ctx, link)
	if err != nil {
		return err
	}
	if len(catalog.Mods) == 0 {
		return nil
	}
	plan, err := mods.Plan(ctx, game, catalog.Install(catalog.Mods[0]))
	if err != nil {
		return err
	}
	var decisions client.Decisions
	for {
		result, err := mods.Apply(ctx, plan, decisions, func(p client.Progress) {
			fmt.Println(p.Step, p.Done, p.Total)
		})
		if err == nil {
			fmt.Println("installed", result.Mod, result.Version, "from", result.Repository)
			return nil
		}
		var stopped *client.Error
		if !errors.As(err, &stopped) || len(stopped.Blockers) == 0 {
			return err
		}
		for _, blocker := range stopped.Blockers {
			// The other mods that come with it, or a risk of one file. A missing
			// attestation, for one, is never waivable.
			if blocker.Kind != client.KindMorePackages && !blocker.Waivable() || !accept(blocker) {
				return err
			}
			if !plan.Confirm(blocker) {
				decisions.Accept(blocker)
			}
		}
	}
}

func Example() {
	settings, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	mods, err := client.New(client.Options{Dir: filepath.Join(settings, "MotorTownCompanion", "mods")})
	if err != nil {
		log.Fatal(err)
	}
	game := `C:\Program Files (x86)\Steam\steamapps\common\Motor Town`
	accept := func(b client.Blocker) bool { return false } // show a dialog here
	if err := installFirst(context.Background(), mods, game, "https://github.com/author/mods", accept); err != nil {
		log.Print(client.KindOf(err), ": ", err)
	}
}
