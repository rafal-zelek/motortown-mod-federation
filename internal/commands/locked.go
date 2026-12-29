package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
)

// verification describes what an install is checked with now. The executable
// stands for the validation rules and the bundled runtime it carries. Nil, when
// it cannot be read, makes every later locked install verify over the network.
func (s Service) verification() *ownership.Verification {
	name, err := os.Executable()
	if err != nil {
		return nil
	}
	digest, err := ownership.HashFile(name)
	if err != nil {
		return nil
	}
	return &ownership.Verification{Installer: digest, TrustRevision: s.TrustRevision, Strict: s.Strict}
}

// current reports whether the target still is what the last successful install
// verified: same desired file, lock, installer and trust policy revision, every
// locked signing key still trusted, and no drift in anything mtpm owns.
func (s Service) current(p *profile, index ownership.Index) bool {
	now := s.verification()
	if s.Keyring == nil || now == nil || index.Verified == nil || *index.Verified != *now ||
		s.Keyring.PolicyRevision() != s.TrustRevision ||
		index.DesiredSHA256 != hash(p.desiredBytes) || index.LockSHA256 != hash(p.lockBytes) {
		return false
	}
	for _, pin := range p.lock.Packages {
		if !s.Keyring.Usable("https://github.com/"+resolver.RepositoryName(pin.Source), pin.SignatureKey) {
			return false
		}
	}
	// Anything that cannot be checked here is left to the full install to report.
	drift, err := ownership.Drift(p.target.Root, index)
	return err == nil && len(drift) == 0
}

// keepCurrent finishes a locked install without the network when nothing
// changed. It repeats the checks that depend on files mtpm does not own.
func (s Service) keepCurrent(p *profile, tx *install.Transaction, index ownership.Index) (bool, error) {
	if !s.current(p, index) {
		return false, nil
	}
	if err := s.rejectLegacyMods(p.target.Root, index.Replaces); err != nil {
		return true, err
	}
	if p.lock.Runtime != nil {
		if err := rejectHostConflict(p.target.Root); err != nil {
			return true, err
		}
		if err := rejectDebugMods(p.target.Root); err != nil {
			return true, err
		}
		mods, err := installedRuntimeMods(p.target.Root)
		if err != nil {
			return true, err
		}
		if err := tx.EnsureDataDirs(mods); err != nil {
			return true, err
		}
	}
	updated, err := writeSecrets(p, tx, index)
	if err != nil {
		return true, err
	}
	note := ""
	if updated {
		note = "; secret settings updated"
	}
	s.printf("Installation is already current%s\n", note)
	return true, nil
}

// installedRuntimeMods reads the host's index, which drift has just verified.
func installedRuntimeMods(root string) ([]string, error) {
	name, err := ownership.SafePath(root, "mtmod/runtime-index.json")
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var index struct {
		Mods []string `json:"mods"`
	}
	err = json.Unmarshal(data, &index)
	return index.Mods, err
}

// writeSecrets applies secret values that changed since the install. Their
// sources are local, and neither the desired file nor the lock records them.
func writeSecrets(p *profile, tx *install.Transaction, index ownership.Index) (bool, error) {
	files, err := secretFiles(p, index, index)
	if err != nil {
		return false, err
	}
	defer clearMetadata(files)
	var changed []install.MetadataFile
	for _, file := range files {
		if hash(file.Data) != *file.ExpectedSHA256 {
			changed = append(changed, file)
		}
	}
	if len(changed) == 0 {
		return false, nil
	}
	if _, _, err := tx.Prepare(nil, nil, index); err != nil {
		return false, err
	}
	return true, tx.Commit(changed)
}

func disagreement(detail string) error {
	return errors.New("profile and lock disagree, and --locked installs only what the lock records:\n  " + detail +
		"\nRun install without --locked to update the lock from the profile, or restore the profile that belongs to this lock")
}

// lockDisagreement compares what the desired file declares with the lock,
// without the releases.
func lockDisagreement(project manifest.Project, lock manifest.Lock) error {
	pins := make(map[string]manifest.LockedPackage, len(lock.Packages))
	for _, pin := range lock.Packages {
		pins[pin.ID] = pin
	}
	var found []string
	needed := make(map[string]bool)
	var need func(string)
	need = func(id string) {
		if needed[id] {
			return
		}
		needed[id] = true
		for _, dependency := range pins[id].DependsOn {
			child, _, _ := strings.Cut(dependency, "@")
			need(child)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(project.Dependencies)) {
		need(id)
		dep := project.Dependencies[id]
		pin, locked := pins[id]
		if !locked {
			found = append(found, id+" is declared but not locked")
			continue
		}
		source := resolver.RepositoryName(dep.Source)
		if source == "" {
			source = resolver.RepositoryName(project.Source.Repository)
		}
		path := pin.PackagePath
		if path == "" {
			path = pin.ID
		}
		var fields []string
		if dep.Version != pin.Version {
			fields = append(fields, fmt.Sprintf("version (%s, locked %s)", dep.Version, pin.Version))
		}
		if source != resolver.RepositoryName(pin.Source) {
			fields = append(fields, "source")
		}
		if dep.PackagePath != "" && dep.PackagePath != path {
			fields = append(fields, "package_path")
		}
		if dep.Asset != "" && dep.Asset != pin.Asset {
			fields = append(fields, "asset")
		}
		if dep.Commit != "" && pin.Release != "ci-"+dep.Commit {
			fields = append(fields, "commit")
		}
		for name, value := range dep.Features {
			if locked, exists := pin.FeatureValues[name]; !exists || locked != value {
				fields = append(fields, "features")
				break
			}
		}
		if !sameConfig(dep.Config, pin.Config) {
			fields = append(fields, "config")
		}
		if len(fields) > 0 {
			found = append(found, id+": "+strings.Join(fields, ", ")+" differ")
		}
	}
	for _, id := range slices.Sorted(maps.Keys(pins)) {
		if !needed[id] {
			found = append(found, id+" is locked but no longer declared")
		}
	}
	if len(found) > 0 {
		return disagreement(strings.Join(found, "\n  "))
	}
	return nil
}

func sameConfig(a, b map[string]any) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && bytes.Equal(left, right)
}
