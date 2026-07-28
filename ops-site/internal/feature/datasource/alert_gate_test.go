package datasource

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// newIsolatedDSStore 构造隔离内存库（不带 cache=shared），避免收敛测试创建的
// enabled target / alert_state 行污染共享库上其它测试的 runOnce 遍历。
func newIsolatedDSStore(t *testing.T) *datasourcestore.Store {
	t.Helper()
	db, err := sql.Open("sqlite", "file::memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, datasourcestore.ApplyMigrations(db))
	s, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

// gateAt 构造注入假时钟的 gate；clock 指针值可改，模拟时间推进。
func gateAt(t *testing.T, clock *int64) *alertGate {
	t.Helper()
	g := newAlertGate(newIsolatedDSStore(t), nil)
	g.now = func() int64 { return *clock }
	return g
}

// TestAlertGateThrottle 验证收敛节奏：第 1 报立即、第 2 报距上次 ≥5 分钟、
// 第 3 报距上次 ≥30 分钟、3 次封顶永远静默。
func TestAlertGateThrottle(t *testing.T) {
	ctx := context.Background()
	now := int64(1000)
	g := gateAt(t, &now)

	// 第 1 报：立即放行
	ok, seq := g.Allow(ctx, 1, alertTypeBalance)
	assert.True(t, ok)
	assert.Equal(t, 1, seq)

	// 同一时刻再问：拦
	ok, _ = g.Allow(ctx, 1, alertTypeBalance)
	assert.False(t, ok)

	// +299s（<5m）：拦
	now = 1299
	ok, _ = g.Allow(ctx, 1, alertTypeBalance)
	assert.False(t, ok)

	// +300s：第 2 报放行
	now = 1300
	ok, seq = g.Allow(ctx, 1, alertTypeBalance)
	assert.True(t, ok)
	assert.Equal(t, 2, seq)

	// 第 2 报后 +1799s（<30m）：拦
	now = 1300 + 1799
	ok, _ = g.Allow(ctx, 1, alertTypeBalance)
	assert.False(t, ok)

	// +1800s：第 3 报放行
	now = 1300 + 1800
	ok, seq = g.Allow(ctx, 1, alertTypeBalance)
	assert.True(t, ok)
	assert.Equal(t, 3, seq)

	// 3 次封顶：此后永远拦
	now += 999999
	ok, _ = g.Allow(ctx, 1, alertTypeBalance)
	assert.False(t, ok)
}

// TestAlertGateResolveResets 验证 Resolve 删记录后重新首报（条件消失自动重置）。
func TestAlertGateResolveResets(t *testing.T) {
	ctx := context.Background()
	now := int64(1000)
	g := gateAt(t, &now)
	_, _ = g.Allow(ctx, 1, alertTypeQueryFailed)
	g.Resolve(ctx, 1, alertTypeQueryFailed)
	ok, seq := g.Allow(ctx, 1, alertTypeQueryFailed) // 重新首报
	assert.True(t, ok)
	assert.Equal(t, 1, seq)
}

// TestAlertGateAckSilences 验证 ack 提前静默，且按站点隔离。
func TestAlertGateAckSilences(t *testing.T) {
	ctx := context.Background()
	now := int64(1000)
	g := gateAt(t, &now)
	_, _ = g.Allow(ctx, 1, alertTypeCaptcha)
	require.NoError(t, g.Ack(ctx, 1))
	now += 99999 // 早已过门槛
	ok, _ := g.Allow(ctx, 1, alertTypeCaptcha)
	assert.False(t, ok, "ack 后静默")
	// 不同站点互不影响
	ok, seq := g.Allow(ctx, 2, alertTypeCaptcha)
	assert.True(t, ok)
	assert.Equal(t, 1, seq)
}
