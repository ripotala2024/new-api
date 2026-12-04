package mirror

import (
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
