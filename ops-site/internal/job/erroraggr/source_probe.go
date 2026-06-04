package erroraggr

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// ProbeErrorSource 从探活历史记录提取错误信息
type ProbeErrorSource struct {
	probeRepo *opsdb.ProbeHistoryRepo
	errParser *ErrorParser
}

func NewProbeErrorSource(probeRepo *opsdb.ProbeHistoryRepo) *ProbeErrorSource {
	return &ProbeErrorSource{
		probeRepo: probeRepo,
		errParser: NewErrorParser(),
	}
}

// FetchSince 获取指定时间范围内的失败探活记录，时间区间为 (since, until]
func (s *ProbeErrorSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
	histories, err := s.probeRepo.GetFailedSince(ctx, since, until)
	if err != nil {
		return nil, err
	}

	if len(histories) == 0 {
		return []RawError{}, nil
	}

	result := make([]RawError, 0, len(histories))
	for _, history := range histories {
		errorCode := s.errParser.ParseErrorCode(history.ErrorMsg, "")
		sample := history.ErrorMsg
		if len(sample) > sampleMaxBytes {
			sample = sample[:sampleMaxBytes]
		}

		rawErr := RawError{
			ChannelID: int64(history.ChannelID),
			ErrorCode: errorCode,
			Timestamp: history.TS,
			Sample:    sample,
			Source:    "probe",
		}
		result = append(result, rawErr)
	}

	return result, nil
}
