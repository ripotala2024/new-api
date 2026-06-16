package portal

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
)

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestStoreCRUD(t *testing.T) {
	db := newTestDB(t)
	s := NewStore(db)
	ctx := context.Background()

	id, err := s.Create(ctx, SiteRow{Name: "主站A", URL: "https://a.example", Icon: "A", Sort: 1})
	if err != nil || id == 0 {
		t.Fatalf("Create err=%v id=%d", err, id)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "主站A" {
		t.Fatalf("List err=%v list=%+v", err, list)
	}
	if err := s.Update(ctx, SiteRow{ID: id, Name: "主站A2", URL: "https://a2.example", Sort: 2}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	list, _ = s.List(ctx)
	if len(list) != 0 {
		t.Fatalf("after delete list=%+v", list)
	}
}
