package monitor

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
)

func TestAlerter_ShouldNotify(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	db, err := store.InitSQLite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	a := NewAlerter(db, AlerterConfig{
		ThrottleInterval: 5 * time.Minute,
		HourlyLimit:      10,
	})

	if !a.ShouldNotify(100, "invalid_api_key") {
		t.Error("first alert should pass")
	}

	if a.ShouldNotify(100, "invalid_api_key") {
		t.Error("immediate repeat should be throttled")
	}

	if !a.ShouldNotify(200, "invalid_api_key") {
		t.Error("different channel should pass")
	}
}

func TestAlerter_NotifyStrategy(t *testing.T) {
	tests := []struct {
		name   string
		level  int
		onDuty bool
		expect []string
	}{
		{"level1_on_duty", 1, true, []string{"email", "page_popup", "sound"}},
		{"level1_off_duty", 1, false, []string{"sms", "email", "page_popup"}},
		{"level2_on_duty", 2, true, []string{"page_highlight"}},
		{"level2_off_duty", 2, false, []string{"page_highlight", "email"}},
		{"level3_any", 3, true, []string{"page_normal"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			methods := NotifyMethods(tt.level, tt.onDuty)
			if len(methods) != len(tt.expect) {
				t.Errorf("expected %v, got %v", tt.expect, methods)
			}
		})
	}
}
