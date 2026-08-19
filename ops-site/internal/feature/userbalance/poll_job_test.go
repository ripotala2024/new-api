package userbalance

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testNow = int64(1_700_000_000)

// fakeUpstream 只实现 userbalance 用到的四个方法，其余 panic 以暴露误用。
type fakeUpstream struct {
	users    []upstream.UserRow
	tokens   []upstream.TokenRow
	currency upstream.CurrencyConfig // 零值 → DisplayScale 回落 USD + 默认基数
	userErr  error
	tokenErr error
}

func (f *fakeUpstream) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return f.currency, nil
}

func (f *fakeUpstream) UserList(_ context.Context, page, _ int) ([]upstream.UserRow, int64, error) {
	if f.userErr != nil {
		return nil, 0, f.userErr
	}
	if page > 1 {
		return nil, 0, nil
	}
	return f.users, int64(len(f.users)), nil
}

func (f *fakeUpstream) TokenList(_ context.Context, page, _ int) ([]upstream.TokenRow, int64, error) {
	if f.tokenErr != nil {
		return nil, 0, f.tokenErr
	}
	if page > 1 {
		return nil, 0, nil
	}
	return f.tokens, int64(len(f.tokens)), nil
}

func (f *fakeUpstream) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	panic("unexpected UserSearch")
}
func (f *fakeUpstream) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	panic("unexpected TokenSearch")
}
func (f *fakeUpstream) ChannelList(context.Context) ([]upstream.ChannelRow, error) {
	panic("unexpected ChannelList")
}
func (f *fakeUpstream) DisableChannel(context.Context, int) error { panic("unexpected") }
func (f *fakeUpstream) EnableChannel(context.Context, int) error  { panic("unexpected") }
func (f *fakeUpstream) DeleteLogs(context.Context, int64) (int64, error) {
	panic("unexpected")
}
func (f *fakeUpstream) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	panic("unexpected")
}
func (f *fakeUpstream) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	panic("unexpected")
}
func (f *fakeUpstream) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	panic("unexpected")
}
func (f *fakeUpstream) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	panic("unexpected")
}
func (f *fakeUpstream) SetSqlExecEnabled(context.Context, bool) error     { panic("unexpected") }
func (f *fakeUpstream) SetSqlExecWhitelist(context.Context, string) error { panic("unexpected") }
func (f *fakeUpstream) SQLExec(context.Context, string, map[string]any) (upstream.SQLResult, error) {
	panic("unexpected SQLExec：本功能必须全程走官方 REST")
}
func (f *fakeUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	panic("unexpected SQLQuery：本功能必须全程走官方 REST")
}
func (f *fakeUpstream) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
}

var _ upstream.Upstream = (*fakeUpstream)(nil)

// recordNotify 记录所有发出的 markdown，供断言告警条数与内容。
type recordNotify struct {
	sent []string
	err  error
}

func (r *recordNotify) Send(_ context.Context, md string) error {
	r.sent = append(r.sent, md)
	return r.err
}

// jobFixture 装配一个可控的 PollJob：单站 cn，指定用户/令牌数据。
// clock 可变，供收敛节奏测试推进时间（gate 与 job 共用同一时钟）。
type jobFixture struct {
	job    *PollJob
	store  *Store
	notify *recordNotify
	clock  *int64
}

func newJobFixture(t *testing.T, up *fakeUpstream) *jobFixture {
	t.Helper()
	store := newTestStore(t)
	n := &recordNotify{}
	reg := station.New([]station.Station{{ID: "cn", Name: "中国站"}}, "cn")
	c := newCollector(func(string) upstream.Upstream { return up })
	clock := testNow
	nowFn := func() int64 { return clock }
	gate := newAlertGate(store, nil)
	gate.now = nowFn
	return &jobFixture{
		store:  store,
		notify: n,
		clock:  &clock,
		job: &PollJob{store: store, stations: reg, collect: c, notify: n,
			gate: gate, now: nowFn},
	}
}

// advance 推进 fixture 时钟（秒），用于跨越收敛间隔门槛。
func (f *jobFixture) advance(sec int64) { *f.clock += sec }

// 测试统一用这两个 quota 常量表达「够用」和「不够」，阈值取 thresholdQuota。
// 不再有换算：额度、阈值、告警文案全程同一单位。
const (
	thresholdQuota = int64(5_000_000)
	richQuota      = int64(9_000_000) // > 阈值
	poorQuota      = int64(1_000_000) // < 阈值
)

// TestPollAlertsUserBelowThreshold 名单内用户余额低于站点阈值 → 发一条用户告警。
func TestPollAlertsUserBelowThreshold(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		users: []upstream.UserRow{{ID: 1, Username: "alice", Quota: poorQuota, Status: 1}},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1,
		ObjectName: "alice", Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))

	require.Len(t, f.notify.sent, 1)
	assert.Contains(t, f.notify.sent[0], "用户额度不足")
	assert.Contains(t, f.notify.sent[0], "alice")
	assert.Contains(t, f.notify.sent[0], "中国站", "告警应带站点名，多站部署下必需")

	assert.Contains(t, f.notify.sent[0], "第 1/3 次提醒", "首报应带收敛尾注")

	st, found, err := f.store.GetAlertState(ctx, stateKey{"cn", KindUser, 1}, AlertTypeBalance)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 1, st.SentCount)
	assert.Equal(t, stateBelow, st.Detail)

	checks, err := f.store.ListChecks(ctx, "cn")
	require.NoError(t, err)
	assert.Equal(t, stateBelow, checks[stateKey{"cn", KindUser, 1}].State)
}

// TestPollConvergesToThreeReports 持续 below 时按 1 → +5min → +30min → 静默收敛。
// 这是本功能与 datasource 对齐后的核心节奏契约：既不刷屏，也不会只报一次就永久沉默。
func TestPollConvergesToThreeReports(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		users: []upstream.UserRow{{ID: 1, Username: "alice", Quota: poorQuota, Status: 1}},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	// 第 1 报：立即。
	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 1)

	// 5 分钟内连续轮询不再发（job 每 5min 一轮，这里模拟同轮期内多次触发）。
	f.advance(299)
	require.NoError(t, f.job.runOnce(ctx))
	assert.Len(t, f.notify.sent, 1, "未到 5 分钟门槛不应发第 2 报")

	// 第 2 报：距上次 ≥5min。
	f.advance(1)
	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 2)
	assert.Contains(t, f.notify.sent[1], "第 2/3 次提醒")

	// 第 3 报门槛是 30min，中途不发。
	f.advance(1799)
	require.NoError(t, f.job.runOnce(ctx))
	assert.Len(t, f.notify.sent, 2, "未到 30 分钟门槛不应发第 3 报")

	f.advance(1)
	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 3)
	assert.Contains(t, f.notify.sent[2], "第 3/3 次提醒")

	// 之后永久静默，直到条件消失或人工确认。
	f.advance(100000)
	require.NoError(t, f.job.runOnce(ctx))
	require.NoError(t, f.job.runOnce(ctx))
	assert.Len(t, f.notify.sent, 3, "发满三报后应静默")
}

// TestPollAckSilencesFurtherReports 人工确认后即刻静默，不再等三报发完。
func TestPollAckSilencesFurtherReports(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		users: []upstream.UserRow{{ID: 1, Username: "alice", Quota: poorQuota, Status: 1}},
	})
	ctx := context.Background()
	key := stateKey{"cn", KindUser, 1}
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 1)

	require.NoError(t, f.store.AckAlertStates(ctx, key))
	f.advance(alertSecondGapSec + 1)
	require.NoError(t, f.job.runOnce(ctx))
	assert.Len(t, f.notify.sent, 1, "已人工确认应不再提醒")
}

// TestPollReAlertsAfterRecovery below→ok→below 是两次独立事件，第二次必须再告警。
func TestPollReAlertsAfterRecovery(t *testing.T) {
	up := &fakeUpstream{users: []upstream.UserRow{{ID: 1, Username: "alice", Quota: poorQuota, Status: 1}}}
	f := newJobFixture(t, up)
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	key := stateKey{"cn", KindUser, 1}

	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 1)

	up.users[0].Quota = richQuota // 充值恢复
	require.NoError(t, f.job.runOnce(ctx))
	_, found, err := f.store.GetAlertState(ctx, key, AlertTypeBalance)
	require.NoError(t, err)
	assert.False(t, found, "条件消失应删记录重置收敛，否则再次跌破会被旧计数压住")

	up.users[0].Quota = poorQuota // 再次跌破
	require.NoError(t, f.job.runOnce(ctx))

	require.Len(t, f.notify.sent, 2, "恢复后再跌破应重新告警")
	assert.Contains(t, f.notify.sent[1], "第 1/3 次提醒", "重置后应从第 1 报重新计数")
}

// TestPollObjectThresholdOverridesStation 对象覆盖阈值优先于站点默认。
func TestPollObjectThresholdOverridesStation(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		users: []upstream.UserRow{{ID: 1, Username: "alice", Quota: richQuota, Status: 1}},
	})
	ctx := context.Background()
	// richQuota(9M) > thresholdQuota(5M) → 站点档不触发；对象覆盖 15M > richQuota → 应告警。
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1,
		Threshold: 15_000_000, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 1)
	// 零值 currency → USD 口径、默认基数 500000：9M→$18.00，15M→$30.00。
	assert.Contains(t, f.notify.sent[0], "$18.00", "应含余额显示金额")
	assert.Contains(t, f.notify.sent[0], "$30.00", "应含覆盖阈值显示金额")
}

// TestPollSkipsUnlimitedTokenBalance 无限额度令牌没有余额不足语义，不得告警。
func TestPollSkipsUnlimitedTokenBalance(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		tokens: []upstream.TokenRow{{ID: 9, Name: "tk", Username: "alice",
			RemainQuota: 0, UnlimitedQuota: true, ExpiredTime: neverExpire, Status: 1}},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", TokenThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindToken, ObjectID: 9, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	assert.Empty(t, f.notify.sent, "无限额度令牌余额为 0 也不该告警")
}

// TestPollAlertsTokenExpiringSoon 令牌进入临期窗口 → 发临期告警，且带剩余天数。
func TestPollAlertsTokenExpiringSoon(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		tokens: []upstream.TokenRow{{ID: 9, Name: "tk-prod", Username: "alice",
			RemainQuota: richQuota, ExpiredTime: testNow + 3*86400, Status: 1}},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", ExpiryDays: 7}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindToken, ObjectID: 9, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 1)
	assert.Contains(t, f.notify.sent[0], "即将过期")
	assert.Contains(t, f.notify.sent[0], "tk-prod")
	assert.Contains(t, f.notify.sent[0], "3 天")
}

// TestPollAlertsTokenAlreadyExpired 已过期走「已过期」文案，而非临期文案。
func TestPollAlertsTokenAlreadyExpired(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		tokens: []upstream.TokenRow{{ID: 9, Name: "tk", Username: "alice",
			RemainQuota: richQuota, ExpiredTime: testNow - 86400, Status: 3}},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", ExpiryDays: 7}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindToken, ObjectID: 9, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 1)
	assert.Contains(t, f.notify.sent[0], "已过期")
}

// TestPollNeverExpireTokenNoExpiryAlert 永不过期令牌不该被判临期。
func TestPollNeverExpireTokenNoExpiryAlert(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		tokens: []upstream.TokenRow{{ID: 9, Name: "tk", Username: "alice",
			RemainQuota: richQuota, ExpiredTime: neverExpire, Status: 1}},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", ExpiryDays: 30}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindToken, ObjectID: 9, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	assert.Empty(t, f.notify.sent)
}

// TestPollUserNeverGetsExpiryAlert 用户没有过期概念，即便配了临期天数也不发。
func TestPollUserNeverGetsExpiryAlert(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		users: []upstream.UserRow{{ID: 1, Username: "alice", Quota: richQuota, Status: 1}},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", ExpiryDays: 7}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	assert.Empty(t, f.notify.sent)

	_, found, err := f.store.GetAlertState(ctx, stateKey{"cn", KindUser, 1}, AlertTypeExpiry)
	require.NoError(t, err)
	assert.False(t, found, "用户不应产生过期类收敛记录")
}

// TestPollIgnoresUnwatchedAndDisabled 名单外对象、已停用条目都不参与告警。
// 这是「全量看板 + 名单告警」的核心约束：看板可以显示全站，钉钉只发名单内的。
func TestPollIgnoresUnwatchedAndDisabled(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		users: []upstream.UserRow{
			{ID: 1, Username: "watched", Quota: 0, Status: 1},
			{ID: 2, Username: "unwatched", Quota: 0, Status: 1},
			{ID: 3, Username: "disabled-watch", Quota: 0, Status: 1},
		},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1,
		ObjectName: "watched", Enabled: true})
	require.NoError(t, err)
	id3, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 3,
		ObjectName: "disabled-watch", Enabled: true})
	require.NoError(t, err)
	require.NoError(t, f.store.UpdateWatch(ctx, id3, 0, 0, false))

	require.NoError(t, f.job.runOnce(ctx))

	require.Len(t, f.notify.sent, 1, "只有启用的名单条目才告警")
	assert.Contains(t, f.notify.sent[0], "watched")
	assert.NotContains(t, f.notify.sent[0], "unwatched")
}

// TestPollNoThresholdNoAlert 站点与对象都没配阈值时，余额再低也不告警。
func TestPollNoThresholdNoAlert(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		users: []upstream.UserRow{{ID: 1, Username: "alice", Quota: 0, Status: 1}},
	})
	ctx := context.Background()
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	assert.Empty(t, f.notify.sent, "未配阈值等于关闭告警")
}

// TestPollStationFailureIsolated 一个站点采集失败不得中断整轮，其余站点照常告警。
func TestPollStationFailureIsolated(t *testing.T) {
	store := newTestStore(t)
	n := &recordNotify{}
	reg := station.New([]station.Station{
		{ID: "bad", Name: "坏站"},
		{ID: "cn", Name: "中国站"},
	}, "cn")
	ups := map[string]upstream.Upstream{
		"bad": &fakeUpstream{userErr: fmt.Errorf("boom")},
		"cn": &fakeUpstream{
			users: []upstream.UserRow{{ID: 1, Username: "alice", Quota: 0, Status: 1}}},
	}
	gate := newAlertGate(store, nil)
	gate.now = func() int64 { return testNow }
	job := &PollJob{store: store, stations: reg,
		collect: newCollector(func(id string) upstream.Upstream { return ups[id] }),
		notify:  n, gate: gate, now: func() int64 { return testNow }}

	ctx := context.Background()
	for _, id := range []string{"bad", "cn"} {
		require.NoError(t, store.UpsertStationConfig(ctx, StationConfig{StationID: id, UserThreshold: thresholdQuota}))
		_, err := store.UpsertWatch(ctx, Watch{StationID: id, Kind: KindUser, ObjectID: 1, Enabled: true})
		require.NoError(t, err)
	}

	require.NoError(t, job.runOnce(ctx), "单站失败不应让整轮返回错误")
	require.Len(t, n.sent, 1, "健康站点仍应告警")
	assert.Contains(t, n.sent[0], "中国站")
}

// TestPollSkipsStationsWithoutWatches 没有名单的站点完全不采集，
// 避免对未启用监控的站点做无谓的全量拉取。
func TestPollSkipsStationsWithoutWatches(t *testing.T) {
	store := newTestStore(t)
	var called []string
	reg := station.New([]station.Station{{ID: "cn", Name: "中国站"}, {ID: "us", Name: "美国站"}}, "cn")
	job := &PollJob{store: store, stations: reg, notify: &recordNotify{},
		gate: newAlertGate(store, nil),
		now:  func() int64 { return testNow },
		collect: newCollector(func(id string) upstream.Upstream {
			called = append(called, id)
			return &fakeUpstream{}
		})}

	ctx := context.Background()
	_, err := store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, job.runOnce(ctx))
	assert.Equal(t, []string{"cn"}, called, "只应采集有名单的站点")
}

// TestPollEmptyWatchlistDoesNothing 名单全空时一轮什么都不做，且不报错。
func TestPollEmptyWatchlistDoesNothing(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{})
	require.NoError(t, f.job.runOnce(context.Background()))
	assert.Empty(t, f.notify.sent)
}

// TestPollNotifyFailureDoesNotBreakRound 钉钉发送失败只记日志，状态仍要写回，
// 且不影响同轮其余对象的处理。
func TestPollNotifyFailureDoesNotBreakRound(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		users: []upstream.UserRow{
			{ID: 1, Username: "a", Quota: 0, Status: 1},
			{ID: 2, Username: "b", Quota: 0, Status: 1},
		},
	})
	f.notify.err = fmt.Errorf("webhook 502")
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	for _, id := range []int64{1, 2} {
		_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: id, Enabled: true})
		require.NoError(t, err)
	}

	require.NoError(t, f.job.runOnce(ctx))
	assert.Len(t, f.notify.sent, 2, "发送失败也应对每个对象尝试一次")

	states, err := f.store.ListAlertStates(ctx, "cn")
	require.NoError(t, err)
	assert.Len(t, states, 2, "状态必须写回，否则下轮会重复告警")
}

// TestPollMissingObjectSkipped 名单对象已在主站被删除时跳过，不 panic 也不写状态。
func TestPollMissingObjectSkipped(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{users: []upstream.UserRow{}})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 404, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	assert.Empty(t, f.notify.sent)
	states, err := f.store.ListAlertStates(ctx, "cn")
	require.NoError(t, err)
	assert.Empty(t, states, "不存在的对象不应写入判定状态")
}

// TestTokenBalanceAlertCarriesOwner 令牌告警必须带所属用户，否则运维无法定位找谁。
func TestTokenBalanceAlertCarriesOwner(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		tokens: []upstream.TokenRow{{ID: 9, Name: "tk-a", Username: "alice",
			RemainQuota: 0, ExpiredTime: neverExpire, Status: 1}},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", TokenThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindToken, ObjectID: 9, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 1)
	assert.Contains(t, f.notify.sent[0], "令牌额度不足")
	assert.Contains(t, f.notify.sent[0], "tk-a")
	assert.Contains(t, f.notify.sent[0], "alice")
}

// TestPollAlertUsesStationDisplayCurrency 锁定告警文案按站点显示口径渲染：
// 该站配 CNY、1 USD = 7 元、500000 quota = 1 USD，则 3,500,000 quota 显示为 ¥49.00
// （3_500_000/500000*7），与用户在业务站看到的金额一致——运管端不自创口径，照搬主站公式。
// 判定与落库仍用 quota 整数（精确、不受汇率漂移影响）。
func TestPollAlertUsesStationDisplayCurrency(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		currency: upstream.CurrencyConfig{QuotaPerUnit: 500000, QuotaDisplayType: "CNY", USDExchangeRate: 7},
		users:    []upstream.UserRow{{ID: 1, Username: "alice", Quota: 3_500_000, Status: 1}},
	})
	ctx := context.Background()
	// 阈值 thresholdQuota=5,000,000 → 显示 ¥70.00；余额 3,500,000 → ¥49.00，低于阈值应告警。
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	require.Len(t, f.notify.sent, 1)
	assert.Contains(t, f.notify.sent[0], "¥49.00", "余额须按站点显示口径渲染，实际：%s", f.notify.sent[0])
	assert.Contains(t, f.notify.sent[0], "¥70.00", "阈值同样按显示口径")

	// 落库的余额仍是原始 quota，不受显示口径影响。
	checks, err := f.store.ListChecks(ctx, "cn")
	require.NoError(t, err)
	require.Len(t, checks, 1)
	assert.Equal(t, int64(3_500_000), checks[stateKey{"cn", KindUser, 1}].Balance)
}

// TestPollIntervalFromEnv 环境变量非法/缺省时必须回落默认值，不能得到 0 间隔把 CPU 打满。
func TestPollIntervalFromEnv(t *testing.T) {
	t.Setenv("OPS_USERBALANCE_POLL_SEC", "")
	assert.Equal(t, defaultPollInterval, pollIntervalFromEnv())
	t.Setenv("OPS_USERBALANCE_POLL_SEC", "60")
	assert.Equal(t, 60*time.Second, pollIntervalFromEnv())
	t.Setenv("OPS_USERBALANCE_POLL_SEC", "0")
	assert.Equal(t, defaultPollInterval, pollIntervalFromEnv(), "0 必须回落，否则 ticker panic")
	t.Setenv("OPS_USERBALANCE_POLL_SEC", "-5")
	assert.Equal(t, defaultPollInterval, pollIntervalFromEnv())
	t.Setenv("OPS_USERBALANCE_POLL_SEC", "abc")
	assert.Equal(t, defaultPollInterval, pollIntervalFromEnv())
}

// TestPollSkipsDisabledToken 名单里的令牌被主站禁用后不再告警：
// 采集阶段已把它过滤掉，evaluate 走不到，job 只记一条 warn 不 panic、不误报。
func TestPollSkipsDisabledToken(t *testing.T) {
	f := newJobFixture(t, &fakeUpstream{
		tokens: []upstream.TokenRow{{ID: 9, Name: "tk-off", Username: "alice",
			Status: 2, RemainQuota: 0, ExpiredTime: neverExpire}},
	})
	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", TokenThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindToken, ObjectID: 9, Enabled: true})
	require.NoError(t, err)

	require.NoError(t, f.job.runOnce(ctx))
	assert.Empty(t, f.notify.sent, "禁用令牌余额为 0 也不应告警")
}
