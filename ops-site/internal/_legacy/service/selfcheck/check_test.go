package selfcheck

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
	_ "github.com/glebarez/go-sqlite"
)

type fakeSQLClient struct{ err error }

func (f fakeSQLClient) Exec(context.Context, string, map[string]interface{}) (*sqlexecclient.QueryResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &sqlexecclient.QueryResult{RowCount: 1}, nil
}

type fakeAdminPingClient struct{ err error }

func (f fakeAdminPingClient) Ping(context.Context) error { return f.err }

type fakeAlertChannel struct {
	name string
	err  error
}

func (f fakeAlertChannel) Name() string { return f.name }
func (f fakeAlertChannel) Send(context.Context, alert.Event) error {
	return f.err
}

func TestCheckMainstationPG_Happy(t *testing.T) {
	if err := CheckMainstationPG(context.Background(), fakeSQLClient{}); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestCheckMainstationPG_Fail(t *testing.T) {
	if err := CheckMainstationPG(context.Background(), fakeSQLClient{err: errors.New("pg down")}); err == nil {
		t.Fatal("expected error")
	}
}

func TestCheckMainstationAdminAPI_HappyAndFail(t *testing.T) {
	if err := checkMainstationAdminAPI(context.Background(), fakeAdminPingClient{}); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	if err := checkMainstationAdminAPI(context.Background(), fakeAdminPingClient{err: errors.New("401")}); err == nil {
		t.Fatal("expected error")
	}
}

func TestCheckAlertChannels(t *testing.T) {
	results := CheckAlertChannels(context.Background(), []alert.Channel{
		fakeAlertChannel{name: "dingtalk"},
		fakeAlertChannel{name: "email", err: errors.New("smtp down")},
	})
	if len(results) != 2 {
		t.Fatalf("want 2 results, got %d", len(results))
	}
	if !results[0].OK || results[0].Channel != "dingtalk" || results[0].Err != nil {
		t.Fatalf("unexpected first result: %+v", results[0])
	}
	if results[1].OK || results[1].Channel != "email" || results[1].Err == nil {
		t.Fatalf("unexpected second result: %+v", results[1])
	}
}

func TestCheckPriorMonthArchive_Missing(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, time.June, 4, 0, 0, 0, 0, time.UTC)
	if err := CheckPriorMonthArchive(context.Background(), dir, now); err == nil {
		t.Fatal("expected missing archive error")
	}
}

func TestCheckPriorMonthArchive_EmptyFile(t *testing.T) {
	dir := t.TempDir()
	archivesDir := filepath.Join(dir, "archives")
	if err := os.MkdirAll(archivesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, time.April, 15, 0, 0, 0, 0, time.UTC)
	priorMonth := now.AddDate(0, -1, 0).Format("200601")
	archivePath := filepath.Join(archivesDir, "ops-site-archive-"+priorMonth+".db")
	if err := os.WriteFile(archivePath, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	err := CheckPriorMonthArchive(context.Background(), dir, now)
	if err == nil {
		t.Fatal("expected error for empty file, got nil")
	}
}

func TestCheckPriorMonthArchive_Happy(t *testing.T) {
	dir := t.TempDir()
	archivesDir := filepath.Join(dir, "archives")
	if err := os.MkdirAll(archivesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	archivePath := filepath.Join(archivesDir, "ops-site-archive-202505.db")
	db, err := sql.Open("sqlite", archivePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE probe_history (id INTEGER PRIMARY KEY)"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2025, time.June, 15, 0, 0, 0, 0, time.UTC)
	if err := CheckPriorMonthArchive(context.Background(), dir, now); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}
