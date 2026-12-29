package compatibility

import (
	"math"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// Stable versions form a discrete ordered set, so intervals use an exclusive
// upper bound. A nil high is unbounded, and a nil low is empty.
type interval struct{ low, high *semver.Version }

type intervalUnion struct {
	intervals  []interval
	unresolved []string
}

// rangeIncludes proves inclusion for a union of stable version intervals.
// Unsupported forms, including prerelease constraints, remain indeterminate.
func rangeIncludes(outer, inner string) bool {
	if outer == inner || outer == "" {
		return true
	}
	if inner == "" {
		return false
	}
	a, ok := parseIntervals(outer)
	if !ok {
		return false
	}
	b, ok := parseIntervals(inner)
	if !ok {
		return false
	}
	for _, clause := range b.unresolved {
		if !slices.Contains(a.unresolved, clause) {
			return false
		}
	}
	for _, included := range b.intervals {
		covered := slices.ContainsFunc(a.intervals, func(container interval) bool {
			return container.low.Compare(included.low) <= 0 &&
				(container.high == nil || included.high != nil && container.high.Compare(included.high) >= 0)
		})
		if !covered {
			return false
		}
	}
	return true
}

func parseIntervals(raw string) (intervalUnion, bool) {
	var result intervalUnion
	constraint, err := semver.NewConstraint(raw)
	if err != nil {
		return result, false
	}
	var ranges []interval
	for _, clause := range strings.Split(constraint.String(), "||") {
		current, ok := parseInterval(strings.TrimSpace(clause))
		if !ok {
			result.unresolved = append(result.unresolved, strings.TrimSpace(clause))
		} else if current.low != nil && (current.high == nil || current.low.LessThan(current.high)) {
			ranges = append(ranges, current)
		}
	}
	slices.SortFunc(ranges, func(a, b interval) int { return a.low.Compare(b.low) })
	var merged []interval
	for _, current := range ranges {
		if len(merged) == 0 || endsBefore(merged[len(merged)-1], current) {
			merged = append(merged, current)
			continue
		}
		last := &merged[len(merged)-1]
		if last.high != nil && (current.high == nil || last.high.LessThan(current.high)) {
			last.high = current.high
		}
	}
	result.intervals = merged
	return result, true
}

func parseInterval(clause string) (interval, bool) {
	current := interval{low: semver.New(0, 0, 0, "", "")}
	for _, field := range strings.Fields(clause) {
		part, ok := constraintInterval(field)
		if !ok {
			return interval{}, false
		}
		current = intersectIntervals(current, part)
	}
	return current, true
}

func endsBefore(a, b interval) bool {
	return a.high != nil && a.high.LessThan(b.low)
}

func intersectIntervals(a, b interval) interval {
	if a.low == nil || b.low == nil {
		return interval{}
	}
	if b.low.GreaterThan(a.low) {
		a.low = b.low
	}
	if b.high != nil && (a.high == nil || b.high.LessThan(a.high)) {
		a.high = b.high
	}
	return a
}

func constraintInterval(field string) (interval, bool) {
	op := ""
	for _, prefix := range []string{">=", "<=", "=>", "=<", "~>", ">", "<", "=", "~", "^"} {
		if rest, ok := strings.CutPrefix(field, prefix); ok {
			op, field = prefix, rest
			break
		}
	}
	parts := strings.Split(strings.TrimPrefix(field, "v"), ".")
	if len(parts) > 3 {
		return interval{}, false
	}
	precision := len(parts)
	for i, part := range parts {
		if part == "x" || part == "X" || part == "*" {
			precision = min(i, precision)
		} else if i >= precision {
			return interval{}, false
		}
	}
	normalized := [3]string{"0", "0", "0"}
	copy(normalized[:], parts[:precision])
	v, err := semver.StrictNewVersion(strings.Join(normalized[:], "."))
	if err != nil || v.Prerelease() != "" || v.Metadata() != "" {
		return interval{}, false
	}
	zero := semver.New(0, 0, 0, "", "")
	if precision == 0 {
		switch op {
		case "", "=", "~", "~>":
			return interval{low: zero}, true
		default:
			return interval{}, false
		}
	}
	switch op {
	case "", "=":
		return interval{v, nextAt(v, precision)}, true
	case ">":
		return interval{low: nextAt(v, precision)}, true
	case ">=", "=>":
		return interval{low: v}, true
	case "<":
		return interval{zero, v}, true
	case "<=", "=<":
		return interval{zero, nextAt(v, precision)}, true
	case "^":
		if v.Major() != 0 || precision == 1 {
			return interval{v, nextAt(v, 1)}, true
		}
		if v.Minor() != 0 || precision == 2 {
			return interval{v, nextAt(v, 2)}, true
		}
		return interval{v, nextAt(v, 3)}, true
	case "~", "~>":
		// Match Masterminds' special case for the exact ~0.0.0 spelling.
		if precision == 3 && v.Equal(zero) {
			return interval{low: zero}, true
		}
		return interval{v, nextAt(v, min(precision, 2))}, true
	}
	return interval{}, false
}

func nextAt(v *semver.Version, precision int) *semver.Version {
	parts := [3]uint64{v.Major(), v.Minor(), v.Patch()}
	for i := precision - 1; i >= 0; i-- {
		if parts[i] != math.MaxUint64 {
			parts[i]++
			clear(parts[i+1:])
			return semver.New(parts[0], parts[1], parts[2], "", "")
		}
	}
	return nil
}
