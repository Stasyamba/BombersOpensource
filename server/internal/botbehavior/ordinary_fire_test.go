package botbehavior

import "testing"

func TestOrdinaryFireTracksOneObservedBlast(t *testing.T) {
	start, opening, origin := Cell{5, 7}, Cell{5, 6}, Cell{5, 5}
	bomb := adaptiveSource{cell: origin, kind: "ordinary"}
	bomb.ray[adaptiveIndex(opening)], bomb.ray[adaptiveIndex(origin)] = true, true
	near := adaptiveSource{cell: Cell{6, 6}, kind: "dynamite"}
	near.ray[adaptiveIndex(opening)] = true
	far := adaptiveSource{cell: Cell{15, 8}, kind: "dynamite"}
	far.ray[adaptiveIndex(far.cell)] = true

	for _, tc := range []struct {
		name      string
		change    func(*adaptiveBoard, *AdaptiveMemory)
		wantKnown bool
	}{
		{"same ordinary blaze", func(*adaptiveBoard, *AdaptiveMemory) {}, true},
		{"distant activity", func(board *adaptiveBoard, _ *AdaptiveMemory) {
			board.sources = []adaptiveSource{far}
			board.fire[adaptiveIndex(far.cell)] = true
		}, true},
		{"new nearby source", func(board *adaptiveBoard, _ *AdaptiveMemory) {
			board.sources = []adaptiveSource{near}
		}, false},
		{"unexpected spread", func(board *adaptiveBoard, _ *AdaptiveMemory) {
			board.fire[adaptiveIndex(Cell{6, 7})] = true
		}, false},
		{"recovered without history", func(_ *adaptiveBoard, memory *AdaptiveMemory) {
			*memory = ResetAdaptiveMemory(*memory)
		}, false},
		{"missing frames", func(board *adaptiveBoard, _ *AdaptiveMemory) {
			board.now += maxFireObservationGapUS
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := AdaptiveFrame{board: adaptiveBoard{start: start, now: 2_350_000,
				facts: PreviewFacts{ordinary: true}, sources: []adaptiveSource{bomb}}}
			memory := frame.ObservePublicFire(NewOrdinaryAdaptiveMemory("self", "fire-guards"))
			frame.board.now = 2_400_000
			frame.board.sources = nil
			frame.board.fire[adaptiveIndex(origin)], frame.board.fire[adaptiveIndex(opening)] = true, true
			memory = frame.ObservePublicFire(memory)
			if memory.ordinary.fire.firstUS != frame.board.now {
				t.Fatal("did not detect a single known ordinary blast")
			}
			frame.board.now += 50_000
			tc.change(&frame.board, &memory)
			memory = frame.ObservePublicFire(memory)
			if known := memory.ordinary.fire.firstUS != 0; known != tc.wantKnown {
				t.Fatalf("found recognized blast=%t want %t", known, tc.wantKnown)
			}
		})
	}
}
