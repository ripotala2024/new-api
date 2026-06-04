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

// FetchSince 获取指定时间范围内的失败探活记录，转换为 RawError
func (s *ProbeErrorSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
	// 查询失败的探活记录
	histories, err := s.probeRepo.GetFailedSince(ctx, since, until)
	if err != nil {
		return nil, err
	}

	if len(histories) == 0 {
		return []RawError{}, nil
	}

	// 转换为 RawError 切片
	result := make([]RawError, 0, len(histories))
	for _, history := range histories {
		// 探活没有 other JSON，直接用 err_msg 解析
		errorCode := s.errParser.ParseErrorCode(history.ErrorMsg, "")

		rawErr := RawError{
			ChannelID: int64(history.ChannelID),
			ErrorCode: errorCode,
			Timestamp: history.TS,
			Sample:    history.ErrorMsg,
			Source:    "probe",
		}
		result = append(result, rawErr)
	}

	return result, nil
}
