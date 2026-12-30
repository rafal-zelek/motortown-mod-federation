package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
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
func (s Service) verification() *verification {
	name, err := os.Executable()
	if err != nil {
		return nil
	}
	digest, err := ownership.HashFile(name)
	if err != nil {
		return nil
	}
	return &verification{Installer: digest, Strict: s.Strict}
}

const refreshLock = "run mtpm install without --locked once to refresh the lock"

// fileDigests computes, per locked package and the runtime, the digest of the
// files and settings an installation owns. The claims of a prepared install
// come from the verified packages and the profile, never from the target.
func fileDigests(claims []ownership.Claim) func(string) string {
	owned := make(map[string][]ownership.Claim)
	for _, claim := range claims {
		owned[claim.Package] = append(owned[claim.Package], claim)
	}
	return func(id string) string { return ownership.Digest(owned[id]) }
}

// lockedDigests returns what the lock expects the target to hold, and false
// for a lock that records nothing for some package.
func lockedDigests(lock manifest.Lock) (map[string]string, bool) {
	digests := make(map[string]string, len(lock.Packages)+1)
	for _, pin := range lock.Packages {
		digests[pin.ID] = pin.FilesSHA256
	}
	if lock.Runtime != nil {
		digests[runtimePackageID] = lock.Runtime.FilesSHA256
	}
	for _, digest := range digests {
		if digest == "" {
			return digests, false
		}
	}
	return digests, true
}

// matchesLock reports whether the target holds exactly what the lock recorded.
// The ownership index only says where to look: a claim it adds, drops or
// rewrites changes the digest.
func matchesLock(root string, lock manifest.Lock, index ownership.Index) bool {
	expected, complete := lockedDigests(lock)
	if !complete {
		return false
	}
	owned := make(map[string][]ownership.Claim)
	for _, claim := range index.Claims {
		if _, locked := expected[claim.Package]; !locked {
			return false
		}
		owned[claim.Package] = append(owned[claim.Package], claim)
	}
	for id, want := range expected {
		if digest, err := ownership.TreeDigest(root, owned[id]); err != nil || digest != want {
			return false
		}
	}
	return true
}

// current reports whether the target still is what the last successful install
// verified: same desired file, lock and installer, and the files the lock
// recorded. Anything that cannot be checked here is left to the full install to
// report.
func (s Service) current(p *profile, index ownership.Index, state targetState) (bool, error) {
	now := s.verification()
	if now == nil || state.Verified == nil || *state.Verified != *now ||
		index.DesiredSHA256 != hash(p.desiredBytes) || index.LockSHA256 != hash(p.lockBytes) ||
		lockDisagreement(p.project, p.lock) != nil {
		return false, nil
	}
	if !matchesLock(p.target.Root, p.lock, index) {
		return false, nil
	}
	if s.Strict || p.project.Install.StrictCompatibility {
		// A game update can turn a tested client into an untested one.
		target, err := p.gameTarget()
		if err != nil || slices.ContainsFunc(p.lock.Packages, func(pin manifest.LockedPackage) bool { return pin.ClientEXESHA256 != target.ClientEXESHA256 }) {
			return false, nil
		}
	}
	drift, err := ownership.Drift(p.target.Root, index)
	if err != nil {
		return false, nil
	}
	unowned, err := ownership.Unowned(p.target.Root, index.Claims)
	if err != nil || len(drift) != len(unowned) {
		return false, nil
	}
	if len(unowned) > 0 {
		return false, fmt.Errorf("refusing to overwrite modified or unowned file %q", unowned[0])
	}
	return true, nil
}

// keepCurrent finishes a locked install without the network when nothing
// changed. It repeats the checks that depend on files mtpm does not own.
func (s Service) keepCurrent(p *profile, tx *install.Transaction, index ownership.Index, state targetState) (bool, error) {
	if current, err := s.current(p, index, state); !current || err != nil {
		return false, err
	}
	replaces := make(map[string][]string)
	for _, pin := range p.lock.Packages {
		if len(pin.Replaces) > 0 {
			replaces[pin.ID] = pin.Replaces
		}
	}
	if err := s.rejectLegacyMods(p.target.Root, replaces); err != nil {
		return true, err
	}
	if p.lock.Runtime != nil {
		if err := p.checkInstalledProgram(index); err != nil {
			return true, err
		}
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
		// A rewrite also restores the private mode. Windows has none.
		info, err := os.Lstat(file.Path)
		loose := err == nil && runtime.GOOS != "windows" && info.Mode().Perm() != 0600
		if loose || hash(file.Data) != *file.ExpectedSHA256 {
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
	if want, locked := project.Target.Kind(), lock.Target.Kind(); want != locked {
		found = append(found, fmt.Sprintf("target.type (%s, locked %s) differs", want, locked))
	}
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
		if !sameNames(project.Dependencies[id].KeepReplaced, pins[id].KeepReplaced) {
			found = append(found, id+": keep_replaced differ")
		}
	}
	for _, id := range slices.Sorted(maps.Keys(pins)) {
		if !needed[id] {
			found = append(found, id+" is locked but no longer declared")
		}
	}
	// The lock records the runtime that was built with this setting.
	if lock.Runtime != nil && lock.Runtime.HotReload != project.Runtime.HotReload {
		found = append(found, "runtime.hot_reload differs")
	}
	if len(found) > 0 {
		return disagreement(strings.Join(found, "\n  "))
	}
	return nil
}

// sameNames compares two lists of distinct mod directory names.
func sameNames(a, b []string) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(name string) bool { return !containsName(b, name) })
}

func containsName(names []string, name string) bool {
	return slices.ContainsFunc(names, func(other string) bool { return strings.EqualFold(other, name) })
}

func sameConfig(a, b map[string]any) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && bytes.Equal(left, right)
}
