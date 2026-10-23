package botpool

import "testing"

func TestFixedReserveDistribution(t *testing.T) {
	entries, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 306 {
		t.Fatal(len(entries))
	}
	for _, e := range entries {
		want := 1
		if e.Slot > 300 {
			want = 4
		}
		if e.Level != want || e.Type != []string{"Basic", "A", "B"}[(e.Slot-1)%3] {
			t.Fatalf("entry: %+v", e)
		}
	}
	// Load returns fresh values: a caller cannot change the next startup's list.
	entries[0].Name = "changed"
	next, err := Load()
	if err != nil || next[0].Name == "changed" {
		t.Fatal("mutable manifest", err)
	}
}
