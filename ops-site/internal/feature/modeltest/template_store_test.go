package modeltest

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
)

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, _ := sql.Open("sqlite", ":memory:")
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestTemplateStoreCRUD(t *testing.T) {
	db := newTestDB(t)
	s := NewTemplateStore(db)
	ctx := context.Background()
	id, err := s.Create(ctx, Template{Name: "对话基础", Category: "对话", Prompt: "你好", Sort: 1})
	if err != nil || id == 0 {
		t.Fatalf("Create err=%v id=%d", err, id)
	}
	list, _ := s.List(ctx)
	if len(list) != 1 || list[0].Category != "对话" {
		t.Fatalf("List=%+v", list)
	}
}

// TestSchemaHasNoCredentialColumns 铁律8守卫：表里绝不能有 url/sk/token 列。
func TestSchemaHasNoCredentialColumns(t *testing.T) {
	for _, ddl := range Migrations() {
		low := strings.ToLower(ddl)
		for _, bad := range []string{" sk ", " url ", "token", "secret", "api_key"} {
			if strings.Contains(low, bad) {
				t.Errorf("modeltest 模板表含疑似凭证列 %q（违反铁律8）", bad)
			}
		}
	}
}
