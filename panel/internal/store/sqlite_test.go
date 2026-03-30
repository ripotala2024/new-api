package store

import (
	"testing"
)

func TestInitSQLite(t *testing.T) {
	dbPath := t.TempDir() + "/test.db"
	db, err := InitSQLite(dbPath)
	if err != nil {
		t.Fatalf("InitSQLite failed: %v", err)
	}
	defer db.Close()

	tables := []string{"alert_rules", "duty_config", "alert_history", "alert_throttle"}
	for _, table := range tables {
		var count int
		err := db.Get(&count, "SELECT COUNT(*) FROM "+table)
		if err != nil {
			t.Errorf("table %s not created: %v", table, err)
		}
	}

	var dc DutyConfig
	err = db.Get(&dc, "SELECT * FROM duty_config WHERE id = 1")
	if err != nil {
		t.Fatalf("default duty_config not inserted: %v", err)
	}
	if dc.WorkStart != "09:00" || dc.WorkEnd != "18:00" {
		t.Errorf("unexpected defaults: start=%s end=%s", dc.WorkStart, dc.WorkEnd)
	}
}
