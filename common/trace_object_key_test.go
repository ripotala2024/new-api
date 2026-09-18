package common

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSanitizeTokenName(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"normal-name", "normal-name"},
		{"name with spaces", "name_with_spaces"},
		{"path/with/slash", "path-with-slash"},
		{"colon:backslash\\question?hash#", "colon-backslash-question-hash-"},
		{"", "unnamed"},
		{"   ", "unnamed"},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.expected, sanitizeTokenName(tc.input), "input: %s", tc.input)
	}
}

func TestTraceSessionObjectKey(t *testing.T) {
	createdAt := time.Date(2026, 8, 15, 10, 30, 0, 0, time.UTC)
	key := TraceSessionObjectKey(123, "my-token", createdAt, "sess-abc")
	assert.Equal(t, "traces/my-token_123/202608/15/session_sess-abc.jsonl", key)
}

// 日目录固定两位：单日数不补零会让 ListObjects 的字典序与日期序不一致，
// 也让「按日目录名精确定位」退化成前缀猜测（"2" 会命中 20-29 日）。
func TestTraceSessionObjectKeyPadsSingleDigitDay(t *testing.T) {
	createdAt := time.Date(2026, 9, 3, 8, 0, 0, 0, time.UTC)
	key := TraceSessionObjectKey(123, "my-token", createdAt, "sess-abc")
	assert.Equal(t, "traces/my-token_123/202609/03/session_sess-abc.jsonl", key)
}

func TestTraceSessionObjectKeyWithSpecialChars(t *testing.T) {
	createdAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	key := TraceSessionObjectKey(456, "token/name with:special", createdAt, "sess-xyz")
	assert.Equal(t, "traces/token-name_with-special_456/202612/01/session_sess-xyz.jsonl", key)
}

func TestTraceTokenObjectPrefix(t *testing.T) {
	prefix := TraceTokenObjectPrefix(123, "my-token")
	assert.Equal(t, "traces/my-token_123/", prefix)
}

func TestTraceSessionObjectPrefix(t *testing.T) {
	createdAt := time.Date(2026, 8, 15, 10, 30, 0, 0, time.UTC)
	prefix := TraceSessionObjectPrefix(123, "my-token", createdAt, "sess-abc")
	assert.Equal(t, "traces/my-token_123/202608/15/session_sess-abc", prefix)
}

func TestTraceDayObjectPrefix(t *testing.T) {
	day := time.Date(2026, 8, 15, 23, 59, 59, 0, time.UTC)
	assert.Equal(t, "traces/my-token_123/202608/15/", TraceDayObjectPrefix(123, "my-token", day))
}

// 日前缀必须只命中当天：不带尾斜杠或不补零都会串到相邻日期。
func TestTraceDayObjectPrefixIsolatesNeighbouringDays(t *testing.T) {
	day1 := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	prefix1 := TraceDayObjectPrefix(123, "my-token", day1)

	for _, other := range []time.Time{
		time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 8, 11, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 8, 19, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
	} {
		key := TraceSessionObjectKey(123, "my-token", other, "sess-x")
		assert.False(t, strings.HasPrefix(key, prefix1),
			"8月1日前缀 %q 不得命中 %s 的对象 %q", prefix1, other.Format("2006-01-02"), key)
	}

	assert.True(t, strings.HasPrefix(
		TraceSessionObjectKey(123, "my-token", day1, "sess-x"), prefix1))
}

// 月前缀在日目录之上，必须覆盖该月所有日目录。
func TestTraceMonthObjectPrefixCoversAllDays(t *testing.T) {
	month := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	prefix := TraceMonthObjectPrefix(123, "my-token", month)
	assert.Equal(t, "traces/my-token_123/202608/", prefix)

	for _, day := range []int{1, 9, 15, 31} {
		key := TraceSessionObjectKey(123, "my-token",
			time.Date(2026, 8, day, 12, 0, 0, 0, time.UTC), "sess-x")
		assert.True(t, strings.HasPrefix(key, prefix), "月前缀应覆盖 8 月 %d 日的对象 %q", day, key)
	}
}

// TestTraceMonthlySessionObjectPrefixSkipsDayDirs 锁住过渡期兼容前缀的关键性质：
// 它只捞月粒度历史对象，不会把整月的日目录一起拉进列举范围
// （否则按日收敛的成本优势就没了）。
//
// TODO(migration): 历史对象重整到日目录后，本测试随该前缀一起删除。
func TestTraceMonthlySessionObjectPrefixSkipsDayDirs(t *testing.T) {
	month := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	prefix := TraceMonthlySessionObjectPrefix(123, "my-token", month)

	monthlyKey := TraceSessionObjectKeyMonthly(123, "my-token", month, "sess-old")
	assert.Equal(t, "traces/my-token_123/202608/session_sess-old.jsonl", monthlyKey)
	assert.True(t, strings.HasPrefix(monthlyKey, prefix), "月粒度历史对象必须被命中")

	dailyKey := TraceSessionObjectKey(123, "my-token", month, "sess-new")
	assert.False(t, strings.HasPrefix(dailyKey, prefix), "日目录对象不该被该前缀命中")
}
