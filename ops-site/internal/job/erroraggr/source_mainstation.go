package erroraggr

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"
)

const (
	mainStationFetchLimit = 10000
	sampleMaxBytes        = 500
)

type MainStationSource struct {
	db     *gorm.DB
	parser *ErrorParser
}

func NewMainStationSource(db *gorm.DB) *MainStationSource {
	return &MainStationSource{
		db:     db,
		parser: NewErrorParser(),
	}
}

// FetchSince 查询主站错误日志 (type=5)，时间区间为 (since, until]
func (m *MainStationSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
	var logs []struct {
		Id        int64
		ChannelId int
		Content   string
		Other     string
		CreatedAt int64
	}

	sinceSec := since.Unix()
	untilSec := until.Unix()

	result := m.db.WithContext(ctx).Table("logs").
		Where("type = ? AND created_at > ? AND created_at <= ?", 5, sinceSec, untilSec).
		Select("id, channel_id, content, other, created_at").
		Order("created_at ASC").
		Limit(mainStationFetchLimit).
		Find(&logs)

	if result.Error != nil {
		return nil, result.Error
	}

	if len(logs) >= mainStationFetchLimit {
		log.Printf("[erroraggr] mainstation FetchSince hit limit %d, range (%s, %s] — remaining errors deferred to next tick",
			mainStationFetchLimit, since.Format(time.RFC3339), until.Format(time.RFC3339))
	}

	rawErrors := make([]RawError, len(logs))
	for i, lg := range logs {
		errorCode := m.parser.ParseErrorCode(lg.Content, lg.Other)
		sample := lg.Content
		if len(sample) > sampleMaxBytes {
			sample = sample[:sampleMaxBytes]
		}

		rawErrors[i] = RawError{
			ChannelID: int64(lg.ChannelId),
			ErrorCode: errorCode,
			Timestamp: time.Unix(lg.CreatedAt, 0),
			Sample:    sample,
			Source:    "mainstation",
		}
	}

	return rawErrors, nil
}
