package compatibility

import (
	"slices"
	"testing"
)

func TestRangeIncludes(t *testing.T) {
	for _, tt := range []struct {
		name, outer, inner string
		want               bool
	}{
		{"add major", "1.x || 2.x", "1.x", true},
		{"retain caret", "^2.0.0 || ^1.0.0", "1.x", true},
		{"joined interval", "1.x || 2.x", ">=1.0.0 <3.0.0", true},
		{"split interval", ">=1.0.0 <3.0.0", "2.x || 1.x", true},
		{"disjoint covered", "1.x || 3.x || 4.x", "4.x || 1.x", true},
		{"gap remains", "1.x || 3.x", ">=1.0.0 <4.0.0", false},
		{"one release gap", "<2.0.0 || >2.0.0", ">=1.0.0 <3.0.0", false},
		{"adjacent releases", "<=1.5.0 || >=1.5.1", "*", true},
		{"remove major", "1.x", "1.x || 2.x", false},
		{"narrow range", ">=1.2.3 <2.0.0", "^1.0.0", false},
		{"semver syntax", "1.2.3 - 1.4.0", ">= 1.2.3, <= 1.4.0", true},
		{"zero caret", ">=0.2.3 <0.3.0", "^0.2.3", true},
		{"outer prerelease adds support", "1.x || ^2.0.0-rc.1", "1.x", true},
		{"identical prerelease clause", "1.x || ^2.0.0-rc.1", "^2.0.0-rc.1", true},
		{"unknown prerelease", "1.x || ^2.0.0-rc.1", "1.x || ^2.0.0-rc.2", false},
		{"unconstrained adds prereleases", "*", "", false},
		{"unconstrained superset", "", "1.x || ^2.0.0-rc.1", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := rangeIncludes(tt.outer, tt.inner); got != tt.want {
				t.Fatalf("rangeIncludes(%q, %q) = %t, want %t", tt.outer, tt.inner, got, tt.want)
			}
		})
	}
}

func TestCompareContractWithEquivalentAndWiderLoaderRanges(t *testing.T) {
	previous := policyFixture()
	previous.Version = "1.4.0"
	previous.Engine.ModLoader = "1.x"
	candidate := previous
	candidate.Engine.ModLoader = "^1.0.0"
	got, err := CompareContract(previous, candidate)
	if err != nil || len(got.ChangedFields) != 0 || got.RequiredVersion != "" {
		t.Fatalf("equivalent form changed contract: %+v, %v", got, err)
	}

	for _, expression := range []string{"1.x || 2.x", "^1.0.0 || ^2.0.0", ">=1.0.0 <3.0.0"} {
		candidate.Engine.ModLoader = expression
		candidate.Version = "1.5.0"
		got, err := CompareContract(previous, candidate)
		if err != nil || got.RequiredVersion != "1.5.0" || !slices.Equal(got.ChangedFields, []string{"mod_loader"}) {
			t.Fatalf("%q widening = %+v, %v", expression, got, err)
		}
	}

	wider := candidate
	candidate.Engine.ModLoader = "1.x"
	got, err = CompareContract(wider, candidate)
	if err == nil || got.RequiredVersion != "2.0.0" {
		t.Fatalf("support removal = %+v, %v", got, err)
	}
}
