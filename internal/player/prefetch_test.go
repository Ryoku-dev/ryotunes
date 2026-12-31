package player

import "testing"

func TestNothingIsFetchedAheadWithoutItsLimits(t *testing.T) {
	for _, test := range []struct {
		holding, unrestricted bool
		want                  string
	}{{false, false, "yes"}, {true, false, "no"}, {false, true, "no"}} {
		p := &Player{holding: test.holding, unrestricted: test.unrestricted}
		if got := p.prefetchSetting(); got != test.want {
			t.Errorf("holding %v, unrestricted %v: %q", test.holding, test.unrestricted, got)
		}
	}
}
