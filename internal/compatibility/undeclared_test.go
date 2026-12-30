package compatibility

import "testing"

func TestNoDeclaredBuildsIsNotCalledOutsideRanges(t *testing.T) {
	m := policyFixture()
	m.TestedBuilds, m.Compatibility = nil, nil
	r := Evaluate(m, targetFixture("0.7.21-B1194"))
	if r.Status != Unknown || r.Reason != "this mod declares no tested builds or ranges" || r.Check(false) != nil || r.Check(true) == nil || r.EligibleForLatestCompatible() {
		t.Fatalf("got %+v", r)
	}
}
