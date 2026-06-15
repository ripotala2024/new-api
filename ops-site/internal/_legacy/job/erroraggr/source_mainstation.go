package erroraggr

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

const (
	mainStationFetchLimit = 1000
	// mainStationMaxPages 防 schema 异常 / 漏过滤导致死循环；1000 * 50 = 50k 条 / tick 已足够。
	mainStationMaxPages = 50
	sampleMaxBytes      = 500
)

// SQLExecClient 抽象 sqlexecclient.Client 便于测试。
type SQLExecClient interface {
	Exec(ctx context.Context, name string, params map[string]interface{}) (*sqlexecclient.QueryResult, error)
}

// MainStationSource 通过 sqlexecclient 走 SqlExecAPI 拉主站 logs 表 type=5。
//
// 与旧实现（直连 PG）相比：
//   - 不再开 GORM PG 连接池，主站只读全部走 HTTP（CLAUDE.md 铁律 #2/#10）
//   - 单页 1000，按 (since, until] 时间窗 + offset 翻页，避开 max_rows 截断
type MainStationSource struct {
	client SQLExecClient
	parser *ErrorParser
}

func NewMainStationSource(client SQLExecClient) *MainStationSource {
	return &MainStationSource{client: client, parser: NewErrorParser()}
}

// mainstationLogRow 与模板 logs_list_recent_errors 的 SELECT 列严格对齐。
type mainstationLogRow struct {
	ID        int64  `gorm:"column:id"`
	ChannelID int64  `gorm:"column:channel_id"`
	Content   string `gorm:"column:content"`
	Other     string `gorm:"column:other"`
	CreatedAt int64  `gorm:"column:created_at"`
}

// FetchSince 拉主站 logs 表 type=5 且时间区间 (since, until] 的错误。
// 内部按 1000 条/页翻页直至最后一页不足或达到 mainStationMaxPages。
func (m *MainStationSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
	sinceSec := since.Unix()
	untilSec := until.Unix()

	out := make([]RawError, 0, mainStationFetchLimit)
	offset := 0
	for page := 0; page < mainStationMaxPages; page++ {
		params := map[string]interface{}{
			"type":      5,
			"since_sec": sinceSec,
			"until_sec": untilSec,
			"limit":     mainStationFetchLimit,
			"offset":    offset,
		}
		result, err := m.client.Exec(ctx, "logs_list_recent_errors", params)
		if err != nil {
			return nil, fmt.Errorf("erroraggr: sqlexec logs_list_recent_errors page=%d: %w", page, err)
		}

		var rows []mainstationLogRow
		if _, err := sqlexecclient.ScanRows(result, &rows); err != nil {
			return nil, fmt.Errorf("erroraggr: scan logs page=%d: %w", page, err)
		}

		for _, r := range rows {
			errorCode := m.parser.ParseErrorCode(r.Content, r.Other)
			sample := r.Content
			if len(sample) > sampleMaxBytes {
				sample = sample[:sampleMaxBytes]
			}
			out = append(out, RawError{
				ChannelID: r.ChannelID,
				ErrorCode: errorCode,
				Timestamp: time.Unix(r.CreatedAt, 0),
				Sample:    sample,
				Source:    "mainstation",
			})
		}

		if len(rows) < mainStationFetchLimit {
			return out, nil
		}
		offset += mainStationFetchLimit
	}

	log.Printf("[erroraggr] mainstation FetchSince hit page cap %d (%d rows pulled), range (%s, %s] — remainder deferred to next tick",
		mainStationMaxPages, len(out), since.Format(time.RFC3339), until.Format(time.RFC3339))
	return out, nil
}
