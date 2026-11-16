package logsync

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSrc 是源站桩：按 created_at 存一批日志，LogList 按窗口过滤 + DESC 排序 + 分页，
// 与官方 GET /api/log/ 行为一致（含单页上限与 total 语义）。
type fakeSrc struct {
	noopUpstream
	logs     []upstream.LogRow
	err      error
	calls    int
	gotTypes []int
}

func (f *fakeSrc) LogList(_ context.Context, flt upstream.LogFilter, page, pageSize int) ([]upstream.LogRow, int64, error) {
	f.calls++
	f.gotTypes = append(f.gotTypes, flt.Type)
	if f.err != nil {
		return nil, 0, f.err
	}
	matched := make([]upstream.LogRow, 0, len(f.logs))
	for _, l := range f.logs {
		if flt.StartSec > 0 && l.CreatedAt < flt.StartSec {
			continue
		}
		if flt.EndSec > 0 && l.CreatedAt > flt.EndSec {
			continue
		}
		if flt.Type != 0 && l.Type != flt.Type {
			continue
		}
		matched = append(matched, l)
	}
	// 官方固定 created_at DESC, id DESC。
	sort.SliceStable(matched, func(i, k int) bool {
		if matched[i].CreatedAt != matched[k].CreatedAt {
			return matched[i].CreatedAt > matched[k].CreatedAt
		}
		return matched[i].ID > matched[k].ID
	})
	total := int64(len(matched))

	start := (page - 1) * pageSize
	if start >= len(matched) {
		return nil, total, nil
	}
	end := start + pageSize
	if end > len(matched) {
		end = len(matched)
	}
	return matched[start:end], total, nil
}

// fakeDst 是目标站桩：按幂等键收集，模拟主站 BatchInsertLogs。
// 键与主站一致：source_id 有值时用 (site, source_id)，否则回落 (site, request_id)。
type fakeDst struct {
	noopUpstream
	stored   map[string]upstream.LogRow
	err      error
	batches  [][]upstream.LogRow
	maxBatch int
}

func newFakeDst() *fakeDst {
	return &fakeDst{stored: map[string]upstream.LogRow{}}
}

func (f *fakeDst) LogBatchInsert(_ context.Context, rows []upstream.LogRow) (int, int, error) {
	if f.err != nil {
		return 0, 0, f.err
	}
	f.batches = append(f.batches, rows)
	if len(rows) > f.maxBatch {
		f.maxBatch = len(rows)
	}
	inserted, skipped := 0, 0
	for _, r := range rows {
		key := dstKey(r)
		if _, dup := f.stored[key]; dup {
			skipped++
			continue
		}
		f.stored[key] = r
		inserted++
	}
	return inserted, skipped, nil
}

// dstKey 复刻主站 BatchInsertLogs 的幂等键选择：
// source_id 有值走 (site, source_id)，否则回落 (site, request_id)。
// 注意此处读的是投递后的 LogRow.ID —— 桩收到的是 upstream 侧已处理过的行。
func dstKey(r upstream.LogRow) string {
	if r.ID > 0 && !r.IDIsDisplayOnly {
		return r.Site + "\x00id=" + strconv.FormatInt(r.ID, 10)
	}
	return r.Site + "\x00req=" + r.RequestID
}

// noopUpstream 提供 Upstream 其余方法的空实现，让桩只关注用到的两个方法。
type noopUpstream struct{}

func (noopUpstream) ChannelList(context.Context) ([]upstream.ChannelRow, error) { return nil, nil }
func (noopUpstream) DisableChannel(context.Context, int) error                  { return nil }
func (noopUpstream) EnableChannel(context.Context, int) error                   { return nil }
func (noopUpstream) DeleteLogs(context.Context, int64) (int64, error)           { return 0, nil }
func (noopUpstream) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}
func (noopUpstream) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (noopUpstream) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	return upstream.LogStatData{}, nil
}
func (noopUpstream) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
}
func (noopUpstream) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return upstream.CurrencyConfig{}, nil
}
func (noopUpstream) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (noopUpstream) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (noopUpstream) TokenGetByID(context.Context, int64) (upstream.TokenRow, error) {
	return upstream.TokenRow{}, nil
}
func (noopUpstream) TokenUpdateQuota(context.Context, upstream.TokenRow, int64) error {
	return nil
}
func (noopUpstream) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (noopUpstream) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (noopUpstream) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (noopUpstream) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (noopUpstream) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (noopUpstream) SQLExec(context.Context, string, map[string]any) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (noopUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}

const testNow int64 = 1700000000

// newTestJob 装配一个固定时钟的 job，两端站点均已注册。
func newTestJob(t *testing.T, src, dst upstream.Upstream) (*SyncJob, *Store) {
	t.Helper()
	store := newTestStore(t)
	reg := station.New([]station.Station{
		{ID: "biz1", Name: "业务站1", BaseURL: "http://biz1", SK: "sk1", UID: 1},
		{ID: "main1", Name: "主站1", BaseURL: "http://main1", SK: "sk2", UID: 1, IsMain: true},
	}, "biz1")
	j := NewSyncJob(store, func(id string) upstream.Upstream {
		switch id {
		case "biz1":
			return src
		case "main1":
			return dst
		}
		return nil
	}, reg, nil)
	j.now = func() int64 { return testNow }
	return j, store
}

func logRow(id int64, createdAt int64, reqID string) upstream.LogRow {
	return upstream.LogRow{
		ID: id, Type: 2, CreatedAt: createdAt, UserID: 7,
		Username: "alice", ModelName: "gpt-4o", Quota: 100,
		RequestID: reqID, Site: "zy-cn",
	}
}

func TestSyncRule_CopiesLogsToDestination(t *testing.T) {
	src := &fakeSrc{logs: []upstream.LogRow{
		logRow(1, testNow-100, "req-1"),
		logRow(2, testNow-90, "req-2"),
	}}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	stat, err := j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	assert.Equal(t, 2, stat.Fetched)
	assert.Equal(t, 2, stat.Inserted)
	assert.Equal(t, 0, stat.Skipped)
	assert.Len(t, dst.stored, 2)

	// 游标推进到窗口右界 now-ingestLagSec。
	got, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)
	assert.EqualValues(t, testNow-ingestLagSec, got.CursorSec)
	assert.EqualValues(t, 2, got.SyncedTotal)
	assert.Equal(t, StatusOK, got.LastStatus)
}

// 重叠窗口必然重复投递已同步的日志，靠目标站幂等跳过而非写重。
// 日志 created_at 需落在右界前 overlapSec 内，否则第二轮的左边界
// （cursor-overlapSec）已越过它们，本就不该再拉到。
func TestSyncRule_OverlapWindowIsIdempotent(t *testing.T) {
	src := &fakeSrc{logs: []upstream.LogRow{
		logRow(1, testNow-ingestLagSec-40, "req-1"),
		logRow(2, testNow-ingestLagSec-30, "req-2"),
	}}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	_, err = j.SyncRule(context.Background(), rule)
	require.NoError(t, err)

	// 第二轮：游标已推进，但左边界回退 overlapSec，同样两条会被重新拉到。
	rule, err = store.GetRule(context.Background(), id)
	require.NoError(t, err)
	stat, err := j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	assert.Equal(t, 2, stat.Fetched, "重叠窗口应重新拉到这两条")
	assert.Equal(t, 0, stat.Inserted)
	assert.Equal(t, 2, stat.Skipped)
	assert.Len(t, dst.stored, 2, "幂等去重后目标站仍只有两条")
}

// 左边界须比游标早 overlapSec：迟到日志（上游落库延迟导致 created_at 早于游标）
// 必须能在下一轮被补回，否则永久丢失。
func TestSyncRule_OverlapWindowPicksUpLateArrivals(t *testing.T) {
	src := &fakeSrc{}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	// 游标已推到 now-ingestLagSec，模拟上一轮已完成。
	require.NoError(t, store.AdvanceCursor(context.Background(), id, testNow-ingestLagSec, 0))

	// 此刻才出现一条 created_at 落在游标之前 30 秒的迟到日志。
	src.logs = []upstream.LogRow{logRow(9, testNow-ingestLagSec-30, "req-late")}

	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)
	stat, err := j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	assert.Equal(t, 1, stat.Inserted, "重叠窗口应补回迟到日志")
}

// 窗口内条数超过可翻页容量时必须二分收缩。
// 若不收缩，官方 DESC 排序 + 页数上限会丢掉最老的那批，而游标仍推进到右界，
// 导致被丢区间永久不再拉取——静默丢数据。
func TestSyncRule_SplitsOversizedWindowWithoutDataLoss(t *testing.T) {
	// 造 windowSafeTotal+500 条，跨度 600 秒，单窗口必然超限。
	count := windowSafeTotal + 500
	logs := make([]upstream.LogRow, 0, count)
	for i := 0; i < count; i++ {
		ts := testNow - 700 + int64(i%600)
		logs = append(logs, logRow(int64(i+1), ts, fmt.Sprintf("req-%d", i)))
	}
	src := &fakeSrc{logs: logs}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	// 游标置早，让窗口覆盖全部 600 秒。
	require.NoError(t, store.ResetCursor(context.Background(), id, testNow-700))
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	stat, err := j.SyncRule(context.Background(), rule)
	require.NoError(t, err)

	// 关键断言：窗口内每一条都必须落到目标站，一条不丢。
	assert.Len(t, dst.stored, count, "二分收缩后不得丢任何日志")
	assert.Equal(t, count, stat.Inserted)
	for i := 0; i < count; i++ {
		// logRow 的首参即源站主键，故键走 (site, source_id) 主路径。
		key := "zy-cn\x00id=" + strconv.Itoa(i+1)
		assert.Contains(t, dst.stored, key)
	}
}

// 空窗期也要推进游标：否则每轮重扫同一段空区间，
// 且 maxCatchUpSec 会把左边界永久钉在 to-maxCatchUpSec 无法前进。
func TestSyncRule_AdvancesCursorOnEmptyWindow(t *testing.T) {
	src := &fakeSrc{}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	stat, err := j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	assert.Zero(t, stat.Inserted)

	got, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)
	assert.EqualValues(t, testNow-ingestLagSec, got.CursorSec, "空窗也须推进游标")
}

// 停机较久后单轮回溯跨度受 maxCatchUpSec 限制，避免一轮把上游打满。
func TestSyncRule_ClampsCatchUpWindow(t *testing.T) {
	src := &fakeSrc{}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	// 游标停在 10 天前。
	require.NoError(t, store.ResetCursor(context.Background(), id, testNow-864000))
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	stat, err := j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	assert.EqualValues(t, testNow-ingestLagSec-maxCatchUpSec, stat.FromSec)
	assert.EqualValues(t, testNow-ingestLagSec, stat.ToSec)
}

// 时钟回拨或上游存在未来时间戳时游标可能越过右界，此轮应安全空转。
func TestSyncRule_CursorBeyondRightEdgeIsNoop(t *testing.T) {
	src := &fakeSrc{logs: []upstream.LogRow{logRow(1, testNow, "req-1")}}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, store.ResetCursor(context.Background(), id, testNow+7200))
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	stat, err := j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	assert.Zero(t, stat.Fetched)
	assert.Zero(t, src.calls, "越界时不应发起任何上游请求")
}

// site 为空（源站未配 SITE_NAME）时用源站 id 兜底：
// 主站会拒绝 site 为空的条目，不兜底则整批写入失败。
func TestSyncRule_FallsBackToStationIDWhenSiteEmpty(t *testing.T) {
	row := logRow(1, testNow-100, "req-1")
	row.Site = ""
	src := &fakeSrc{logs: []upstream.LogRow{row}}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	_, err = j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	require.Contains(t, dst.stored, "biz1\x00id=1", "site 应回落为源站 id")
}

// request_id 缺失的条目无法参与幂等，跳过而非投递（主站也会拒绝）。
func TestSyncRule_SkipsRowsWithoutAnyIdentity(t *testing.T) {
	// 源站 ID 不可信（展示序号）且无 request_id → 无法去重，跳过
	noIdentity := logRow(1, testNow-100, "")
	noIdentity.IDIsDisplayOnly = true
	// 有 source_id、无 request_id → 可按 (site, source_id) 去重，应写入
	sourcedOnly := logRow(2, testNow-99, "")
	src := &fakeSrc{logs: []upstream.LogRow{noIdentity, sourcedOnly}}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	stat, err := j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	assert.Equal(t, 1, stat.Inserted, "有 source_id 即可投递，request_id 非必需")
	assert.Equal(t, 1, stat.Skipped)
	assert.Len(t, dst.stored, 1)
}

// 重试链：一次请求打三个渠道失败，源站落 4 行共用同一 request_id，
// 必须全部同步到目标站。这是幂等键改为 (site, source_id) 的核心动因。
func TestSyncRule_PreservesRetryChain(t *testing.T) {
	const sharedReqID = "req-503-chain"
	rows := make([]upstream.LogRow, 0, 4)
	for i := 0; i < 4; i++ {
		r := logRow(int64(7001+i), testNow-100, sharedReqID)
		r.Type = 5
		r.ChannelID = int64(101 + i)
		r.UpstreamRequestID = fmt.Sprintf("up-%d", 7001+i)
		rows = append(rows, r)
	}
	src := &fakeSrc{logs: rows}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(func(r *Rule) { r.LogType = 0 }))
	require.NoError(t, err)
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	stat, err := j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	assert.Equal(t, 4, stat.Inserted, "共用 request_id 的四行须全部同步")
	assert.Len(t, dst.stored, 4)
	for i := 0; i < 4; i++ {
		assert.Contains(t, dst.stored, "zy-cn\x00id="+strconv.Itoa(7001+i))
	}
}

// 源站日志库为 ClickHouse 时 ID 是按页重排的展示序号，不得作为 source_id 投递，
// 否则跨页序号碰撞会让目标站误吞不相关的日志。此时回落 request_id 去重。
func TestSyncRule_DoesNotSendDisplayOnlyIDAsSourceID(t *testing.T) {
	r1 := logRow(1, testNow-100, "req-ch-1")
	r1.IDIsDisplayOnly = true
	r2 := logRow(2, testNow-99, "req-ch-2")
	r2.IDIsDisplayOnly = true
	src := &fakeSrc{logs: []upstream.LogRow{r1, r2}}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	_, err = j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	// 键应走 request_id 回落分支，而非 id=
	assert.Contains(t, dst.stored, "zy-cn\x00req=req-ch-1")
	assert.Contains(t, dst.stored, "zy-cn\x00req=req-ch-2")
	assert.NotContains(t, dst.stored, "zy-cn\x00id=1")
}

// 规则的 log_type 必须透传到源站查询，否则会把全部类型的日志都搬走。
func TestSyncRule_PassesLogTypeFilter(t *testing.T) {
	src := &fakeSrc{logs: []upstream.LogRow{logRow(1, testNow-100, "req-1")}}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(func(r *Rule) { r.LogType = 5 }))
	require.NoError(t, err)
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	_, err = j.SyncRule(context.Background(), rule)
	require.NoError(t, err)
	require.NotEmpty(t, src.gotTypes)
	assert.Equal(t, 5, src.gotTypes[0])
}

// 拉取失败不得推进游标：否则失败区间的日志被永久跳过。
func TestSyncRule_FetchErrorKeepsCursor(t *testing.T) {
	src := &fakeSrc{err: errors.New("上游 502")}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, store.AdvanceCursor(context.Background(), id, testNow-500, 0))
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	_, err = j.SyncRule(context.Background(), rule)
	require.Error(t, err)

	got, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)
	assert.EqualValues(t, testNow-500, got.CursorSec, "拉取失败不应推进游标")
}

// 写入失败同样不得推进游标。
func TestSyncRule_PushErrorKeepsCursor(t *testing.T) {
	src := &fakeSrc{logs: []upstream.LogRow{logRow(1, testNow-100, "req-1")}}
	dst := newFakeDst()
	dst.err = errors.New("目标站 401")
	j, store := newTestJob(t, src, dst)

	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, store.AdvanceCursor(context.Background(), id, testNow-500, 0))
	rule, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)

	_, err = j.SyncRule(context.Background(), rule)
	require.Error(t, err)

	got, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)
	assert.EqualValues(t, testNow-500, got.CursorSec)
}

// 站点被删后规则应报错而非 panic 或静默空转。
func TestSyncRule_MissingStationErrors(t *testing.T) {
	src := &fakeSrc{}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	_, err := j.SyncRule(context.Background(), Rule{
		ID: 1, SrcStation: "ghost", DstStation: "main1",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "源站")

	_, err = j.SyncRule(context.Background(), Rule{
		ID: 1, SrcStation: "biz1", DstStation: "ghost",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "目标站")

	_ = store
}

// 单条规则失败不得中断其余规则，且失败原因要落到 last_error 供 UI 显示。
func TestRunOnce_IsolatesRuleFailure(t *testing.T) {
	okSrc := &fakeSrc{logs: []upstream.LogRow{logRow(1, testNow-100, "req-ok")}}
	dst := newFakeDst()
	store := newTestStore(t)
	reg := station.New([]station.Station{
		{ID: "biz1", Name: "业务站1"},
		{ID: "biz2", Name: "业务站2"},
		{ID: "main1", Name: "主站1", IsMain: true},
	}, "biz1")

	badSrc := &fakeSrc{err: errors.New("上游不可达")}
	j := NewSyncJob(store, func(id string) upstream.Upstream {
		switch id {
		case "biz1":
			return okSrc
		case "biz2":
			return badSrc
		case "main1":
			return dst
		}
		return nil
	}, reg, nil)
	j.now = func() int64 { return testNow }

	badID, err := store.CreateRule(context.Background(), ruleOf(func(r *Rule) {
		r.SrcStation = "biz2"
	}))
	require.NoError(t, err)
	okID, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)

	require.NoError(t, j.runOnce(context.Background()))

	bad, err := store.GetRule(context.Background(), badID)
	require.NoError(t, err)
	assert.Equal(t, StatusFailed, bad.LastStatus)
	assert.NotEmpty(t, bad.LastError)

	good, err := store.GetRule(context.Background(), okID)
	require.NoError(t, err)
	assert.Equal(t, StatusOK, good.LastStatus, "同伴失败不应影响本规则")
	assert.Len(t, dst.stored, 1)
}

// 停用的规则不应被轮询触达。
func TestRunOnce_SkipsDisabledRules(t *testing.T) {
	src := &fakeSrc{logs: []upstream.LogRow{logRow(1, testNow-100, "req-1")}}
	dst := newFakeDst()
	j, store := newTestJob(t, src, dst)

	_, err := store.CreateRule(context.Background(), ruleOf(func(r *Rule) { r.Enabled = false }))
	require.NoError(t, err)

	require.NoError(t, j.runOnce(context.Background()))
	assert.Zero(t, src.calls)
	assert.Empty(t, dst.stored)
}

// 单页 100 条超过 LogBatchMaxSize 不会发生，但分批逻辑仍须保证
// 每批不超过主站上限，否则主站整批拒绝。
func TestPushRows_RespectsBatchSizeLimit(t *testing.T) {
	rows := make([]upstream.LogRow, upstream.LogBatchMaxSize+250)
	for i := range rows {
		rows[i] = logRow(int64(i+1), testNow-100, fmt.Sprintf("req-%d", i))
	}
	dst := newFakeDst()
	j, _ := newTestJob(t, &fakeSrc{}, dst)

	inserted, skipped, err := j.pushRows(context.Background(),
		ruleOf(nil), dst, rows)
	require.NoError(t, err)
	assert.Equal(t, len(rows), inserted)
	assert.Zero(t, skipped)
	assert.LessOrEqual(t, dst.maxBatch, upstream.LogBatchMaxSize,
		"单批不得超过主站上限")
}
