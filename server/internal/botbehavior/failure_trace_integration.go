//go:build integration

package botbehavior

// IntegrationForeignRadius copies scalars from the SAME prepared public board.
// There is no new forecast/ray/Decide and no hidden native input.
type IntegrationForeignRadius struct {
	Cell                                                   Cell
	Owner, Kind                                            string
	Base, UsedRosterPowerUpperBound, UsedPower, UsedRadius int
	MissingPower                                           bool
}

func (frame AdaptiveFrame) IntegrationForeignRadii() []IntegrationForeignRadius {
	var out []IntegrationForeignRadius
	for _, source := range frame.board.sources {
		if source.own {
			continue
		}
		out = append(out, IntegrationForeignRadius{source.cell, source.owner, source.kind, source.base, frame.board.foreignPublicMax, source.power, min(adaptiveWidth+adaptiveHeight, source.base+source.power), frame.board.foreignMissing})
	}
	return out
}
