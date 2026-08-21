package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupLogTestDB 与 buildFrtOther 复用 log_site_test.go / log_stat_time_test.go 中的定义。

// TestFrtWeekIndexName 锁定索引命名契约：必须剥掉连字符。
//
// PG 未加引号的标识符不允许 '-'，若保留连字符，CREATE INDEX 会直接语法报错；
// 且状态检查与创建若各自拼接，名称对不上会让已建索引永远判定为「未建」。
func TestFrtWeekIndexName(t *testing.T) {
	cases := []struct {
		weekStart string
		want      string
	}{
		{"2026-03-16", "idx_logs_frt_w20260316"},
		{"2026-01-01", "idx_logs_frt_w20260101"},
		{"2025-12-29", "idx_logs_frt_w20251229"},
	}

	for _, c := range cases {
		got := FrtWeekIndexName(c.weekStart)
		assert.Equal(t, c.want, got, "weekStart=%s", c.weekStart)
		assert.NotContains(t, got, "-", "索引名不得含连字符，否则 PG 语法报错")
	}
}

// TestFrtMigration_RejectsNonPostgres 验证非 PG 日志库在各入口被拒绝。
//
// 迁移全程依赖 PG 专属语法（date_trunc / FILTER / CONCURRENTLY / ::timestamp），
// 在 SQLite/MySQL 上执行会产出无意义的 SQL 错误，故必须在入口挡住。
func TestFrtMigration_RejectsNonPostgres(t *testing.T) {
	setupLogTestDB(t) // SQLite 内存库

	_, err := GetFrtMigrationWeeks()
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "周列表查询应拒绝非 PG")

	_, err = GetWeekRange(1)
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "周范围查询应拒绝非 PG")

	err = EnsureFrtMsColumn()
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "补 frt_ms 列应拒绝非 PG")

	err = EnsureStreamErrorColumn()
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "补 stream_error 列应拒绝非 PG")

	err = BackfillFrtMsForWeek("2026-03-16", "2026-03-22")
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "回填 frt_ms 应拒绝非 PG")

	err = BackfillStreamErrorForWeek("2026-03-16", "2026-03-22")
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "回填 stream_error 应拒绝非 PG")

	err = CreateFrtIndexForWeek("idx_logs_frt_w20260316", "2026-03-16", "2026-03-22")
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "建 frt 索引应拒绝非 PG")

	err = CreateStreamErrorIndex()
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "建流异常索引应拒绝非 PG")
}

// TestSumUsedQuota_FrtCountsOnlyMaterializedColumn 锁定首字统计的取值来源。
//
// 原实现用 COALESCE(frt_ms, Other.frt 提取) 兜住迁移期的混合态，代价是表达式引用
// other 列，查询无法走 (created_at, frt_ms) 上的 Index Only Scan，被迫回表读整行：
// 7 月全月单条聚合实测 3.0s，去掉兜底后 0.5s。回填完成后兜底已无保护对象，故移除。
//
// 契约：只有写入了 frt_ms 的行参与统计；frt_ms 为 NULL 的行整条排除，
// 既不回退 JSON，也不被当作 0 拉低均值。
func TestSumUsedQuota_FrtCountsOnlyMaterializedColumn(t *testing.T) {
	setupLogTestDB(t)

	materialized := 400.0
	logs := []*Log{
		// 有物化列：计入。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 10,
			Other: buildFrtOther(t, materialized), FrtMs: &materialized},
		// frt_ms 为 NULL（Other.frt 有值也不回退）：整条排除。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 20,
			Other: buildFrtOther(t, 1200)},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)

	// 仅第一条计入。若 NULL 行被当作 0，avg 会塌成 200。
	assert.InDelta(t, 400.0, stat.FrtAvg, 0.001, "NULL 行不得被当作 0 拉低均值")
	assert.Equal(t, 400, stat.FrtMin, "最小值只能来自有物化列的行")
	assert.Equal(t, 400, stat.FrtMax, "最大值不得来自未写物化列的行")
}

// TestSumUsedQuota_FrtExcludesSentinelValue 验证断流哨兵值不进统计。
//
// 上游在断流（客户端提前断开等）未测到首字时写 frt=-1000。它不是延迟观测值，
// 计入会把低分位拉成负数。写入侧 RecordConsumeLog 以 frt > 0 为条件，
// 故这类行的 frt_ms 恒为 NULL，本测试锁定该行为不被回退逻辑绕过。
func TestSumUsedQuota_FrtExcludesSentinelValue(t *testing.T) {
	setupLogTestDB(t)

	valid := 600.0
	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 10,
			Other: buildFrtOther(t, valid), FrtMs: &valid},
		// 断流：Other.frt 为哨兵值 -1000，写入侧不落 frt_ms。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 20,
			Other: buildFrtOther(t, -1000)},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)

	assert.InDelta(t, 600.0, stat.FrtAvg, 0.001, "哨兵值不得参与均值")
	assert.Equal(t, 600, stat.FrtMin, "最小值不得为负")
}

// TestSumUsedQuota_FrtPrefersBackfilledColumn 验证物化列优先于 JSON。
//
// 回填后物化列是权威值。这里让 frt_ms 与 Other.frt 故意不一致，
// 断言取的是物化列，确认 COALESCE 的取值顺序没写反。
func TestSumUsedQuota_FrtPrefersBackfilledColumn(t *testing.T) {
	setupLogTestDB(t)

	materialized := 250.0
	require.NoError(t, createLog(&Log{
		UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 10,
		Other: buildFrtOther(t, 9999), FrtMs: &materialized,
	}))

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)

	assert.InDelta(t, 250.0, stat.FrtAvg, 0.001, "应取物化列而非 Other.frt")
	assert.Equal(t, 250, stat.FrtMax, "物化列优先")
}

// TestSumUsedQuota_FrtIgnoresNonStreamAndEmptyOther 验证取值范围边界。
//
// 非流式请求没有首字概念，即便 frt_ms 意外有值也不应计入（统计带 is_stream 过滤）；
// 无首字可取的流式行不应被当成 0 拉低平均值。
func TestSumUsedQuota_FrtIgnoresNonStreamAndEmptyOther(t *testing.T) {
	setupLogTestDB(t)

	streamFrt := 600.0
	nonStreamFrt := 5000.0
	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 10,
			Other: buildFrtOther(t, streamFrt), FrtMs: &streamFrt},
		// 非流式：即便物化列有值也不计入，靠 is_stream 过滤挡住。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: false, UseTime: 20,
			Other: buildFrtOther(t, nonStreamFrt), FrtMs: &nonStreamFrt},
		// 流式但 Other 为空：无 frt 可取，frt_ms 为 NULL，不应被算作 0。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 30, Other: ""},
		// 流式但 Other 是空对象：同上。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 40, Other: "{}"},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)

	assert.InDelta(t, 600.0, stat.FrtAvg, 0.001, "仅流式且有 frt 的那条计入")
	assert.Equal(t, 600, stat.FrtMin, "空 Other 不得被当作 0")
	assert.Equal(t, 600, stat.FrtMax, "非流式不得计入")
}

// TestNewArchivedLog_FillsFrtMsFromOther 验证跨站归档补齐物化列。
//
// 归档日志由源站整条投递，other 里含 frt，但 frt_ms 是本站物化列，源站不带。
// 首字统计只认物化列，newArchivedLog 不填会让所有跨站流式日志被统计排除。
func TestNewArchivedLog_FillsFrtMsFromOther(t *testing.T) {
	cases := []struct {
		name  string
		other string
		want  *float64
	}{
		{"正常首字", `{"frt":850}`, ptrFloat(850)},
		{"断流哨兵值不落库", `{"frt":-1000}`, nil},
		{"零值不落库", `{"frt":0}`, nil},
		{"无 frt 键", `{"model_ratio":2.5}`, nil},
		{"空对象", `{}`, nil},
		{"空字符串", ``, nil},
		{"畸形 JSON 不 panic", `{"frt":`, nil},
		{"frt 非数值", `{"frt":"fast"}`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := newArchivedLog(dto.LogBatchItem{Other: c.other}).FrtMs
			if c.want == nil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.InDelta(t, *c.want, *got, 0.001)
		})
	}
}

func ptrFloat(v float64) *float64 { return &v }

// TestNewArchivedLog_FillsStreamErrorFromOther 验证跨站归档补齐 stream_error 物化列。
//
// 与 frt_ms 同理：源站整条投递 other（含 stream_status），但物化列由本站派生。
// 归档路径不填会让跨站日志的流异常在回填完成后被漏计——那时 LIKE 回退分支只对
// stream_error IS NULL 生效，而归档行若一直为 NULL 就永远只能靠 LIKE 兜，
// 拿不到物化列的性能收益。
func TestNewArchivedLog_FillsStreamErrorFromOther(t *testing.T) {
	cases := []struct {
		name  string
		other string
		want  *bool
	}{
		{"流异常", `{"stream_status":{"status":"error"}}`, ptrBool(true)},
		{"流正常", `{"stream_status":{"status":"ok"}}`, ptrBool(false)},
		{"无 stream_status", `{"frt":850}`, nil},
		{"空对象", `{}`, nil},
		{"空字符串", ``, nil},
		{"畸形 JSON 不 panic", `{"stream_status":`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := newArchivedLog(dto.LogBatchItem{Other: c.other}).StreamError
			if c.want == nil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, *c.want, *got)
		})
	}
}

func ptrBool(v bool) *bool { return &v }

// TestClickHouseLogSchema_IncludesFrtMs 验证 ClickHouse 建表含 frt_ms 列。
//
// createLog 走 GORM 全字段插入，Log 结构体有 FrtMs 字段而建表语句漏列时，
// ClickHouse 部署下每次写日志都会报 unknown column。
func TestClickHouseLogSchema_IncludesFrtMs(t *testing.T) {
	sql := clickHouseLogCreateTableSQL(0)
	assert.Contains(t, sql, "frt_ms Nullable(Float64)",
		"ClickHouse 建表须含 frt_ms，否则 GORM 全字段插入失败")
}

// TestCreateFrtIndexForWeek_RejectsMalformedInput 验证拼接前的格式校验。
//
// CREATE INDEX CONCURRENTLY 无法用 prepared statement，索引名和日期只能拼进 SQL，
// 因此格式校验是唯一的注入防线。这里断言畸形输入在触达 SQL 前就被拒绝。
func TestCreateFrtIndexForWeek_RejectsMalformedInput(t *testing.T) {
	prevType := common.LogDatabaseType()
	common.SetLogDatabaseType(common.DatabaseTypePostgreSQL)
	t.Cleanup(func() { common.SetLogDatabaseType(prevType) })

	badWeekStarts := []string{
		"2026-3-16",                    // 非零填充，长度不足
		"2026/03/16",                   // 分隔符错误
		"2026-03-16'; DROP TABLE logs", // 注入尝试
		"",                             // 空值
	}
	for _, ws := range badWeekStarts {
		err := CreateFrtIndexForWeek("idx_logs_frt_w20260316", ws, "2026-03-22")
		require.Error(t, err, "畸形 weekStart 应被拒绝: %q", ws)
		assert.NotErrorIs(t, err, ErrFrtMigrationUnsupported,
			"应因格式非法被拒，而非数据库类型: %q", ws)
	}

	badIndexNames := []string{
		"idx_logs_frt_w2026-03-16", // 含连字符（PG 语法非法）
		"idx; DROP TABLE logs",     // 注入尝试
		"IDX_LOGS_FRT_W20260316",   // 大写（PG 会折叠，与检查名不符）
		"",                         // 空值
		string(make([]byte, 70)),   // 超长（PG 标识符限 63 字节）
	}
	for _, name := range badIndexNames {
		err := CreateFrtIndexForWeek(name, "2026-03-16", "2026-03-22")
		require.Error(t, err, "畸形 indexName 应被拒绝: %q", name)
	}
}
