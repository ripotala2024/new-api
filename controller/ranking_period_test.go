package controller

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestParseRankingDate 锁定两种精度的解析语义与 dateOnly 标志。
//
// dateOnly 是区分「这一天」与「这一秒」的唯一依据：调用方靠它决定
// end_date 是否展开到 23:59:59。标志算错会让区间整体偏移一天。
func TestParseRankingDate(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)

	cases := []struct {
		name     string
		input    string
		wantTime time.Time
		wantOnly bool
		wantErr  bool
	}{
		{
			name:     "秒级精度按字面值解析",
			input:    "2026-08-20 10:30:45",
			wantTime: time.Date(2026, 8, 20, 10, 30, 45, 0, loc),
			wantOnly: false,
		},
		{
			name:     "秒级零点不应被当成纯日期",
			input:    "2026-08-20 00:00:00",
			wantTime: time.Date(2026, 8, 20, 0, 0, 0, 0, loc),
			wantOnly: false,
		},
		{
			name:     "纯日期标记 dateOnly",
			input:    "2026-08-20",
			wantTime: time.Date(2026, 8, 20, 0, 0, 0, 0, loc),
			wantOnly: true,
		},
		{
			name:    "分钟精度不受支持",
			input:   "2026-08-20 10:30",
			wantErr: true,
		},
		{
			name:    "空串报错",
			input:   "",
			wantErr: true,
		},
		{
			name:    "非日期文本报错",
			input:   "not-a-date",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, dateOnly, err := parseRankingDate("start_date", tc.input, loc)
			if tc.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "start_date", "错误信息需带上字段名便于定位")
				return
			}
			require.NoError(t, err)
			assert.True(t, tc.wantTime.Equal(got), "期望 %v，实际 %v", tc.wantTime, got)
			assert.Equal(t, tc.wantOnly, dateOnly)
		})
	}
}

// TestParsePeriodToTimeRange_Custom 锁定自定义区间的时间戳口径。
//
// 回归背景：改秒级精度前，custom 分支只解析 YYYY-MM-DD，传入带时间的值会
// 解析失败并被静默忽略，start 保持 time.Time 零值（0001-01-01），
// start.Unix() 变成大负数，等价于放开成全量扫描。
func TestParsePeriodToTimeRange_Custom(t *testing.T) {
	loc := time.Now().Location()
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	t.Run("秒级区间按字面值使用，不补到当日末尾", func(t *testing.T) {
		start, end := parsePeriodToTimeRange(
			"custom", "2026-08-20 09:15:30", "2026-08-24 17:45:10")

		assert.Equal(t,
			time.Date(2026, 8, 20, 9, 15, 30, 0, loc).Unix(), start)
		assert.Equal(t,
			time.Date(2026, 8, 24, 17, 45, 10, 0, loc).Unix(), end,
			"结束时间必须是用户选定的那一秒，不得补成 23:59:59")
	})

	t.Run("纯日期保持旧语义：结束展开到当日 23:59:59", func(t *testing.T) {
		start, end := parsePeriodToTimeRange("custom", "2026-08-20", "2026-08-24")

		assert.Equal(t, time.Date(2026, 8, 20, 0, 0, 0, 0, loc).Unix(), start)
		assert.Equal(t,
			time.Date(2026, 8, 24, 23, 59, 59, 0, loc).Unix(), end,
			"旧客户端与历史 URL 依赖该语义，不能变")
	})

	t.Run("混合精度：起止各自按自身格式解析", func(t *testing.T) {
		start, end := parsePeriodToTimeRange(
			"custom", "2026-08-20", "2026-08-24 08:00:00")

		assert.Equal(t, time.Date(2026, 8, 20, 0, 0, 0, 0, loc).Unix(), start)
		assert.Equal(t, time.Date(2026, 8, 24, 8, 0, 0, 0, loc).Unix(), end)
	})

	t.Run("start_date 非法时退化到今日零点而非全量扫描", func(t *testing.T) {
		start, _ := parsePeriodToTimeRange("custom", "2026/08/20", "2026-08-24")

		assert.Equal(t, todayStart.Unix(), start)
		assert.Positive(t, start,
			"解析失败绝不能落到 time.Time 零值：那会得到大负数，放开成全量扫描")
	})

	t.Run("start_date 缺失时退化到今日零点", func(t *testing.T) {
		start, _ := parsePeriodToTimeRange("custom", "", "2026-08-24")

		assert.Equal(t, todayStart.Unix(), start)
	})

	t.Run("end_date 非法时回落到当前时刻", func(t *testing.T) {
		before := time.Now().Unix()
		_, end := parsePeriodToTimeRange("custom", "2026-08-20", "garbage")
		after := time.Now().Unix()

		assert.GreaterOrEqual(t, end, before)
		assert.LessOrEqual(t, end, after)
	})
}

// TestParsePeriodToTimeRange_AllReturnsZero 锁定 all 的哨兵返回值。
// 0,0 被上层 checkAndFallbackTimeRange 当作「无边界」信号，不可改成时间戳。
func TestParsePeriodToTimeRange_AllReturnsZero(t *testing.T) {
	start, end := parsePeriodToTimeRange("all", "", "")

	assert.Zero(t, start)
	assert.Zero(t, end)
}
