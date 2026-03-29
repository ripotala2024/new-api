package store

import (
	"os"
	"testing"
)

func TestInitPG(t *testing.T) {
	dsn := os.Getenv("NEWAPI_DB_DSN")
	if dsn == "" {
		t.Skip("NEWAPI_DB_DSN not set, skipping PG test")
	}
	db, err := InitPG(dsn)
	if err != nil {
		t.Fatalf("InitPG failed: %v", err)
	}
	defer db.Close()

	var count int
	err = db.Get(&count, "SELECT COUNT(*) FROM logs WHERE type = 5 LIMIT 1")
	if err != nil {
		t.Fatalf("query logs table failed: %v", err)
	}
	t.Logf("error logs count: %d", count)
}
