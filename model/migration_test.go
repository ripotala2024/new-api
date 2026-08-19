package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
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
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "补列应拒绝非 PG")

	err = BackfillFrtMsForWeek("2026-03-16", "2026-03-22")
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "回填应拒绝非 PG")

	err = CreateFrtIndexForWeek("idx_logs_frt_w20260316", "2026-03-16", "2026-03-22")
	require.ErrorIs(t, err, ErrFrtMigrationUnsupported, "建索引应拒绝非 PG")
}

// TestSumUsedQuota_FrtFallsBackToJSONWhenNotBackfilled 是本次退化的回归测试。
//
// 迁移是分周推进的，期间 frt_ms 必然处于「部分行已回填、部分行仍为 NULL」的混合态。
// 若聚合只读物化列，未回填的历史行会被当成 0/NULL，导致统计塌陷。
// 这里构造混合态：一条已写 frt_ms，一条仅有 Other.frt，断言两条都被统计到。
func TestSumUsedQuota_FrtFallsBackToJSONWhenNotBackfilled(t *testing.T) {
	setupLogTestDB(t)

	backfilled := 400.0
	logs := []*Log{
		// 已回填：frt_ms 有值，Other 也有 frt。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 10,
			Other: buildFrtOther(t, backfilled), FrtMs: &backfilled},
		// 未回填：frt_ms 为 NULL，只能从 Other.frt 取到 1200。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 20,
			Other: buildFrtOther(t, 1200)},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)

	// 两条都要计入：avg=(400+1200)/2=800，min=400，max=1200。
	// 若回退逻辑缺失，未回填那条会丢失，max 会退化成 400。
	assert.InDelta(t, 800.0, stat.FrtAvg, 0.001, "混合回填态下平均值须涵盖未回填行")
	assert.Equal(t, 400, stat.FrtMin, "最小值")
	assert.Equal(t, 1200, stat.FrtMax, "最大值须来自未回填行，证明回退生效")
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
// 非流式请求没有首字概念，Other 为空的行也无 frt 可取，
// 二者都不应污染统计（尤其不能被当成 0 拉低平均值）。
func TestSumUsedQuota_FrtIgnoresNonStreamAndEmptyOther(t *testing.T) {
	setupLogTestDB(t)

	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 10,
			Other: buildFrtOther(t, 600)},
		// 非流式：即便 Other 带 frt 也不计入。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: false, UseTime: 20,
			Other: buildFrtOther(t, 5000)},
		// 流式但 Other 为空：无 frt 可取，不应被算作 0。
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
