package compatibility

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

const (
	Tested       = "tested"
	Supported    = "supported"
	Untested     = "untested"
	Incompatible = "incompatible"
	Unknown      = "unknown"
)

type CompatibilityResult struct {
	Status         string
	Reason         string
	MatchedBuild   string
	Evidence       []string
	ContractSHA256 string
	Warn           bool
	// UntestedEXE is the SHA-256 of the client EXE, if the only doubt is that the
	// mod was not tested with it. The operator may accept that.
	UntestedEXE string
}

func (r CompatibilityResult) Check(strict bool) error {
	if strict && r.Warn {
		return fmt.Errorf("compatibility %s: %s.\n%s", r.Status, r.Reason, r.nextStep())
	}
	return nil
}

func (r CompatibilityResult) nextStep() string {
	const lenient = "install without --strict and install.strict_compatibility"
	switch {
	case r.Status == Incompatible:
		return "Use a version of the mod that supports this target"
	case r.Reason == noGameBuild:
		return "Set target.game_build in the settings file, or " + lenient
	}
	return "Use a version of the mod that was tested with it, or " + lenient
}

const noGameBuild = "target game build is unavailable"

// EligibleForLatestCompatible lets selection fall back when target information
// is missing. A known target outside every declared range is ineligible.
func (r CompatibilityResult) EligibleForLatestCompatible() bool {
	return r.Status == Tested || r.Status == Supported || r.Status == Untested ||
		r.Status == Unknown && r.MatchedBuild == ""
}

func Evaluate(pkg manifest.PackageManifest, target manifest.Target) CompatibilityResult {
	hash, hashErr := ContractSHA256(pkg)
	result := func(status, reason, build string, evidence ...string) CompatibilityResult {
		return CompatibilityResult{Status: status, Reason: reason, MatchedBuild: build, Evidence: evidence, ContractSHA256: hash, Warn: status != Tested && status != Supported}
	}
	if hashErr != nil {
		return result(Unknown, hashErr.Error(), "")
	}
	if target.Game == "" || pkg.Engine.Game == "" {
		return result(Unknown, "game identity is unavailable", "")
	}
	if !strings.EqualFold(pkg.Engine.Game, target.Game) {
		return result(Incompatible, fmt.Sprintf("requires game %s, target is %s", pkg.Engine.Game, target.Game), "")
	}
	if err := pkg.CheckTarget(target); err != nil {
		return result(Incompatible, err.Error(), "")
	}
	missing := ""
	if pkg.Engine.Loader != "" {
		switch {
		case target.Loader == "":
			missing = fmt.Sprintf("target loader is unavailable, package requires %s", pkg.Engine.Loader)
		case !strings.EqualFold(pkg.Engine.Loader, target.Loader):
			return result(Incompatible, fmt.Sprintf("requires loader %s, target is %s", pkg.Engine.Loader, target.Loader), "")
		}
	}
	if pkg.Engine.LoaderVersion != "" {
		switch {
		case target.LoaderVersion == "":
			if missing == "" {
				missing = fmt.Sprintf("target loader version is unavailable, package requires %s", pkg.Engine.LoaderVersion)
			}
		case pkg.Engine.LoaderVersion != target.LoaderVersion:
			return result(Incompatible, fmt.Sprintf("requires loader version %s, target is %s", pkg.Engine.LoaderVersion, target.LoaderVersion), "")
		}
	}
	if pkg.Engine.ModLoader != "" {
		constraint, err := semver.NewConstraint(pkg.Engine.ModLoader)
		if err != nil {
			return result(Unknown, "invalid mod_loader constraint: "+err.Error(), "")
		}
		if target.ModLoaderVersion == "" {
			if missing == "" {
				missing = fmt.Sprintf("target mod loader version is unavailable, package requires %s", pkg.Engine.ModLoader)
			}
		} else if version, err := semver.StrictNewVersion(target.ModLoaderVersion); err != nil {
			return result(Unknown, "invalid target mod loader version", "")
		} else if !constraint.Check(version) {
			return result(Incompatible, fmt.Sprintf("requires mod loader %s, target is %s", pkg.Engine.ModLoader, target.ModLoaderVersion), "")
		}
	}
	if len(pkg.Engine.Platforms) > 0 {
		switch {
		case target.Platform == "":
			if missing == "" {
				missing = "target platform is unavailable"
			}
		case !slices.ContainsFunc(pkg.Engine.Platforms, func(platform string) bool { return strings.EqualFold(platform, target.Platform) }):
			return result(Incompatible, fmt.Sprintf("platform %s is outside declared platforms %s", target.Platform, strings.Join(pkg.Engine.Platforms, ", ")), "")
		}
	}
	match := func(status, reason string, evidence ...string) CompatibilityResult {
		if missing != "" {
			return result(Unknown, missing, "", evidence...)
		}
		return result(status, reason, target.GameBuild, evidence...)
	}
	// A client's build is its EXE, which mtpm measures itself. Players get game
	// updates at once, so an unlisted EXE does not rule out every release.
	rateEXE := func() CompatibilityResult {
		if slices.Contains(pkg.TestedClientEXEs, target.ClientEXESHA256) {
			return match(Tested, "exact tested client EXE, sha256 "+target.ClientEXESHA256, target.ClientEXESHA256)
		}
		rating := result(Unknown, "the mod was not tested with this client EXE, sha256 "+target.ClientEXESHA256, "")
		if missing == "" {
			rating.UntestedEXE = target.ClientEXESHA256
		}
		return rating
	}
	if target.GameBuild == "" && target.ClientEXESHA256 != "" {
		return rateEXE()
	}
	if target.GameBuild == "" {
		return result(Unknown, noGameBuild, "")
	}
	build, err := ParseBuild(target.GameBuild)
	if err != nil {
		return result(Unknown, err.Error(), "")
	}
	for _, r := range pkg.KnownIncompatible {
		if contains(r, build) {
			reason := r.Reason
			if reason == "" {
				reason = "within a known-incompatible build range"
			}
			return result(Incompatible, reason, target.GameBuild)
		}
	}
	if target.ClientEXESHA256 != "" && len(pkg.TestedClientEXEs) > 0 {
		return rateEXE()
	}
	if len(pkg.TestedBuilds) == 0 && len(pkg.Compatibility) == 0 {
		return result(Unknown, "this mod declares no tested builds or ranges", target.GameBuild)
	}
	for _, raw := range pkg.TestedBuilds {
		tested, err := ParseBuild(raw)
		if err == nil && Compare(tested, build) == 0 {
			return match(Tested, "exact tested build", raw)
		}
	}
	var untested *manifest.BuildRange
	for _, r := range pkg.Compatibility {
		if !contains(r, build) {
			continue
		}
		switch r.Status {
		case Tested, Supported:
			return match(Supported, "within a supported build range", r.MinBuild+".."+r.MaxBuild)
		case Untested:
			untested = &r
		}
	}
	if untested != nil {
		reason := untested.Warning
		if reason == "" {
			reason = "within an untested build range"
		}
		return match(Untested, reason)
	}
	return result(Unknown, "outside declared build ranges", target.GameBuild)
}

func contains(r manifest.BuildRange, build Build) bool {
	min, minErr := ParseBuild(r.MinBuild)
	max, maxErr := ParseBuild(r.MaxBuild)
	return minErr == nil && maxErr == nil && Compare(min, build) <= 0 && Compare(build, max) <= 0
}

type PackageVersion struct {
	Version  string
	Manifest manifest.PackageManifest
}

func SelectLatestCompatible(releases []PackageVersion, target manifest.Target) (PackageVersion, error) {
	var selected PackageVersion
	var selectedVersion *semver.Version
	bestRank := 0
	ranks := map[string]int{Unknown: 1, Untested: 2, Supported: 3, Tested: 4}
	for _, candidate := range releases {
		raw := candidate.Version
		if raw == "" {
			raw = candidate.Manifest.Version
		}
		version, err := semver.StrictNewVersion(raw)
		if err != nil {
			return PackageVersion{}, fmt.Errorf("candidate version %q: %w", raw, err)
		}
		if version.Prerelease() != "" {
			continue
		}
		rating := Evaluate(candidate.Manifest, target)
		if !rating.EligibleForLatestCompatible() {
			continue
		}
		rank := ranks[rating.Status]
		if rank > bestRank || rank == bestRank && rank > 0 && (version.GreaterThan(selectedVersion) || version.Equal(selectedVersion) && raw > selected.Version) {
			selected, selectedVersion, bestRank = candidate, version, rank
			selected.Version = raw
		}
	}
	if bestRank == 0 {
		return PackageVersion{}, fmt.Errorf("no release is compatible with the target")
	}
	return selected, nil
}

type CompatibilityChange struct {
	PreviousSHA256  string
	CandidateSHA256 string
	ChangedFields   []string
	RequiredVersion string
}

type buildRange struct {
	Min string `json:"min"`
	Max string `json:"max"`
}

type contract struct {
	Version       int          `json:"version"`
	Game          string       `json:"game"`
	Supported     []buildRange `json:"supportedRanges"`
	Untested      []buildRange `json:"untestedRanges"`
	Incompatible  []buildRange `json:"knownIncompatible"`
	Loader        string       `json:"loader"`
	LoaderVersion string       `json:"loaderVersion"`
	ModLoader     string       `json:"modLoader,omitempty"`
	Platforms     []string     `json:"platforms"`
	// Left out for a package for the dedicated server only, so that contracts
	// from before there were targets keep their hash.
	Targets    []string `json:"targets,omitempty"`
	ClientEXEs []string `json:"clientExes,omitempty"`
}

func normalize(pkg manifest.PackageManifest) (contract, error) {
	version := pkg.CompatibilityContractVersion
	if version == 0 {
		version = 1
	}
	c := contract{Version: version, Game: strings.ToLower(pkg.Engine.Game), Loader: strings.ToLower(pkg.Engine.Loader), LoaderVersion: pkg.Engine.LoaderVersion, ModLoader: pkg.Engine.ModLoader, Supported: []buildRange{}, Untested: []buildRange{}, Incompatible: []buildRange{}, Platforms: []string{}}
	for _, platform := range pkg.Engine.Platforms {
		c.Platforms = append(c.Platforms, strings.ToLower(platform))
	}
	slices.Sort(c.Platforms)
	c.Platforms = slices.Compact(c.Platforms)
	if kinds := pkg.TargetKinds(); len(kinds) > 1 || kinds[0] != manifest.Dedicated {
		c.Targets = slices.Sorted(slices.Values(kinds))
	}
	c.ClientEXEs = slices.Compact(slices.Sorted(slices.Values(pkg.TestedClientEXEs)))
	for _, r := range pkg.Compatibility {
		switch r.Status {
		case Tested, Supported:
			if err := appendRange(&c.Supported, r); err != nil {
				return c, err
			}
		case Untested:
			if err := appendRange(&c.Untested, r); err != nil {
				return c, err
			}
		default:
			return c, fmt.Errorf("unknown compatibility range status %q", r.Status)
		}
	}
	for _, r := range pkg.KnownIncompatible {
		if err := appendRange(&c.Incompatible, r); err != nil {
			return c, err
		}
	}
	// Exact test evidence changes the contract if it extends the supported set.
	for _, raw := range pkg.TestedBuilds {
		tested, err := ParseBuild(raw)
		if err != nil {
			return c, err
		}
		if slices.ContainsFunc(pkg.KnownIncompatible, func(r manifest.BuildRange) bool {
			return contains(r, tested)
		}) || slices.ContainsFunc(pkg.Compatibility, func(r manifest.BuildRange) bool {
			return (r.Status == Supported || r.Status == Tested) && contains(r, tested)
		}) {
			continue
		}
		build := tested.String()
		c.Supported = append(c.Supported, buildRange{Min: build, Max: build})
	}
	for _, ranges := range []*[]buildRange{&c.Supported, &c.Untested, &c.Incompatible} {
		slices.SortFunc(*ranges, func(a, b buildRange) int {
			if result := strings.Compare(a.Min, b.Min); result != 0 {
				return result
			}
			return strings.Compare(a.Max, b.Max)
		})
		*ranges = slices.Compact(*ranges)
	}
	return c, nil
}

func appendRange(ranges *[]buildRange, r manifest.BuildRange) error {
	min, err := ParseBuild(r.MinBuild)
	if err != nil {
		return err
	}
	max, err := ParseBuild(r.MaxBuild)
	if err != nil {
		return err
	}
	if Compare(min, max) > 0 {
		return fmt.Errorf("invalid compatibility range %s..%s", r.MinBuild, r.MaxBuild)
	}
	*ranges = append(*ranges, buildRange{Min: min.String(), Max: max.String()})
	return nil
}

func (c contract) hash() string {
	data, _ := json.Marshal(c)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func ContractSHA256(pkg manifest.PackageManifest) (string, error) {
	c, err := normalize(pkg)
	if err != nil {
		return "", err
	}
	return c.hash(), nil
}

func CompareContract(previous, candidate manifest.PackageManifest) (CompatibilityChange, error) {
	var change CompatibilityChange
	a, err := normalize(previous)
	if err != nil {
		return change, fmt.Errorf("previous compatibility: %w", err)
	}
	b, err := normalize(candidate)
	if err != nil {
		return change, fmt.Errorf("candidate compatibility: %w", err)
	}
	change.PreviousSHA256, change.CandidateSHA256 = a.hash(), b.hash()
	if a.Version != b.Version {
		change.ChangedFields = append(change.ChangedFields, "version")
	}
	if a.Game != b.Game {
		change.ChangedFields = append(change.ChangedFields, "game")
	}
	if !slices.Equal(a.Supported, b.Supported) {
		change.ChangedFields = append(change.ChangedFields, "supportedRanges")
	}
	if !slices.Equal(a.Untested, b.Untested) {
		change.ChangedFields = append(change.ChangedFields, "untestedRanges")
	}
	if !slices.Equal(a.Incompatible, b.Incompatible) {
		change.ChangedFields = append(change.ChangedFields, "knownIncompatible")
	}
	if a.Loader != b.Loader || a.LoaderVersion != b.LoaderVersion {
		change.ChangedFields = append(change.ChangedFields, "loader")
	}
	if a.ModLoader != b.ModLoader && !(rangeIncludes(a.ModLoader, b.ModLoader) && rangeIncludes(b.ModLoader, a.ModLoader)) {
		change.ChangedFields = append(change.ChangedFields, "mod_loader")
	}
	if !slices.Equal(a.Platforms, b.Platforms) {
		change.ChangedFields = append(change.ChangedFields, "platforms")
	}
	if !slices.Equal(a.Targets, b.Targets) {
		change.ChangedFields = append(change.ChangedFields, "targets")
	}
	if !slices.Equal(a.ClientEXEs, b.ClientEXEs) {
		change.ChangedFields = append(change.ChangedFields, "clientExes")
	}
	if len(change.ChangedFields) == 0 {
		return change, nil
	}
	old, err := semver.StrictNewVersion(previous.Version)
	if err != nil {
		return change, fmt.Errorf("previous version: %w", err)
	}
	next, err := semver.StrictNewVersion(candidate.Version)
	if err != nil {
		return change, fmt.Errorf("candidate version: %w", err)
	}
	minorOnly := len(change.ChangedFields) == 1 && change.ChangedFields[0] == "mod_loader" && rangeIncludes(b.ModLoader, a.ModLoader)
	if minorOnly {
		if old.Minor() == math.MaxUint64 {
			return change, fmt.Errorf("previous minor version cannot be incremented")
		}
		change.RequiredVersion = fmt.Sprintf("%d.%d.0", old.Major(), old.Minor()+1)
	} else if old.Major() == 0 {
		if old.Minor() == math.MaxUint64 {
			change.RequiredVersion = "1.0.0"
		} else {
			change.RequiredVersion = fmt.Sprintf("0.%d.0", old.Minor()+1)
		}
	} else {
		if old.Major() == math.MaxUint64 {
			return change, fmt.Errorf("previous major version cannot be incremented")
		}
		change.RequiredVersion = fmt.Sprintf("%d.0.0", old.Major()+1)
	}
	minimum, err := semver.StrictNewVersion(change.RequiredVersion)
	if err != nil {
		return change, err
	}
	nextCore, err := semver.StrictNewVersion(fmt.Sprintf("%d.%d.%d", next.Major(), next.Minor(), next.Patch()))
	if err != nil {
		return change, err
	}
	if nextCore.LessThan(minimum) {
		return change, fmt.Errorf("compatibility contract changed (%s), requires version %s or higher; bump the package version or restore the previous compatibility contract", strings.Join(change.ChangedFields, ", "), change.RequiredVersion)
	}
	return change, nil
}
