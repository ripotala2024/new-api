package erroraggr

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"gorm.io/gorm"
)

// MainStationSource 主站日志错误源
type MainStationSource struct {
	db     *gorm.DB
	parser *ErrorParser
}

// NewMainStationSource 创建主站日志错误源
func NewMainStationSource(db *gorm.DB) *MainStationSource {
	return &MainStationSource{
		db:     db,
		parser: NewErrorParser(),
	}
}

// FetchSince 查询指定时间范围内的主站错误日志 (type=5)
func (m *MainStationSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
	// 获取主站 DB 实例（从 opsdb 的数据源获取）
	// 注：这里假设主站 DB 可通过 opsdb 获取，或通过 deps 注入
	// 暂时通过 GORM 连接查询主站 logs 表

	var logs []struct {
		Id        int64
		ChannelId int
		Content   string
		Other     string
		CreatedAt int64
	}

	// 时间戳转换：time.Time -> Unix 秒
	sinceSec := since.Unix()
	untilSec := until.Unix()

	// 查询主站 logs 表，type=5 为错误日志
	result := m.db.Table("logs").
		Where("type = ? AND created_at >= ? AND created_at < ?", 5, sinceSec, untilSec).
		Select("id, channel_id, content, other, created_at").
		Find(&logs)

	if result.Error != nil {
		return nil, result.Error
	}

	// 转换为 RawError 切片
	rawErrors := make([]RawError, len(logs))
	for i, log := range logs {
		// 使用 parser 的三层降级提取错误码
		errorCode := m.parser.ParseErrorCode(log.Content, log.Other)

		rawErrors[i] = RawError{
			ChannelID: int64(log.ChannelId),
			ErrorCode: errorCode,
			Timestamp: time.Unix(log.CreatedAt, 0),
			Sample:    log.Content,
			Source:    "mainstation",
		}
	}

	return rawErrors, nil
}
