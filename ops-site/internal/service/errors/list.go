package errorservice

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// ListRequest 错误列表查询请求
type ListRequest struct {
	ChannelID   *int
	Source      string
	WindowStart *time.Time
	WindowEnd   *time.Time
	Page        int
	PageSize    int
}

// ErrorRecord 错误聚合记录（service 层响应类型）
type ErrorRecord struct {
	ID          int       `json:"id"`
	ChannelID   int       `json:"channel_id"`
	ErrorCode   string    `json:"error_code"`
	WindowStart time.Time `json:"window_start"`
	WindowEnd   time.Time `json:"window_end"`
	Count       int       `json:"count"`
	Sample      string    `json:"sample"`
	Source      string    `json:"source"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ListResponse 错误列表响应
type ListResponse struct {
	Items    []ErrorRecord `json:"items"`
	Total    int64         `json:"total"`
	Page     int           `json:"page"`
	PageSize int           `json:"page_size"`
}

// Service 错误聚合服务
type Service struct {
	repo *opsdb.ErrorAggregationRepo
}

// New 创建 Service
func New(repo *opsdb.ErrorAggregationRepo) *Service {
	return &Service{repo: repo}
}

// List 查询错误聚合记录
func (s *Service) List(ctx context.Context, req ListRequest) (*ListResponse, error) {
	// 设置分页默认值
	page := req.Page
	if page < 1 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize < 1 || pageSize > 200 {
		pageSize = 20
	}

	filter := opsdb.ListErrorAggregationFilter{
		ChannelID:   req.ChannelID,
		Source:      req.Source,
		WindowStart: req.WindowStart,
		WindowEnd:   req.WindowEnd,
		Page:        page,
		PageSize:    pageSize,
	}

	records, total, err := s.repo.List(ctx, filter)
	if err != nil {
		return nil, err
	}

	items := make([]ErrorRecord, len(records))
	for i, r := range records {
		items[i] = ErrorRecord{
			ID:          r.ID,
			ChannelID:   r.ChannelID,
			ErrorCode:   r.ErrorCode,
			WindowStart: r.WindowStart,
			WindowEnd:   r.WindowEnd,
			Count:       r.Count,
			Sample:      r.Sample,
			Source:      r.Source,
			CreatedAt:   r.CreatedAt,
			UpdatedAt:   r.UpdatedAt,
		}
	}

	return &ListResponse{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}
