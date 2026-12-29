package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
)

func rotateTrust(args []string, out, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "rotate" {
		return fmt.Errorf("usage: mtpm trust rotate --current PATH --candidate PATH --signature PATH --authority PATH")
	}
	flags := flag.NewFlagSet("trust rotate", flag.ContinueOnError)
	flags.SetOutput(stderr)
	current := flags.String("current", "", "installed trusted keyring")
	candidate := flags.String("candidate", "", "candidate keyring")
	signature := flags.String("signature", "", "detached candidate keyring signature")
	authority := flags.String("authority", "", "independently pinned Ed25519 policy authority public key")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *current == "" || *candidate == "" || *signature == "" || *authority == "" || flags.NArg() != 0 {
		return fmt.Errorf("usage: mtpm trust rotate --current PATH --candidate PATH --signature PATH --authority PATH")
	}
	revision, err := signing.RotateKeyring(*current, *candidate, *signature, *authority)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Installed trust policy revision %d\n", revision)
	return nil
}
