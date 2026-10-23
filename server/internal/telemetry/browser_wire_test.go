package telemetry

import (
	"strings"
	"testing"
)

func TestBrowserWireFractionalQualityWindow(t *testing.T) {
	body := `{"schema_id":"bombers.smoothness.v1","policy_id":"smoothness-candidate-v1","client_run_id":"literal-browser-run","batch_seq":1,"match_id":"match","server_epoch_id":"epoch","observed_start_ms":10250.3,"observed_end_ms":20421.75,"labels":{"client_version":"test","server_version":"test","device_class":"desktop","input_kind":"pointer","network_class":"local","frame_mode":"60","role":"player"},"aggregate":{"quality_start_ms":10000,"quality_end_ms":20000.3,"quality":{"good_ms":6000.1,"bad_ms":2000,"unknown_ms":2000.2,"eligible_ms":10000.3,"hidden_ms":0,"reason_counts":{"frame_gap":1,"visible_jump":0,"render_hold":0,"input_late":0,"stale_world":0,"path_violation":0}},"histograms":[],"counters":{},"own_movement_ms":150.125,"opponent_movement_ms":0}}`
	tests := []struct {
		name  string
		body  string
		valid bool
	}{
		{"fractional browser clock and closed-bin lookback", body, true},
		{"lookback exceeds one second", strings.Replace(body, `"quality_start_ms":10000`, `"quality_start_ms":9249`, 1), false},
		{"nonfinite browser clock", strings.Replace(body, `10250.3`, `1e999`, 1), false},
		{"quality exposure does not add up", strings.Replace(body, `"eligible_ms":10000.3`, `"eligible_ms":10000.31`, 1), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, err := DecodeAggregate([]byte(tt.body), ValidationConfig{})
			if (err == nil) != tt.valid {
				t.Fatalf("DecodeAggregate err=%v, valid=%v", err, tt.valid)
			}
			if tt.valid && (value.ObservedStartMS != 10250.3 || value.Aggregate.OwnMovementMS != 150.125) {
				t.Fatalf("fractional observations were rounded: %+v", value)
			}
		})
	}
}

func TestBrowserWireFractionalTrace(t *testing.T) {
	body := []byte(`{"schema_id":"bombers.smoothness.v1","policy_id":"smoothness-candidate-v1","client_run_id":"literal-browser-run","batch_seq":1,"match_id":"match","server_epoch_id":"epoch","client_version":"test","server_version":"test","incident":{"at_ms":12201.4,"reasons":["stale_world"]},"start_ms":10000.25,"end_ms":15201.4,"dropped_events":0,"replayable":true,"partial":false,"events":[{"at_ms":10000.25,"kind":"checkpoint","data":{}},{"at_ms":12201.4,"kind":"incident","data":["stale_world"]},{"at_ms":15201.4,"kind":"render","data":[]} ]}`)
	trace, _, err := DecodeTrace(body, "identity", 256<<10)
	if err != nil {
		t.Fatal(err)
	}
	if trace.Incident.AtMS != 12201.4 || trace.Events[0].AtMS != 10000.25 {
		t.Fatalf("fractional trace times were rounded: %+v", trace)
	}
}
