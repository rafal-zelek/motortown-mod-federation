package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/commands"
	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/termtext"
	"github.com/rafal-zelek/motortown-mod-federation/modsui"
	"golang.org/x/term"
)

const usage = `Usage: mtpm <command> [options]

  init [--target client|dedicated]
                         the default is the program found in the folder
  add <github-url@selector> [--feature name=bool] [--config key=value] [--allow fingerprint|no-scan|unknown-build]
  add --dev <folder> [--build <folder>] [--feature name=bool] [--config key=value]
                         install your own working copy, which nobody verified;
                         needs [runtime] hot_reload = true. --build is the folder
                         with the finished files next to the recipe, default mod
  verify [--locked]
  plan [--locked]
  install [--locked] [--allow fingerprint|no-scan|unknown-build]
                         --locked never writes the lock and needs no network
                         while the installation is already current
  update --check
  update <package-id> --to <exact-version> [--allow fingerprint|no-scan|unknown-build]
  outdated
  remove <package-id>
  uninstall
  prune [--profile]
  doctor
  security findings [--locked]
  auth <vt|github> [status|logout|--stdin]
  ui [--game folder]     install mods for the game client in the browser

Profile options: --file motortown.toml, --lockfile <path>, --strict,
                 --trusted-root <path>, --non-interactive, --vt-key-stdin
`

type repeated []string

func (r *repeated) String() string { return fmt.Sprint([]string(*r)) }
func (r *repeated) Set(value string) error {
	*r = append(*r, value)
	return nil
}

func main() {
	ctx, stop := signalContext()
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, termtext.Lines(err.Error()))
		os.Exit(1)
	}
}

// signalContext is cancelled by Ctrl-C and by SIGTERM, which Kubernetes and
// docker stop send. A cancelled install rolls back or leaves its journal.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func run(ctx context.Context, args []string, in *os.File, out, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(out, usage)
		return nil
	}
	command, args := args[0], args[1:]
	if command == "auth" {
		return authenticate(args, in, out, stderr)
	}
	if command == "ui" {
		return showUI(ctx, args, out, stderr, modsui.OpenURL)
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(out, usage) }
	path := flags.String("file", "motortown.toml", "desired file")
	lock := flags.String("lockfile", "", "lockfile")
	trustedRoot := flags.String("trusted-root", "", "Sigstore trusted root to use instead of the stored one")
	strict := flags.Bool("strict", false, "fail on compatibility warnings")
	flags.Bool("non-interactive", false, "accepted for older scripts; mtpm never asks")
	stdinVT := flags.Bool("vt-key-stdin", false, "use a one-time VirusTotal credential")
	var locked, check, pruneProfile *bool
	var to, target, dev, build *string
	var features, config, allow repeated
	allowFlag := func() {
		flags.Var(&allow, "allow", "accept a scan result by its fingerprint, no-scan, or unknown-build")
		flags.Var(&allow, "accept-finding", "older name of --allow")
	}
	switch command {
	case "init":
		target = flags.String("target", "", "client or dedicated")
	case "outdated", "remove", "uninstall", "doctor":
	case "add":
		flags.Var(&features, "feature", "feature override")
		flags.Var(&config, "config", "config override")
		dev = flags.String("dev", "", "folder with your creator-release.toml, or the recipe file")
		build = flags.String("build", "", "folder with the finished files, relative to the recipe")
		allowFlag()
	case "verify", "plan", "install", "security":
		locked = flags.Bool("locked", false, "use exact lock entries")
		if command == "install" {
			allowFlag()
		}
	case "update":
		check = flags.Bool("check", false, "report newer releases")
		to = flags.String("to", "", "exact version to install")
		allowFlag()
	case "prune":
		pruneProfile = flags.Bool("profile", false, "remove the operator project file along with generated metadata")
	default:
		return fmt.Errorf("unknown command %q", command)
	}
	positional, err := parseInterspersed(flags, args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	switch command {
	case "add", "remove":
		if command == "add" && *dev != "" {
			if len(positional) != 0 {
				return errors.New("add takes a GitHub address or --dev <folder>, not both")
			}
			if len(allow) > 0 {
				return errors.New("--allow records a decision about a release; a DEV mod has none")
			}
			break
		}
		if command == "add" && *build != "" {
			return errors.New("--build goes with --dev")
		}
		if len(positional) != 1 {
			return fmt.Errorf("%s requires one argument", command)
		}
	case "update":
		if *check && (len(positional) != 0 || *to != "") || !*check && (len(positional) != 1 || *to == "") {
			return errors.New("use update --check or update <package-id> --to <exact-version>")
		}
	case "security":
		if len(positional) != 1 || positional[0] != "findings" {
			return errors.New("use security findings")
		}
	default:
		if len(positional) != 0 {
			return fmt.Errorf("%s does not take positional arguments", command)
		}
	}
	if len(allow) > 0 && (locked != nil && *locked || check != nil && *check) {
		return errors.New("--allow records a decision in the settings file; use it without --locked and --check")
	}
	if command == "init" {
		return commands.Init(*path, *target)
	}
	svc := commands.Service{LockPath: *lock, Output: out, Strict: *strict, Allow: allow}
	network := command != "uninstall" && command != "prune" && command != "doctor"
	if network {
		svc.Trust = attest.NewVerifier(attest.Roots{Override: *trustedRoot})
		svc.Source = &github.Client{Trust: svc.Trust}
		if fromEnv := os.Getenv("MOTORTOWN_VT_API_KEY"); fromEnv != "" {
			svc.VTKey = credentials.Secret(fromEnv)
		} else if *stdinVT {
			provided, err := credentials.ReadStdin(in)
			if err != nil {
				return err
			}
			svc.VTKey = provided
		} else {
			svc.VTKey, _, _ = credentials.Resolve(credentials.ServiceVT, "default")
		}
		defer clear(svc.VTKey)
	}
	switch command {
	case "add":
		override, err := overrides(features, config)
		if err != nil {
			return err
		}
		if *dev != "" {
			return svc.AddDev(ctx, *path, *dev, *build, override)
		}
		source, err := resolver.ParseSourceURL(positional[0])
		if err != nil {
			return err
		}
		return svc.Add(ctx, *path, source, override)
	case "verify", "plan", "security":
		return svc.Inspect(ctx, *path, *locked, command == "plan", command == "security")
	case "install":
		return svc.Install(ctx, *path, *locked)
	case "update", "outdated":
		if command == "update" && !*check {
			return svc.UpdateTo(ctx, *path, positional[0], *to)
		}
		notices, err := svc.UpdateCheck(ctx, *path)
		if err != nil {
			return err
		}
		for _, notice := range notices {
			fmt.Fprintln(out, termtext.Line(notice.String()))
		}
		return nil
	case "remove":
		return svc.Remove(ctx, *path, positional[0])
	case "uninstall":
		return svc.Uninstall(ctx, *path)
	case "prune":
		return svc.Prune(ctx, *path, *pruneProfile)
	case "doctor":
		return svc.Doctor(*path)
	}
	return nil
}

// The standard flag package stops at the first positional argument.
func parseInterspersed(flags *flag.FlagSet, args []string) ([]string, error) {
	var options, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(positional, args[i+1:]...), flags.Parse(options)
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		options = append(options, arg)
		name, _, equals := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if option := flags.Lookup(name); !equals && option != nil {
			value, boolean := option.Value.(interface{ IsBoolFlag() bool })
			if !boolean || !value.IsBoolFlag() {
				if i+1 == len(args) || strings.HasPrefix(args[i+1], "--") {
					return nil, fmt.Errorf("flag %s requires a value", arg)
				}
				i++
				options = append(options, args[i])
			}
		}
	}
	return positional, flags.Parse(options)
}

func overrides(features, config []string) (commands.Overrides, error) {
	result := commands.Overrides{
		Features: make(map[string]bool), Config: make(map[string]any),
	}
	for _, argument := range features {
		name, value, ok := strings.Cut(argument, "=")
		if !ok || name == "" || (value != "true" && value != "false") {
			return result, fmt.Errorf("feature override must be name=true or name=false: %q", argument)
		}
		if _, exists := result.Features[name]; exists {
			return result, fmt.Errorf("duplicate feature override %q", name)
		}
		result.Features[name] = value == "true"
	}
	for _, argument := range config {
		name, raw, ok := strings.Cut(argument, "=")
		if !ok || name == "" || raw == "" {
			return result, fmt.Errorf("config override must be key=value: %q", argument)
		}
		field := map[string]any{}
		var value any = raw
		if err := toml.Unmarshal([]byte("value = "+raw), &field); err == nil && len(field) == 1 {
			value = field["value"]
		}
		current := result.Config
		parts := strings.Split(name, ".")
		for i, part := range parts {
			if part == "" {
				return result, fmt.Errorf("empty component in config key %q", name)
			}
			old, exists := current[part]
			if i == len(parts)-1 {
				if exists {
					return result, fmt.Errorf("duplicate or conflicting config override %q", name)
				}
				current[part] = value
				continue
			}
			if !exists {
				old = make(map[string]any)
				current[part] = old
			}
			next, ok := old.(map[string]any)
			if !ok {
				return result, fmt.Errorf("conflicting config override %q", name)
			}
			current = next
		}
	}
	return result, nil
}

func authenticate(args []string, in *os.File, out, stderr io.Writer) error {
	if len(args) < 1 || len(args) > 2 {
		return errors.New("use auth <vt|github> [status|logout|--stdin]")
	}
	var service, env string
	switch args[0] {
	case "vt":
		service, env = credentials.ServiceVT, "MOTORTOWN_VT_API_KEY"
	case "github":
		service, env = credentials.ServiceGitHub, "MOTORTOWN_GITHUB_TOKEN"
	default:
		return errors.New("auth service must be vt or github")
	}
	store := credentials.PlatformStore{}
	if len(args) == 2 {
		switch args[1] {
		case "status":
			status, err := credentials.AuthStatus(store, os.Getenv, service, "default")
			if err != nil {
				fmt.Fprintf(out, "%s available=false source=%s\n", status.Backend, status.Source)
				return err
			}
			fmt.Fprintf(out, "%s available=%t source=%s\n", status.Backend, status.Available, status.Source)
			return nil
		case "logout":
			return store.Delete(service, "default")
		case "--stdin":
			key, err := credentials.ReadStdin(in)
			defer clear(key)
			if err == nil {
				fmt.Fprintln(out, "One-time credential read")
			}
			return err
		default:
			return fmt.Errorf("unknown auth action %q", args[1])
		}
	}
	if !term.IsTerminal(int(in.Fd())) {
		return fmt.Errorf("credential prompt requires a terminal; set %s for the command", env)
	}
	fmt.Fprint(stderr, "Credential: ")
	key, err := term.ReadPassword(int(in.Fd()))
	fmt.Fprintln(stderr)
	defer clear(key)
	if err != nil {
		return err
	}
	if err := store.Set(service, "default", key); err != nil {
		return fmt.Errorf("%w; set %s for the command", err, env)
	}
	return nil
}
