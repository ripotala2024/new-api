package userbalance

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestStore 建一个临时库并跑迁移，返回 store。
func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "ub.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	return NewStore(db)
}

// TestApplyMigrationsIdempotent 迁移必须可重复执行：外壳每次启动都会跑一遍。
func TestApplyMigrationsIdempotent(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "ub.db"))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, ApplyMigrations(db))
	require.NoError(t, ApplyMigrations(db), "第二次执行不得报错")
}

// TestStationConfigMissingReturnsZero 无记录时返回零值而非报错：
// 站点尚未配阈值是合法状态，应表现为「不告警」，不能让整轮 job 挂掉。
func TestStationConfigMissingReturnsZero(t *testing.T) {
	s := newTestStore(t)
	cfg, err := s.GetStationConfig(context.Background(), "cn")
	require.NoError(t, err)
	assert.Equal(t, "cn", cfg.StationID)
	assert.Zero(t, cfg.UserThreshold)
	assert.Zero(t, cfg.TokenThreshold)
	assert.Zero(t, cfg.ExpiryDays)
}

func TestUpsertStationConfigOverwrites(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertStationConfig(ctx, StationConfig{
		StationID: "cn", UserThreshold: 5_000_000, TokenThreshold: 1_000_000, ExpiryDays: 7}))
	require.NoError(t, s.UpsertStationConfig(ctx, StationConfig{
		StationID: "cn", UserThreshold: 9_000_000, TokenThreshold: 2_500_000, ExpiryDays: 14}))

	cfg, err := s.GetStationConfig(ctx, "cn")
	require.NoError(t, err)
	assert.Equal(t, int64(9_000_000), cfg.UserThreshold)
	assert.Equal(t, int64(2_500_000), cfg.TokenThreshold)
	assert.Equal(t, 14, cfg.ExpiryDays)
	assert.NotZero(t, cfg.UpdatedAt, "写入应带时间戳")
}

func TestUpsertStationConfigRejectsEmptyID(t *testing.T) {
	s := newTestStore(t)
	err := s.UpsertStationConfig(context.Background(), StationConfig{UserThreshold: 1_000_000})
	require.Error(t, err)
}

// TestUpsertWatchIsUpsertNotDuplicate 同一对象重复加入只应有一条，且覆盖值被更新。
// 若退化成 INSERT 会让 job 对同一对象重复告警。
func TestUpsertWatchIsUpsertNotDuplicate(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	w := Watch{StationID: "cn", Kind: KindToken, ObjectID: 42,
		ObjectName: "tk-a", Owner: "alice", Threshold: 1_000_000, Enabled: true}
	id1, err := s.UpsertWatch(ctx, w)
	require.NoError(t, err)

	w.Threshold = int64(8_000_000)
	w.ObjectName = "tk-a-renamed"
	id2, err := s.UpsertWatch(ctx, w)
	require.NoError(t, err)
	assert.Equal(t, id1, id2, "同 station+kind+object_id 应复用同一行")

	got, err := s.ListWatches(ctx, "cn")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, int64(8_000_000), got[0].Threshold)
	assert.Equal(t, "tk-a-renamed", got[0].ObjectName, "名称快照应刷新")
	assert.True(t, got[0].Enabled)
}

func TestUpsertWatchRejectsBadKind(t *testing.T) {
	s := newTestStore(t)
	_, err := s.UpsertWatch(context.Background(), Watch{
		StationID: "cn", Kind: "channel", ObjectID: 1})
	require.Error(t, err)
	_, err = s.UpsertWatch(context.Background(), Watch{Kind: KindUser, ObjectID: 1})
	require.Error(t, err, "station_id 为空应拒绝")
}

// TestListWatchesScopedByStation 空 stationID 取全部（job 用），指定则只取该站（页面用）。
func TestListWatchesScopedByStation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, err := s.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)
	_, err = s.UpsertWatch(ctx, Watch{StationID: "us", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	all, err := s.ListWatches(ctx, "")
	require.NoError(t, err)
	assert.Len(t, all, 2, "同 object_id 不同站点互不冲突")

	cn, err := s.ListWatches(ctx, "cn")
	require.NoError(t, err)
	require.Len(t, cn, 1)
	assert.Equal(t, "cn", cn[0].StationID)
}

func TestUpdateWatchMissingReturnsError(t *testing.T) {
	s := newTestStore(t)
	err := s.UpdateWatch(context.Background(), 999, 1, 1, true)
	require.Error(t, err)
}

func TestUpdateWatchTogglesEnabled(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, err := s.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 7, Enabled: true})
	require.NoError(t, err)
	require.NoError(t, s.UpdateWatch(ctx, id, 6_250_000, 3, false))

	got, err := s.ListWatches(ctx, "cn")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, int64(6_250_000), got[0].Threshold)
	assert.Equal(t, 3, got[0].ExpiryDays)
	assert.False(t, got[0].Enabled)
}

// TestDeleteWatchAlsoClearsAlertState 移出名单必须连带清收敛状态与采集记录。
// 留着收敛状态会让重新加入时被旧 sent_count 压住首报，运维再也收不到通知且无报错。
func TestDeleteWatchAlsoClearsAlertState(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	key := stateKey{"cn", KindToken, 5}
	id, err := s.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindToken, ObjectID: 5, Enabled: true})
	require.NoError(t, err)
	require.NoError(t, s.UpsertAlertState(ctx, AlertState{
		StationID: "cn", Kind: KindToken, ObjectID: 5, AlertType: AlertTypeBalance,
		FirstAt: 100, LastAt: 100, SentCount: 3, Detail: stateBelow}))
	require.NoError(t, s.UpsertCheck(ctx, CheckResult{
		StationID: "cn", Kind: KindToken, ObjectID: 5, Balance: 250_000,
		State: stateBelow, CheckedAt: 100}))

	require.NoError(t, s.DeleteWatch(ctx, id))

	ws, err := s.ListWatches(ctx, "cn")
	require.NoError(t, err)
	assert.Empty(t, ws)
	states, err := s.ListAlertStates(ctx, "cn")
	require.NoError(t, err)
	assert.NotContains(t, states, alertKey{key, AlertTypeBalance}, "收敛状态须随名单一起删除")
	checks, err := s.ListChecks(ctx, "cn")
	require.NoError(t, err)
	assert.NotContains(t, checks, key, "采集记录须随名单一起删除")
}

func TestDeleteWatchMissingReturnsError(t *testing.T) {
	s := newTestStore(t)
	require.Error(t, s.DeleteWatch(context.Background(), 12345))
}

// TestAlertStateRoundTrip 收敛状态按 (对象, 告警类型) 四列主键 upsert；
// 同对象的两类告警互不覆盖（余额与过期是独立事件，各走各的三报）。
func TestAlertStateRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	key := stateKey{"cn", KindToken, 3}

	require.NoError(t, s.UpsertAlertState(ctx, AlertState{
		StationID: "cn", Kind: KindToken, ObjectID: 3, AlertType: AlertTypeBalance,
		FirstAt: 100, LastAt: 100, SentCount: 1, Detail: stateBelow}))
	require.NoError(t, s.UpsertAlertState(ctx, AlertState{
		StationID: "cn", Kind: KindToken, ObjectID: 3, AlertType: AlertTypeExpiry,
		FirstAt: 100, LastAt: 100, SentCount: 1, Detail: expirySoon}))

	states, err := s.ListAlertStates(ctx, "")
	require.NoError(t, err)
	assert.Len(t, states, 2, "两类告警应各占一行，不得互相覆盖")

	// 同键再写应覆盖而非新增。
	require.NoError(t, s.UpsertAlertState(ctx, AlertState{
		StationID: "cn", Kind: KindToken, ObjectID: 3, AlertType: AlertTypeBalance,
		FirstAt: 100, LastAt: 500, SentCount: 2, Detail: stateBelow}))
	st, found, err := s.GetAlertState(ctx, key, AlertTypeBalance)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 2, st.SentCount)
	assert.Equal(t, int64(500), st.LastAt)
	assert.Equal(t, int64(100), st.FirstAt, "首报时刻不应被覆盖为本次时间")
}

// TestGetAlertStateMissingReturnsNotFound 无记录返回 found=false 而非报错——
// 这是「可首报」的判据，报错会让 gate 走降级放行路径。
func TestGetAlertStateMissingReturnsNotFound(t *testing.T) {
	s := newTestStore(t)
	_, found, err := s.GetAlertState(context.Background(), stateKey{"cn", KindUser, 1}, AlertTypeBalance)
	require.NoError(t, err)
	assert.False(t, found)
}

// TestDeleteAlertStateResetsOnlyThatType 条件消失只重置对应告警类型，
// 不能把同对象另一类告警的收敛进度一起清掉。
func TestDeleteAlertStateResetsOnlyThatType(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	key := stateKey{"cn", KindToken, 7}
	for _, at := range []string{AlertTypeBalance, AlertTypeExpiry} {
		require.NoError(t, s.UpsertAlertState(ctx, AlertState{
			StationID: "cn", Kind: KindToken, ObjectID: 7, AlertType: at,
			FirstAt: 1, LastAt: 1, SentCount: 2}))
	}
	require.NoError(t, s.DeleteAlertState(ctx, key, AlertTypeBalance))

	_, found, err := s.GetAlertState(ctx, key, AlertTypeBalance)
	require.NoError(t, err)
	assert.False(t, found, "余额收敛应已重置")
	_, found, err = s.GetAlertState(ctx, key, AlertTypeExpiry)
	require.NoError(t, err)
	assert.True(t, found, "过期收敛不应被连带清除")
}

// TestAckAlertStatesSilencesAllTypes 人工静默作用于对象的全部活跃告警。
func TestAckAlertStatesSilencesAllTypes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	key := stateKey{"cn", KindToken, 9}
	for _, at := range []string{AlertTypeBalance, AlertTypeExpiry} {
		require.NoError(t, s.UpsertAlertState(ctx, AlertState{
			StationID: "cn", Kind: KindToken, ObjectID: 9, AlertType: at,
			FirstAt: 1, LastAt: 1, SentCount: 1}))
	}
	require.NoError(t, s.AckAlertStates(ctx, key))

	for _, at := range []string{AlertTypeBalance, AlertTypeExpiry} {
		st, found, err := s.GetAlertState(ctx, key, at)
		require.NoError(t, err)
		require.True(t, found)
		assert.True(t, st.Acked, "type=%s 应已静默", at)
	}
}

// TestUpsertCheckOverwrites 采集记录按对象键覆盖写，供页面显示最近检查时间。
func TestUpsertCheckOverwrites(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	key := stateKey{"cn", KindUser, 3}
	require.NoError(t, s.UpsertCheck(ctx, CheckResult{
		StationID: "cn", Kind: KindUser, ObjectID: 3, Balance: 1, State: stateBelow, CheckedAt: 100}))
	require.NoError(t, s.UpsertCheck(ctx, CheckResult{
		StationID: "cn", Kind: KindUser, ObjectID: 3, Balance: 50, State: stateOK, CheckedAt: 200}))

	checks, err := s.ListChecks(ctx, "")
	require.NoError(t, err)
	require.Contains(t, checks, key)
	assert.Equal(t, stateOK, checks[key].State)
	assert.Equal(t, int64(50), checks[key].Balance)
	assert.Equal(t, int64(200), checks[key].CheckedAt)
	assert.Len(t, checks, 1, "同键不应产生第二行")
}
