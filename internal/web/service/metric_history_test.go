package service

import (
	"testing"
	"time"
)

func TestMetricHistoryRetainsConfiguredCapacity(t *testing.T) {
	h := newMetricHistory(3)
	base := time.Unix(1_700_000_000, 0)
	for i := range 5 {
		h.append("cpu", base.Add(time.Duration(i)*time.Second), float64(i))
	}

	snapshot := h.snapshot()
	got := snapshot["cpu"]
	if len(got) != 3 {
		t.Fatalf("history length = %d, want 3", len(got))
	}
	for i, point := range got {
		want := int64(i + 2)
		if point.V != float64(want) || point.T != base.Add(time.Duration(want)*time.Second).Unix() {
			t.Fatalf("point %d = %+v, want timestamp/value for %d", i, point, want)
		}
	}
}

func TestMetricHistoryRestoreHonorsConfiguredCapacity(t *testing.T) {
	h := newMetricHistory(2)
	base := time.Unix(1_700_000_000, 0)
	h.restore(map[string][]MetricSample{
		"cpu": {
			{T: base.Unix(), V: 1},
			{T: base.Add(time.Second).Unix(), V: 2},
			{T: base.Add(2 * time.Second).Unix(), V: 3},
		},
	})

	got := h.snapshot()["cpu"]
	if len(got) != 2 || got[0].V != 2 || got[1].V != 3 {
		t.Fatalf("restored history = %+v, want the newest two points", got)
	}
}
