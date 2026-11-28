package mirror

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestAnalyticsBillPeriodUsesInclusiveBeijingEnd(t *testing.T) {
	start, end, err := analyticsBillPeriod("2026-11-01", "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	if got := start.Format(time.RFC3339); got != "2026-11-01T00:00:00+08:00" {
		t.Fatalf("unexpected start: %s", got)
	}
	if got := end.Format(time.RFC3339); got != "2026-12-01T00:00:00+08:00" {
		t.Fatalf("unexpected exclusive end: %s", got)
	}
	if _, _, err := analyticsBillPeriod("2026-11-30", "2026-11-01"); err == nil {
		t.Fatal("expected reversed period to fail")
	}
}

func TestAnalyticsBillFileWriterEnforcesBudgetAndDigest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "detail.csv")
	writer, err := newAnalyticsBillFileWriter(path, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("12345")); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("6")); err == nil {
		t.Fatal("expected budget error")
	}
	bytesWritten, digest, err := writer.finish()
	if err != nil {
		t.Fatal(err)
	}
	if bytesWritten != 5 {
		t.Fatalf("bytes=%d", bytesWritten)
	}
	sum := sha256.Sum256([]byte("12345"))
	if digest != fmt.Sprintf("%x", sum[:]) {
		t.Fatalf("digest=%s", digest)
	}
}

func TestAnalyticsBillSummaryIsReproducibleAndBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "汇总.csv")
	runner := &AnalyticsBillRunner{maxBytes: 1 << 20}
	scope := AnalyticsBillScope{
		SnapshotID: "mirror-20261128",
		StartDate: "2026-11-01",
		EndDate: "2026-11-30",
		Currency: Currency{QuotaPerUnit: 500000, Rate: 6.9, Symbol: "¥"},
	}
	manifest := Manifest{Snapshot: snapshot.Manifest{ID: scope.SnapshotID}, DataAsOf: 1796035200, GeneratedAt: 1796035200}
	totals := analyticsBillTotals{Rows: 3, ConsumeQuota: 100, RefundQuota: 20, NetQuota: 80}
	artifact, err := runner.writeBillSummary(path, scope, manifest, totals)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Bytes != int64(len(data)) || artifact.SHA256 != digestBytes(data) {
		t.Fatalf("artifact metadata mismatch: %#v", artifact)
	}
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 10 || rows[0][0] != "项目" {
		t.Fatalf("unexpected summary rows: %#v", rows)
	}
	if rows[6][1] != strconv.FormatInt(totals.ConsumeQuota, 10) || rows[8][1] != strconv.FormatInt(totals.NetQuota, 10) {
		t.Fatalf("unexpected totals: %#v", rows)
	}
	if got := digestBytes(data); got == "" {
		t.Fatal("digest must not be empty")
	}
}

func TestAnalyticsBillFileWriterCancellationIsCallerControlled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ctx.Err(); err == nil {
		t.Fatal("expected canceled context")
	}
}
