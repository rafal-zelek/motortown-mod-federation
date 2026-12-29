package manifest

import (
	"fmt"
	"slices"
	"strings"
)

// The two programs of the game that mods can run in.
const (
	Client    = "client"
	Dedicated = "dedicated"
)

// Kind is the program this target is for. Files written before there was a
// choice leave it out and mean the dedicated server.
func (t Target) Kind() string {
	if t.Type == "" {
		return Dedicated
	}
	return t.Type
}

// TargetKinds lists the programs the package runs in; none declared means the
// dedicated server.
func (p PackageManifest) TargetKinds() []string {
	if len(p.Targets) == 0 {
		return []string{Dedicated}
	}
	return p.Targets
}

// CheckTarget refuses a package that is not for the program of target.
func (p PackageManifest) CheckTarget(target Target) error {
	if slices.Contains(p.TargetKinds(), target.Kind()) {
		return nil
	}
	return fmt.Errorf("this mod is for target %q, but the profile's [target] type is %q", strings.Join(p.TargetKinds(), ", "), target.Kind())
}

// ParseTargets checks a list of targets that an author wrote.
func ParseTargets(targets []string) ([]string, error) {
	for i, target := range targets {
		if target != Client && target != Dedicated || slices.Contains(targets[:i], target) {
			return nil, fmt.Errorf("expected %q, %q or both, got %q", Client, Dedicated, targets)
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("expected %q, %q or both", Client, Dedicated)
	}
	return targets, nil
}

func validateTargets(pkg PackageManifest) error {
	if pkg.Targets != nil {
		if _, err := ParseTargets(pkg.Targets); err != nil {
			return fmt.Errorf("targets: %w", err)
		}
	}
	if len(pkg.TestedClientEXEs) > 0 && !slices.Contains(pkg.TargetKinds(), Client) {
		return fmt.Errorf("tested_client_exes: only for a mod with target %q", Client)
	}
	return nil
}
