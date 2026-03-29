package monitor

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
)

func TestDuty_ManualOverride(t *testing.T) {
	d := NewDutyChecker()

	cfg := &store.DutyConfig{ManualOverride: 1, Timezone: "Asia/Shanghai"}
	if !d.IsOnDuty(cfg, time.Date(2026, 3, 29, 2, 0, 0, 0, time.UTC)) {
		t.Error("manual override=1 should be on duty")
	}

	cfg.ManualOverride = 2
	if d.IsOnDuty(cfg, time.Date(2026, 3, 30, 10, 0, 0, 0, time.UTC)) {
		t.Error("manual override=2 should be off duty")
	}
}

func TestDuty_WorkHours(t *testing.T) {
	d := NewDutyChecker()
	cfg := &store.DutyConfig{
		ManualOverride: 0,
		WorkStart:      "09:00",
		WorkEnd:        "18:00",
		WorkDays:       "1,2,3,4,5",
		Timezone:       "Asia/Shanghai",
	}

	loc, _ := time.LoadLocation("Asia/Shanghai")

	monday := time.Date(2026, 3, 30, 10, 0, 0, 0, loc)
	if !d.IsOnDuty(cfg, monday) {
		t.Error("Monday 10:00 should be on duty")
	}

	mondayNight := time.Date(2026, 3, 30, 20, 0, 0, 0, loc)
	if d.IsOnDuty(cfg, mondayNight) {
		t.Error("Monday 20:00 should be off duty")
	}

	saturday := time.Date(2026, 4, 4, 10, 0, 0, 0, loc)
	if d.IsOnDuty(cfg, saturday) {
		t.Error("Saturday 10:00 should be off duty")
	}
}
