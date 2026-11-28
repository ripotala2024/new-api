package mirror

import (
	"math"
	"testing"
	"time"
)

func TestAnalyticsBillDateRangeUsesBeijingHalfOpenDays(t *testing.T) {
	start, end, err := analyticsBillDateRange("2026-11-01", "2026-11-01")
	if err != nil {
		t.Fatal(err)
	}
	expectedStart := time.Date(2026, 11, 1, 0, 0, 0, 0, tz).Unix()
	if start != expectedStart || end-start != 24*60*60 {
		t.Fatalf("unexpected range: start=%d end=%d", start, end)
	}
}

func TestAnalyticsBillDateRangeRejectsInvalidOrOversizedPeriods(t *testing.T) {
	for _, tc := range [][2]string{
		{"2026-11-02", "2026-11-01"},
		{"bad", "2026-11-01"},
		{"2024-01-01", "2025-01-01"},
	} {
		if _, _, err := analyticsBillDateRange(tc[0], tc[1]); err == nil {
			t.Fatalf("expected invalid period for %v", tc)
		}
	}
}

func TestAnalyticsBillEstimateIsBounded(t *testing.T) {
	estimate := analyticsBillEstimate(100000)
	if estimate.Rows != 100000 || estimate.Bytes != 100000*768 || estimate.Seconds < 1 {
		t.Fatalf("unexpected estimate: %+v", estimate)
	}
	estimate = analyticsBillEstimate(math.MaxInt64)
	if estimate.Bytes != math.MaxInt64 || estimate.Seconds < 1 {
		t.Fatalf("overflow estimate: %+v", estimate)
	}
}
