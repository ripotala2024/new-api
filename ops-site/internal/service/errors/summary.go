package errorservice

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// SummaryRequest 全局错误聚合请求（报错大屏）
type SummaryRequest struct {
	Source      string
	WindowStart *time.Time
	WindowEnd   *time.Time
	BucketSec   int // 趋势图分桶粒度（秒）
	TopN        int
}

// TrendPoint 趋势图数据点：一个时间桶内某错误码的次数
type TrendPoint struct {
	BucketStart time.Time `json:"bucket_start"`
	ErrorCode   string    `json:"error_code"`
	Count       int       `json:"count"`
}

// SummaryResponse 全局错误聚合响应
type SummaryResponse struct {
	Total            int64                     `json:"total"`
	DistinctChannels int                       `json:"distinct_channels"`
	DistinctCodes    int                       `json:"distinct_codes"`
	Channels         []opsdb.ChannelErrorCount `json:"channels"`
	Codes            []opsdb.CodeErrorCount    `json:"codes"`
	Trend            []TrendPoint              `json:"trend"`
}

// Summary 计算时间窗内的全局错误概览：总数 + Top-N 渠道/错误码 + 分桶趋势
func (s *Service) Summary(ctx context.Context, req SummaryRequest) (*SummaryResponse, error) {
	topN := req.TopN
	if topN < 1 || topN > 50 {
		topN = 10
	}
	bucketSec := req.BucketSec
	if bucketSec < 300 || bucketSec > 86400 {
		bucketSec = 3600
	}

	filter := opsdb.SummaryFilter{
		Source:      req.Source,
		WindowStart: req.WindowStart,
		WindowEnd:   req.WindowEnd,
		TopN:        topN,
	}

	total, err := s.repo.SummaryTotal(ctx, filter)
	if err != nil {
		return nil, err
	}
	distinct, err := s.repo.SummaryDistinctCounts(ctx, filter)
	if err != nil {
		return nil, err
	}
	channels, err := s.repo.SummaryByChannel(ctx, filter)
	if err != nil {
		return nil, err
	}
	codes, err := s.repo.SummaryByCode(ctx, filter)
	if err != nil {
		return nil, err
	}
	windows, err := s.repo.SummaryWindows(ctx, filter)
	if err != nil {
		return nil, err
	}

	// Go 侧按 bucketSec 归并窗口（窗口本身 5min 对齐，桶取整到 bucketSec 边界）
	type bucketKey struct {
		unix int64
		code string
	}
	merged := make(map[bucketKey]int)
	order := make([]bucketKey, 0)
	step := int64(bucketSec)
	for _, w := range windows {
		k := bucketKey{unix: (w.WindowStart.Unix() / step) * step, code: w.ErrorCode}
		if _, ok := merged[k]; !ok {
			order = append(order, k)
		}
		merged[k] += w.Count
	}
	trend := make([]TrendPoint, 0, len(order))
	for _, k := range order {
		trend = append(trend, TrendPoint{
			BucketStart: time.Unix(k.unix, 0).UTC(),
			ErrorCode:   k.code,
			Count:       merged[k],
		})
	}

	if channels == nil {
		channels = []opsdb.ChannelErrorCount{}
	}
	if codes == nil {
		codes = []opsdb.CodeErrorCount{}
	}

	return &SummaryResponse{
		Total:            total,
		DistinctChannels: distinct.Channels,
		DistinctCodes:    distinct.Codes,
		Channels:         channels,
		Codes:            codes,
		Trend:            trend,
	}, nil
}
