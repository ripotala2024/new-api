package errmon

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNextSendFirstTime 验证首次未见过：无条件放行且返回序号 1。
func TestNextSendFirstTime(t *testing.T) {
	ok, seq := NextSend(AlertState{}, false, time.Now().Unix())
	assert.True(t, ok)
	assert.Equal(t, 1, seq)
}

// TestNextSendAcked 验证人工确认后静默（不再发送）。
func TestNextSendAcked(t *testing.T) {
	st := AlertState{SentCount: 1, LastAt: 1000, Acked: true}
	ok, seq := NextSend(st, true, 2000)
	assert.False(t, ok)
	assert.Equal(t, 0, seq)
}

// TestNextSendOnlyOnce 验证每个事件只告警一次：已有收敛记录时，
// 无论过去多久、已发几次，一律静默。恢复发送只能靠 Resolve 删记录。
func TestNextSendOnlyOnce(t *testing.T) {
	cases := []struct {
		name   string
		sent   int
		lastAt int64
		now    int64
	}{
		{"刚发过", 1, 1000, 1000},
		{"过了5分钟", 1, 1000, 1000 + 300},
		{"过了30分钟", 1, 1000, 1000 + 1800},
		{"过了很久", 1, 1000, 1000 + 999999},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := AlertState{SentCount: tc.sent, LastAt: tc.lastAt}
			ok, seq := NextSend(st, true, tc.now)
			assert.False(t, ok, "已发过就不该再发")
			assert.Equal(t, 0, seq)
		})
	}
}

// TestAlertGateAllowAndResolve 端到端验证：Allow 首报放行并写状态，
// 此后一律静默，Resolve 删记录后重新允许首报。
func TestAlertGateAllowAndResolve(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	var nowSec int64 = 1000
	g := newAlertGate(s, nil)
	g.now = func() int64 { return nowSec }

	// 首报：放行，写入 sent_count=1。
	ok, seq := g.Allow(ctx, 1)
	assert.True(t, ok)
	assert.Equal(t, 1, seq)
	st, found, err := s.GetAlertState(ctx, 1)
	require.NoError(t, err)
	require.True(t, found)
	assert.EqualValues(t, 1, st.SentCount)
	assert.EqualValues(t, 1000, st.LastAt)

	// 此后无论过去多久都静默。
	nowSec = 1300
	ok, _ = g.Allow(ctx, 1)
	assert.False(t, ok, "满 5 分钟也不该重发")
	nowSec = 999999
	ok, _ = g.Allow(ctx, 1)
	assert.False(t, ok, "过再久也不该重发")

	// 处置后 Resolve 删记录。
	g.Resolve(ctx, 1)
	_, found, err = s.GetAlertState(ctx, 1)
	require.NoError(t, err)
	assert.False(t, found, "记录应被删除")

	// 同事件再触发：视为新一轮首报。
	nowSec = 1000000
	ok, seq = g.Allow(ctx, 1)
	assert.True(t, ok)
	assert.Equal(t, 1, seq)
}

// TestAlertGateReadWriteFailure 验证 SQLite 读写失败时不中断流程：降级放行且 seq=0。
func TestAlertGateReadWriteFailure(t *testing.T) {
	s := newTestStore(t)
	_ = s.db.Close() // 关库模拟失败
	g := newAlertGate(s, nil)
	ok, seq := g.Allow(context.Background(), 1)
	assert.True(t, ok, "读写失败降级放行")
	assert.Equal(t, 0, seq, "seq=0 表示次序未知")
}
