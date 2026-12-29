package manifest

import (
	"fmt"
	"regexp"
	"strconv"
)

var motorTownBuild = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)-B([0-9]+)$`)

// Build is a Motor Town game version. Its fourth component is a game build,
// rather than a SemVer prerelease identifier.
type Build struct{ Major, Minor, Patch, Number uint64 }

func ParseBuild(raw string) (Build, error) {
	parts := motorTownBuild.FindStringSubmatch(raw)
	if parts == nil {
		return Build{}, fmt.Errorf("expected major.minor.patch-Bbuild, got %q", raw)
	}
	var values [4]uint64
	for i, s := range parts[1:] {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return Build{}, fmt.Errorf("invalid Motor Town build %q: %w", raw, err)
		}
		values[i] = v
	}
	return Build{values[0], values[1], values[2], values[3]}, nil
}

func CompareBuild(a, b Build) int {
	left := [...]uint64{a.Major, a.Minor, a.Patch, a.Number}
	right := [...]uint64{b.Major, b.Minor, b.Patch, b.Number}
	for i, v := range left {
		if v < right[i] {
			return -1
		}
		if v > right[i] {
			return 1
		}
	}
	return 0
}

func (b Build) String() string {
	return fmt.Sprintf("%d.%d.%d-B%d", b.Major, b.Minor, b.Patch, b.Number)
}
