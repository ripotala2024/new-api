package errorservice

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func setupSummaryDB(t *testing.T) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&opsdb.ErrorAggregation{}); err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 6, 11, 10, 0, 0, 0, time.UTC)
	rows := []opsdb.ErrorAggregation{
		// channel 1：两个相邻 5min 窗口的 502，应归并进同一个 1h 桶
		{ChannelID: 1, ErrorCode: "502", WindowStart: base, WindowEnd: base.Add(5 * time.Minute), Count: 3, Source: "mainstation"},
		{ChannelID: 1, ErrorCode: "502", WindowStart: base.Add(5 * time.Minute), WindowEnd: base.Add(10 * time.Minute), Count: 2, Source: "mainstation"},
		// channel 2：另一错误码 + 下一个小时的窗口
		{ChannelID: 2, ErrorCode: "timeout", WindowStart: base.Add(time.Hour), WindowEnd: base.Add(time.Hour + 5*time.Minute), Count: 10, Source: "probe"},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	return New(opsdb.NewErrorAggregationRepo(db))
}

func TestSummary_TotalTopNAndTrendBuckets(t *testing.T) {
	svc := setupSummaryDB(t)

	resp, err := svc.Summary(context.Background(), SummaryRequest{BucketSec: 3600, TopN: 10})
	if err != nil {
		t.Fatal(err)
	}

	if resp.Total != 15 {
		t.Fatalf("total: want 15, got %d", resp.Total)
	}
	if resp.DistinctChannels != 2 || resp.DistinctCodes != 2 {
		t.Fatalf("distinct: channels=%d codes=%d", resp.DistinctChannels, resp.DistinctCodes)
	}

	// Top 渠道按次数降序：channel 2 (10) > channel 1 (5)
	if len(resp.Channels) != 2 || resp.Channels[0].ChannelID != 2 || resp.Channels[0].Count != 10 ||
		resp.Channels[1].ChannelID != 1 || resp.Channels[1].Count != 5 {
		t.Fatalf("channels: %+v", resp.Channels)
	}

	// Top 错误码：timeout (10) > 502 (5)
	if len(resp.Codes) != 2 || resp.Codes[0].ErrorCode != "timeout" || resp.Codes[1].ErrorCode != "502" {
		t.Fatalf("codes: %+v", resp.Codes)
	}

	// 趋势：两个 5min 窗口的 502 归并进 10:00 桶（count=5），timeout 在 11:00 桶
	if len(resp.Trend) != 2 {
		t.Fatalf("trend len: want 2, got %d (%+v)", len(resp.Trend), resp.Trend)
	}
	if resp.Trend[0].ErrorCode != "502" || resp.Trend[0].Count != 5 {
		t.Fatalf("trend[0]: %+v", resp.Trend[0])
	}
	if got := resp.Trend[0].BucketStart.UTC().Format("15:04"); got != "10:00" {
		t.Fatalf("trend[0] bucket: want 10:00, got %s", got)
	}
	if resp.Trend[1].ErrorCode != "timeout" || resp.Trend[1].Count != 10 {
		t.Fatalf("trend[1]: %+v", resp.Trend[1])
	}
}

func TestSummary_SourceAndWindowFilter(t *testing.T) {
	svc := setupSummaryDB(t)

	start := time.Date(2026, 6, 11, 10, 30, 0, 0, time.UTC)
	resp, err := svc.Summary(context.Background(), SummaryRequest{
		Source:      "probe",
		WindowStart: &start,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Total != 10 || len(resp.Channels) != 1 || resp.Channels[0].ChannelID != 2 {
		t.Fatalf("filtered summary: total=%d channels=%+v", resp.Total, resp.Channels)
	}
}

func TestSummary_EmptyResult(t *testing.T) {
	svc := setupSummaryDB(t)

	end := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	resp, err := svc.Summary(context.Background(), SummaryRequest{WindowEnd: &end})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Total != 0 || len(resp.Channels) != 0 || len(resp.Codes) != 0 || len(resp.Trend) != 0 {
		t.Fatalf("empty summary: %+v", resp)
	}
}
