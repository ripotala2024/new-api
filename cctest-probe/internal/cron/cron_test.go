package cron

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCron_Invalid(t *testing.T) {
	cases := []struct {
		name string
		expr string
	}{
		{"空串", ""},
		{"只有空格", "   "},
		{"字段数不足", "0 3 * *"},
		{"字段数过多", "0 3 * * * *"},
		{"分钟超范围", "60 * * * *"},
		{"分钟为负", "-1 * * * *"},
		{"小时超范围", "0 24 * * *"},
		{"日为 0", "0 0 0 * *"},
		{"日超范围", "0 0 32 * *"},
		{"月为 0", "0 0 1 0 *"},
		{"月超范围", "0 0 1 13 *"},
		{"周超范围", "0 0 * * 8"},
		{"步长为 0", "*/0 * * * *"},
		{"步长为负", "*/-1 * * * *"},
		{"反向区间", "0 5-1 * * *"},
		{"非数字", "abc * * * *"},
		{"区间端点非数字", "0 a-5 * * *"},
		{"空列表项", "0,,30 * * * *"},
		{"步长非数字", "*/x * * * *"},
		{"区间超范围", "0 0-99 * * *"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.expr)
			require.Error(t, err, "表达式 %q 应当被拒绝", tc.expr)
		})
	}
}

// at 按本地时区构造一个时刻，便于表驱动断言。
func at(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	require.NoError(t, err)
	return ts
}

func TestDue_EveryFourHoursOnTheHour(t *testing.T) {
	// probe.yaml 里浅测的默认节奏。
	s, err := Parse("0 */4 * * *")
	require.NoError(t, err)

	due := []string{
		"2026-10-19 00:00", "2026-10-19 04:00", "2026-10-19 08:00",
		"2026-10-19 12:00", "2026-10-19 16:00", "2026-10-19 20:00",
	}
	for _, ts := range due {
		assert.True(t, s.Due(at(t, ts)), "%s 应当触发", ts)
	}

	notDue := []string{
		"2026-10-19 00:01", "2026-10-19 01:00", "2026-10-19 03:59",
		"2026-10-19 05:00", "2026-10-19 23:00",
	}
	for _, ts := range notDue {
		assert.False(t, s.Due(at(t, ts)), "%s 不应触发", ts)
	}
}

func TestDue_DailyAtThree(t *testing.T) {
	// probe.yaml 里深测的默认节奏。
	s, err := Parse("0 3 * * *")
	require.NoError(t, err)

	assert.True(t, s.Due(at(t, "2026-10-19 03:00")))
	for h := 0; h < 24; h++ {
		if h == 3 {
			continue
		}
		ts := time.Date(2026, 10, 19, h, 0, 0, 0, time.Local)
		assert.False(t, s.Due(ts), "%02d:00 不应触发", h)
	}
}

func TestDue_ListAndRange(t *testing.T) {
	// 工作日 9-17 点的整点与半点。
	s, err := Parse("0,30 9-17 * * 1-5")
	require.NoError(t, err)

	// 2026-10-21 是周三
	assert.True(t, s.Due(at(t, "2026-10-21 09:00")))
	assert.True(t, s.Due(at(t, "2026-10-21 09:30")))
	assert.True(t, s.Due(at(t, "2026-10-21 17:30")))
	assert.False(t, s.Due(at(t, "2026-10-21 08:30")), "8 点不在 9-17 区间")
	assert.False(t, s.Due(at(t, "2026-10-21 09:15")), "15 分不在 0,30 列表")
	assert.False(t, s.Due(at(t, "2026-10-21 18:00")), "18 点超出区间")

	// 2026-10-24 是周六
	assert.False(t, s.Due(at(t, "2026-10-24 10:00")), "周六不在 1-5")
}

func TestDue_MonthEndBoundary(t *testing.T) {
	// Review Focus #4：自实现 cron 的 bug 高发区。
	s, err := Parse("0 0 31 * *")
	require.NoError(t, err)

	assert.True(t, s.Due(at(t, "2026-01-31 00:00")), "1 月有 31 日")
	assert.True(t, s.Due(at(t, "2026-03-31 00:00")), "3 月有 31 日")
	// 2 月与 4 月没有 31 日，这些时刻根本不存在，故永不触发。
	assert.False(t, s.Due(at(t, "2026-02-28 00:00")))
	assert.False(t, s.Due(at(t, "2026-04-30 00:00")))

	first, err := Parse("0 0 1 * *")
	require.NoError(t, err)
	for _, ts := range []string{"2026-01-01 00:00", "2026-02-01 00:00", "2026-12-01 00:00"} {
		assert.True(t, first.Due(at(t, ts)), "%s 应当触发", ts)
	}
}

func TestDue_LeapDay(t *testing.T) {
	s, err := Parse("0 12 29 2 *")
	require.NoError(t, err)
	assert.True(t, s.Due(at(t, "2024-02-29 12:00")), "2024 是闰年")
	assert.False(t, s.Due(at(t, "2024-02-28 12:00")))
}

func TestDue_SundayAcceptsZeroAndSeven(t *testing.T) {
	// 标准 cron 语义：周日既是 0 也是 7。
	sunday := at(t, "2026-10-18 06:00") // 2026-10-18 是周日
	require.Equal(t, time.Sunday, sunday.Weekday())

	byZero, err := Parse("0 6 * * 0")
	require.NoError(t, err)
	assert.True(t, byZero.Due(sunday))

	bySeven, err := Parse("0 6 * * 7")
	require.NoError(t, err)
	assert.True(t, bySeven.Due(sunday), "7 也应当匹配周日")
}

func TestDue_DayAndWeekdayBothRestrictedIsUnion(t *testing.T) {
	// POSIX cron 的既定语义：日与周同时非 * 时取并集，不是交集。
	// 与直觉相反，但不该自创行为——运维照抄标准 cron 表达式时期望标准语义。
	s, err := Parse("0 0 13 * 5")
	require.NoError(t, err)

	// 2026-10-13 是周二：命中"13 日"分量
	assert.True(t, s.Due(at(t, "2026-10-13 00:00")), "13 日应当触发（日分量）")
	// 2026-10-16 是周五：命中"周五"分量
	assert.True(t, s.Due(at(t, "2026-10-16 00:00")), "周五应当触发（周分量）")
	// 2026-10-14 是周三，既不是 13 日也不是周五
	assert.False(t, s.Due(at(t, "2026-10-14 00:00")))
}

func TestDue_IgnoresSecondsAndSubMinute(t *testing.T) {
	// 调度器按分钟节拍唤醒，Due 不该受秒与纳秒影响——
	// 否则同一分钟内两次唤醒会得到不同判定。
	s, err := Parse("0 3 * * *")
	require.NoError(t, err)

	base := time.Date(2026, 10, 19, 3, 0, 0, 0, time.Local)
	for _, sec := range []int{0, 1, 30, 59} {
		ts := base.Add(time.Duration(sec) * time.Second)
		assert.True(t, s.Due(ts), "03:00:%02d 应当触发", sec)
	}
	withNanos := base.Add(500 * time.Millisecond)
	assert.True(t, s.Due(withNanos))
}

func TestDue_AllWildcardsAlwaysDue(t *testing.T) {
	s, err := Parse("* * * * *")
	require.NoError(t, err)
	assert.True(t, s.Due(at(t, "2026-10-19 00:00")))
	assert.True(t, s.Due(at(t, "2026-07-04 13:37")))
}

func TestDue_StepWithinRange(t *testing.T) {
	s, err := Parse("0 8-18/2 * * *")
	require.NoError(t, err)
	assert.True(t, s.Due(at(t, "2026-10-19 08:00")))
	assert.True(t, s.Due(at(t, "2026-10-19 10:00")))
	assert.True(t, s.Due(at(t, "2026-10-19 18:00")))
	assert.False(t, s.Due(at(t, "2026-10-19 09:00")))
	assert.False(t, s.Due(at(t, "2026-10-19 20:00")), "超出区间上界")
}

func TestParse_AcceptsProductionExpressions(t *testing.T) {
	// probe.yaml 里实际使用的两个表达式必须可解析。
	for _, expr := range []string{"0 */4 * * *", "0 3 * * *"} {
		_, err := Parse(expr)
		require.NoError(t, err, "生产配置里的 %q 必须可解析", expr)
	}
}

func TestNext_FindsUpcomingTrigger(t *testing.T) {
	cases := []struct {
		name string
		expr string
		from string
		want string
	}{
		{"当天稍后", "0 3 * * *", "2026-10-19 01:30", "2026-10-19 03:00"},
		{"今天已过要跨天", "0 3 * * *", "2026-10-19 04:00", "2026-10-20 03:00"},
		{"每 4 小时", "0 */4 * * *", "2026-10-19 05:10", "2026-10-19 08:00"},
		{"每 2 小时", "0 */2 * * *", "2026-10-19 23:30", "2026-10-20 00:00"},
		{"每分钟", "* * * * *", "2026-10-19 10:00", "2026-10-19 10:01"},
		{"跨月", "0 0 1 * *", "2026-10-19 10:00", "2026-11-01 00:00"},
		{"按周", "0 9 * * 1", "2026-10-19 10:00", "2026-10-26 09:00"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Parse(tc.expr)
			require.NoError(t, err)
			next, ok := s.Next(at(t, tc.from))
			require.True(t, ok, "应当能算出下次触发时间")
			assert.Equal(t, at(t, tc.want), next)
		})
	}
}

// Next 必须给出严格大于 from 的时刻。否则调度器用它渲染"下次检测时间"时，
// 恰好落在触发点上的那一分钟会显示成"就是现在"并永远不前进。
func TestNext_IsStrictlyAfterFrom(t *testing.T) {
	s, err := Parse("0 3 * * *")
	require.NoError(t, err)

	from := at(t, "2026-10-19 03:00")
	require.True(t, s.Due(from), "前置条件：from 本身就是触发点")

	next, ok := s.Next(from)
	require.True(t, ok)
	assert.Equal(t, at(t, "2026-10-20 03:00"), next)
}

// 2 月 30 日永不存在。返回 false 而不是死循环或给一个错的日期——
// 调度器据此在页面上标"该表达式永不触发"，这正是最该被看见的配置错误。
func TestNext_ReportsUnreachableExpression(t *testing.T) {
	s, err := Parse("0 0 30 2 *")
	require.NoError(t, err)

	_, ok := s.Next(at(t, "2026-10-19 10:00"))
	assert.False(t, ok, "2 月 30 日不存在，应当报告无下次触发")
}
