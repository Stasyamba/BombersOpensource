package profile

// QuickCandidate is a read-only selection projection, not a complete profile
// for admission. Profile contains only ID, bot flag, level, character, energy
// and owned items. Admission must re-read the selected profile normally.
type QuickCandidate struct {
	Profile Snapshot
	Played  int
	Wins    int
}
