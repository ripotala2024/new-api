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

// TestNextSendMaxSends 验证已发满 3 报后静默。
func TestNextSendMaxSends(t *testing.T) {
	st := AlertState{SentCount: 3, LastAt: 1000}
	ok, seq := NextSend(st, true, 9999)
	assert.False(t, ok)
	assert.Equal(t, 0, seq)
}

// TestNextSendGapThreshold 验证第 2 报门槛 5 分钟、第 3 报门槛 30 分钟。
func TestNextSendGapThreshold(t *testing.T) {
	cases := []struct {
		name    string
		sent    int
		lastAt  int64
		now     int64
		wantOK  bool
		wantSeq int
	}{
		{"第2报未到5分钟", 1, 1000, 1000 + 299, false, 0},
		{"第2报满5分钟", 1, 1000, 1000 + 300, true, 2},
		{"第3报未到30分钟", 2, 1000, 1000 + 1799, false, 0},
		{"第3报满30分钟", 2, 1000, 1000 + 1800, true, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := AlertState{SentCount: tc.sent, LastAt: tc.lastAt}
			ok, seq := NextSend(st, true, tc.now)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantSeq, seq)
		})
	}
}

// TestAlertGateAllowAndResolve 端到端验证：Allow 放行时更新状态，Resolve 删记录重置。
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

	// 未到 5 分钟：静默。
	nowSec = 1200
	ok, _ = g.Allow(ctx, 1)
	assert.False(t, ok)

	// 满 5 分钟：第 2 报放行。
	nowSec = 1300
	ok, seq = g.Allow(ctx, 1)
	assert.True(t, ok)
	assert.Equal(t, 2, seq)
	st, _, _ = s.GetAlertState(ctx, 1)
	assert.EqualValues(t, 2, st.SentCount)
	assert.EqualValues(t, 1300, st.LastAt)

	// 处置后 Resolve 删记录。
	g.Resolve(ctx, 1)
	_, found, err = s.GetAlertState(ctx, 1)
	require.NoError(t, err)
	assert.False(t, found, "记录应被删除")

	// 同事件再触发：从 1 重新开始。
	nowSec = 2000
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
