package mirror

import (
	"strings"
	"errors"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
)

func TestCCHMirrorWritesTypedParquetAndState(t *testing.T) {
	m, err := NewCCHMirror(t.TempDir(), CCHSource{DSN:"postgres://readonly@127.0.0.1/cch", LocalSite:"cn"}, 10, 10*time.Second)
	if err != nil { t.Fatal(err) }
	status := 502
	req := CCHRequestFact{
		SourceSite:"cn", SourceRowID:7, CCHRequestID:"cch-7", CreatedAt:1700000000, UpdatedAt:1700000010,
		FinalStatusCode:&status, EffectiveStatusCode:&status, Fake200Detected:true, Fake200Code:"FAKE_200_JSON_ERROR_MESSAGE_NON_EMPTY",
		TerminalFailure:true, ErrorMessage:"JSON error.message 非空", CostUSD:0.12,
	}
	if _, err := m.writeRequests(context.Background(), []CCHRequestFact{req}); err != nil { t.Fatal(err) }
	if err := m.saveState(); err != nil { t.Fatal(err) }
	if _, err := os.Stat(filepath.Join(m.Root, "requests")); err != nil { t.Fatal(err) }
	db, err := sql.Open("duckdb", "")
	if err != nil { t.Fatal(err) }
	defer db.Close()
	var got int
	path := filepath.Join(m.Root, "requests")
	if err := db.QueryRow("SELECT count(*) FROM read_parquet(?)", filepath.Join(path, "*.parquet")).Scan(&got); err != nil { t.Fatal(err) }
	if got != 1 { t.Fatalf("rows=%d", got) }
	var code string
	if err := db.QueryRow("SELECT fake200_code FROM read_parquet(?)", filepath.Join(path, "*.parquet")).Scan(&code); err != nil { t.Fatal(err) }
	if code != req.Fake200Code { t.Fatalf("code=%q", code) }
	if _, err := os.Stat(filepath.Join(m.Root, "state.json")); err != nil { t.Fatal(err) }
}

func TestRewindCCHCursorReopensSameSecondCorrection(t *testing.T) {
	persisted := CCHMirrorCursor{Stamp: 1700000123, ID: 42}
	corrected := CCHMirrorCursor{Stamp: 1700000123, ID: 42}
	rewound := rewindCCHCursor(persisted)
	if rewound.Stamp >= persisted.Stamp || rewound.ID != 0 {
		t.Fatalf("rewound cursor=%+v, persisted=%+v", rewound, persisted)
	}
	if cchCursorAfter(corrected, persisted) {
		t.Fatal("strict persisted cursor unexpectedly includes an in-place same-second correction")
	}
	if !cchCursorAfter(corrected, rewound) {
		t.Fatalf("rewound cursor=%+v does not include same-second correction=%+v", rewound, corrected)
	}
}

func TestCCHMirrorManifestPublishesOnlyCompleteGeneration(t *testing.T) {
	m, err := NewCCHMirror(t.TempDir(), CCHSource{DSN:"postgres://readonly@127.0.0.1/cch", LocalSite:"cn"}, 10, 10*time.Second)
	if err != nil { t.Fatal(err) }
	status := 200
	old := CCHRequestFact{SourceSite:"cn", SourceRowID:7, CCHRequestID:"cch-7", CreatedAt:1700000000, UpdatedAt:1700000010, FinalStatusCode:&status, EffectiveStatusCode:&status}
	oldRel, err := m.writeRequests(context.Background(), []CCHRequestFact{old})
	if err != nil { t.Fatal(err) }
	oldCursor := CCHMirrorCursor{Stamp:1700000010, ID:7}
	oldState := CCHMirrorState{Version:cchMirrorStateVersion, RequestFiles:[]string{oldRel}, RequestCursor:oldCursor}
	oldManifest := CCHMirrorManifest{Version:cchMirrorManifestVersion, Generation:"legacy", RequestFiles:[]string{oldRel}, RequestCursor:oldCursor}
	if err := m.saveManifest(oldManifest); err != nil { t.Fatal(err) }
	staging := filepath.Join(m.Root, ".staging", "interrupted")
	newer := old
	newer.UpdatedAt = 1700000010
	newRel, err := m.writeRequestsAt(context.Background(), staging, "requests", []CCHRequestFact{newer})
	if err != nil { t.Fatal(err) }

	loaded, err := m.loadManifest(oldState)
	if err != nil { t.Fatal(err) }
	if len(loaded.RequestFiles) != 1 || loaded.RequestFiles[0] != oldRel || loaded.RequestCursor != oldCursor {
		t.Fatalf("interrupted staging changed published manifest: %+v", loaded)
	}
	db, err := sql.Open("duckdb", "")
	if err != nil { t.Fatal(err) }
	defer db.Close()
	var publishedRows int
	if err := db.QueryRow("SELECT count(*) FROM read_parquet(?)", filepath.Join(m.Root, loaded.RequestFiles[0])).Scan(&publishedRows); err != nil { t.Fatal(err) }
	if publishedRows != 1 { t.Fatalf("published rows=%d, want 1", publishedRows) }

	finalRoot := filepath.Join(m.Root, "snapshots", "resumed")
	if err := os.MkdirAll(filepath.Dir(finalRoot), 0700); err != nil { t.Fatal(err) }
	if err := os.Rename(staging, finalRoot); err != nil { t.Fatal(err) }
	newPublishedRel := filepath.Join("snapshots", "resumed", newRel)
	resumed := oldManifest
	resumed.Generation = "resumed"
	resumed.RequestFiles = append(resumed.RequestFiles, newPublishedRel)
	resumed.RequestCursor = CCHMirrorCursor{Stamp:1700000011, ID:8}
	if err := m.saveManifest(resumed); err != nil { t.Fatal(err) }
	loaded, err = m.loadManifest(oldState)
	if err != nil { t.Fatal(err) }
	if loaded.RequestCursor == oldCursor || len(loaded.RequestFiles) != 2 {
		t.Fatalf("resumed manifest=%+v", loaded)
	}

	var dedupedRows int
	query := `SELECT count(*) FROM (
		SELECT source_site_id, source_row_id, updated_at,
			row_number() OVER (PARTITION BY source_site_id, source_row_id ORDER BY updated_at DESC) AS rn
		FROM (
			SELECT source_site_id, source_row_id, updated_at FROM read_parquet(?)
			UNION ALL
			SELECT source_site_id, source_row_id, updated_at FROM read_parquet(?)
		)
	) WHERE rn = 1`
	if err := db.QueryRow(query, filepath.Join(m.Root, oldRel), filepath.Join(m.Root, newPublishedRel)).Scan(&dedupedRows); err != nil { t.Fatal(err) }
	if dedupedRows != 1 { t.Fatalf("deduped rows=%d, want 1", dedupedRows) }
}

func TestCCHMirrorManifestFileIsAtomic(t *testing.T) {
	m, err := NewCCHMirror(t.TempDir(), CCHSource{DSN:"postgres://readonly@127.0.0.1/cch", LocalSite:"cn"}, 10, 10*time.Second)
	if err != nil { t.Fatal(err) }
	manifest := CCHMirrorManifest{
		Version: cchMirrorManifestVersion,
		Generation: "generation-1",
		PublishedAt: 1700000000,
		RequestCursor: CCHMirrorCursor{Stamp:1700000000, ID:7},
	}
	if err := m.saveManifest(manifest); err != nil { t.Fatal(err) }
	if _, err := os.Stat(filepath.Join(m.Root, ".manifest.tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary manifest remains after publish: %v", err)
	}
	data, err := os.ReadFile(m.manifestPath())
	if err != nil { t.Fatal(err) }
	if !strings.Contains(string(data), `"generation": "generation-1"`) {
		t.Fatalf("published manifest=%s", data)
	}
	loaded, err := m.loadManifest(CCHMirrorState{})
	if err != nil { t.Fatal(err) }
	if loaded.Generation != "generation-1" || loaded.RequestCursor != manifest.RequestCursor {
		t.Fatalf("loaded manifest=%+v", loaded)
	}
}
