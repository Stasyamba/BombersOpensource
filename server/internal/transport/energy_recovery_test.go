package transport

import (
	"testing"
	"time"

	domainenergy "github.com/Stasyamba/BombersOpensource/server/internal/energy"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func TestEnergyRecoveryProjectionUsesMaterializedServerClock(t *testing.T) {
	now := time.Date(2026, 9, 17, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name             string
		energy           domainprofile.Energy
		units, available int64
		reserved         int32
		next, enough     *int64
		recovery         bool
	}{
		{"full40", domainprofile.Energy{Units: 40}, 40, 40, 0, nil, int64Ptr(0), true},
		{"overcap41", domainprofile.Energy{Units: 41}, 41, 41, 0, nil, int64Ptr(0), true},
		{"reserved3", domainprofile.Energy{Units: 40, ReservedUses: 3}, 40, 37, 3, nil, int64Ptr(0), true},
		{"under3_fraction", domainprofile.Energy{Units: 1, RegenAnchorAt: energyTimePtr(now.Add(-250 * time.Millisecond))}, 1, 1, 0, int64Ptr(domainenergy.RegenInterval.Milliseconds() - 250), int64Ptr(2*domainenergy.RegenInterval.Milliseconds() - 250), true},
		{"exact_interval", domainprofile.Energy{Units: 1, RegenAnchorAt: energyTimePtr(now.Add(-domainenergy.RegenInterval))}, 2, 2, 0, int64Ptr(domainenergy.RegenInterval.Milliseconds()), int64Ptr(domainenergy.RegenInterval.Milliseconds()), true},
		{"invalid_anchor", domainprofile.Energy{Units: 1}, 1, 0, 0, nil, nil, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			view := profileFromSnapshotAt(domainprofile.Snapshot{Energy: test.energy}, nil, now)
			if view.Energy != test.units || (view.EnergyRecovery != nil) != test.recovery {
				t.Fatalf("view=%+v", view)
			}
			if !test.recovery {
				return
			}
			got := view.EnergyRecovery
			if got.FreeCap != domainenergy.FreeCap || got.AvailableUnits != test.available || got.ReservedUnits != test.reserved || got.RefillIntervalMS != domainenergy.RegenInterval.Milliseconds() || !sameInt64(got.NextUnitInMS, test.next) || !sameInt64(&got.EnoughForEntryInMS, test.enough) {
				t.Fatalf("recovery=%+v", got)
			}
		})
	}
}

func int64Ptr(value int64) *int64              { return &value }
func energyTimePtr(value time.Time) *time.Time { return &value }
func sameInt64(left, right *int64) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}
