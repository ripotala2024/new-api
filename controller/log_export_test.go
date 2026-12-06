package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// indexOfExportHeader 按列名定位下标。测试不写死数字下标，
// 否则后续插列会让所有断言整体错位。
func indexOfExportHeader(t *testing.T, name string) int {
	t.Helper()
	for i, h := range logExportHeader {
		if h == name {
			return i
		}
	}
	require.Failf(t, "表头缺列", "logExportHeader 中找不到 %q", name)
	return -1
}

// TestBuildLogExportRow_RatioBilling 锁住倍率计费行的整行组装。
// model_price = -1 表示走倍率计费，此时才能分解出分项花费；
// model_ratio 17.25 => basePrice = model_ratio * 2 = 34.5 USD / 1M tokens。
func TestBuildLogExportRow_RatioBilling(t *testing.T) {
	log := &model.Log{
		CreatedAt:        1755000000,
		ChannelId:        12,
		ChannelName:      "官转-A",
		Username:         "alice",
		TokenName:        "tok-a",
		Group:            "default",
		Type:             2,
		ModelName:        "claude-opus-4-8",
		PromptTokens:     1000,
		CompletionTokens: 500,
		Quota:            5175,
		UseTime:          3,
		IsStream:         true,
		Ip:               "1.2.3.4",
		RequestId:        "req-1",
		Other: `{"model_ratio":17.25,"completion_ratio":5,"group_ratio":1,` +
			`"user_group_ratio":0.3,"model_price":-1,` +
			`"upstream_model_name":"claude-opus-4-8-20250101","frt":1500}`,
	}

	row := buildLogExportRow(log, "$", 1.0, "USD")

	require.Len(t, row, len(logExportHeader), "行列数必须与表头一致")
	assert.Equal(t, "官转-A(12)", row[indexOfExportHeader(t, "渠道")])
	assert.Equal(t, "alice", row[indexOfExportHeader(t, "用户名")])
	assert.Equal(t, "tok-a", row[indexOfExportHeader(t, "令牌名称")])
	assert.Equal(t, "default", row[indexOfExportHeader(t, "分组")])
	assert.Equal(t, "消费", row[indexOfExportHeader(t, "类型")])
	assert.Equal(t, "claude-opus-4-8", row[indexOfExportHeader(t, "请求模型")])
	assert.Equal(t, "1000", row[indexOfExportHeader(t, "输入tokens")])
	assert.Equal(t, "500", row[indexOfExportHeader(t, "输出tokens")])
	assert.Equal(t, "0.30", row[indexOfExportHeader(t, "专属倍率")], "专属倍率优先")
	assert.Equal(t, "1.50", row[indexOfExportHeader(t, "首字时间(s)")], "1500ms => 1.50s")
	assert.Equal(t, "是", row[indexOfExportHeader(t, "流式")])
	assert.Equal(t, "1.2.3.4", row[indexOfExportHeader(t, "IP")])
	assert.Equal(t, "req-1", row[indexOfExportHeader(t, "请求ID")])
}

// TestBuildLogExportRow_NewColumns 锁定「实际模型」与「原价金额」两列的契约。
//
// 原价金额 = 与四列分项花费同源、但每项都不乘生效倍率的金额之和。页面计费
// 公式把倍率作为整体乘数附在末尾（形如 ... * 专属倍率 0.3 = ¥0.326206），
// 去掉该乘数即为倍率前原价。刻意不用「总花费 / 倍率」反推：免费分组倍率
// 可能为 0，除法非法。
func TestBuildLogExportRow_NewColumns(t *testing.T) {
	upstreamIdx := indexOfExportHeader(t, "实际模型")
	originalIdx := indexOfExportHeader(t, "原价金额")

	cases := []struct {
		name              string
		other             string
		promptTokens      int
		completionTokens  int
		wantUpstreamModel string
		wantOriginal      string
	}{
		{
			// basePrice = 17.25 * 2 = 34.5；输出单价 = 34.5 * 5 = 172.5
			// 原价 = 1000/1M*34.5 + 500/1M*172.5 = 0.0345 + 0.08625 = 0.12075
			name: "倍率计费且有模型映射：原价为分项去倍率之和",
			other: `{"model_ratio":17.25,"completion_ratio":5,"group_ratio":1,` +
				`"user_group_ratio":0.3,"model_price":-1,` +
				`"upstream_model_name":"claude-opus-4-8-20250101"}`,
			promptTokens:      1000,
			completionTokens:  500,
			wantUpstreamModel: "claude-opus-4-8-20250101",
			wantOriginal:      "$0.120750",
		},
		{
			name: "无模型映射：实际模型留空，不回退填请求模型",
			other: `{"model_ratio":17.25,"completion_ratio":5,"group_ratio":1,` +
				`"model_price":-1}`,
			promptTokens:      1000,
			completionTokens:  0,
			wantUpstreamModel: "",
			wantOriginal:      "$0.034500",
		},
		{
			name:              "按次计费：原价留空",
			other:             `{"model_price":0.05,"group_ratio":0.5}`,
			promptTokens:      1000,
			completionTokens:  500,
			wantUpstreamModel: "",
			wantOriginal:      "",
		},
		{
			name: "倍率为 0 的免费分组：原价仍有值（分项重算不做除法）",
			other: `{"model_ratio":17.25,"completion_ratio":5,"group_ratio":0,` +
				`"model_price":-1}`,
			promptTokens:      1000,
			completionTokens:  0,
			wantUpstreamModel: "",
			wantOriginal:      "$0.034500",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log := &model.Log{
				CreatedAt:        1755000000,
				Type:             2,
				ModelName:        "claude-opus-4-8",
				PromptTokens:     tc.promptTokens,
				CompletionTokens: tc.completionTokens,
				Other:            tc.other,
			}

			row := buildLogExportRow(log, "$", 1.0, "USD")

			require.Len(t, row, len(logExportHeader))
			assert.Equal(t, tc.wantUpstreamModel, row[upstreamIdx], "实际模型")
			assert.Equal(t, tc.wantOriginal, row[originalIdx], "原价金额")
		})
	}
}

// callLogHandler runs a log handler as the given user and returns the JSON
// lines of the response.
func callLogHandler(t *testing.T, handler gin.HandlerFunc, userId int, role int, query string) []map[string]any {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/log?"+query, nil)
	ctx.Set("id", userId)
	ctx.Set("role", role)
	handler(ctx)
	var lines []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(recorder.Body.String()), "\n") {
		var value map[string]any
		require.NoError(t, common.UnmarshalJsonStr(line, &value))
		lines = append(lines, value)
	}
	return lines
}

func exportedRequestIds(lines []map[string]any) []any {
	ids := make([]any, 0, len(lines))
	for _, line := range lines[:len(lines)-1] {
		ids = append(ids, line["request_id"])
	}
	return ids
}

// seedExportLogs stores logs of two users: three in the last hour and one
// from 400 days ago.
func seedExportLogs(t *testing.T, mainDB *gorm.DB, logDB *gorm.DB, now int64) {
	t.Helper()
	require.NoError(t, mainDB.Create(&model.Channel{Id: 9, Name: "primary"}).Error)
	logs := []model.Log{
		{UserId: 1, Username: "alice", CreatedAt: now - 3600, Type: model.LogTypeConsume, ModelName: "gpt-a", ChannelId: 9, Quota: 10, RequestId: "a-1", Other: `{"admin_info":{"use_channel":["9"]}}`},
		{UserId: 2, Username: "bob", CreatedAt: now - 1800, Type: model.LogTypeConsume, ModelName: "gpt-b", ChannelId: 9, Quota: 20, RequestId: "b-1"},
		{UserId: 1, Username: "alice", CreatedAt: now - 60, Type: model.LogTypeError, ModelName: "gpt-a", RequestId: "a-2"},
		{UserId: 1, Username: "alice", CreatedAt: now - 400*24*3600, Type: model.LogTypeConsume, ModelName: "gpt-a", RequestId: "a-old"},
	}
	for i := range logs {
		require.NoError(t, logDB.Create(&logs[i]).Error)
	}
}

func useLogExportDatabases(t *testing.T, mainDB *gorm.DB, logDB *gorm.DB, mainType common.DatabaseType, logType common.DatabaseType) {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis, previousMemory := common.RedisEnabled, common.MemoryCacheEnabled
	model.DB, model.LOG_DB = mainDB, logDB
	common.SetDatabaseTypes(mainType, logType)
	model.InitCol()
	common.RedisEnabled, common.MemoryCacheEnabled = false, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		model.InitCol()
		common.RedisEnabled, common.MemoryCacheEnabled = previousRedis, previousMemory
	})
}

func TestLogExportDatabaseMatrix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousMaster := common.IsMasterNode
	previousSite := common.SiteName
	common.IsMasterNode = true
	common.SiteName = "local-fixture"
	t.Cleanup(func() { common.IsMasterNode, common.SiteName = previousMaster, previousSite })
	for _, tc := range []struct {
		kind, env string
		typ       common.DatabaseType
	}{
		{"sqlite", "", common.DatabaseTypeSQLite},
		{"mysql", "AUDIT_MYSQL_DSN", common.DatabaseTypeMySQL},
		{"postgres", "AUDIT_POSTGRES_DSN", common.DatabaseTypePostgreSQL},
		{"clickhouse", "AUDIT_CLICKHOUSE_DSN", common.DatabaseTypeClickHouse},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if tc.env != "" && dsn == "" {
				t.Skip(tc.env + " is not configured")
			}
			db, isolatedDSN := newAuditTestDatabase(t, tc.kind, dsn)
			mainDB, mainType := db, tc.typ
			if tc.kind == "clickhouse" {
				mainDB, _ = newAuditTestDatabase(t, "sqlite", "")
				mainType = common.DatabaseTypeSQLite
			}
			useLogExportDatabases(t, mainDB, db, mainType, tc.typ)
			require.NoError(t, mainDB.AutoMigrate(&model.Channel{}))
			if tc.kind == "clickhouse" {
				t.Setenv("LOG_SQL_DSN", isolatedDSN)
				require.NoError(t, model.InitLogDB())
			} else {
				require.NoError(t, db.AutoMigrate(&model.Log{}))
			}
			versionSQL := "SELECT version()"
			if tc.kind == "sqlite" {
				versionSQL = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, model.LOG_DB.Raw(versionSQL).Scan(&version).Error)
			t.Logf("log database: %s %s", tc.kind, version)
			now := time.Now().Unix()
			seedExportLogs(t, mainDB, model.LOG_DB, now)
			require.NoError(t, model.LOG_DB.Create(&model.Log{UserId: 1, Username: "alice", Site: "LOCAL-FIXTURE",
				Type: model.LogTypeConsume, ModelName: "remote-model", RequestId: "remote-archive", CreatedAt: now - 120}).Error)
			query := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", now-2*24*3600, now+3600)

			listed := callLogHandler(t, GetUserLogs, 1, common.RoleCommonUser, query)[0]
			require.Equal(t, true, listed["success"])
			assert.EqualValues(t, 2, listed["data"].(map[string]any)["total"])
			listed = callLogHandler(t, GetAllLogs, 3, common.RoleAdminUser, query+"&username=alice")[0]
			require.Equal(t, true, listed["success"])
			assert.EqualValues(t, 3, listed["data"].(map[string]any)["total"])

			own := callLogHandler(t, ExportUserLogs, 1, common.RoleCommonUser, query)
			require.Len(t, own, 3)
			assert.Equal(t, []any{"a-2", "a-1"}, exportedRequestIds(own))
			assert.Equal(t, map[string]any{"success": true, "message": "", "data": map[string]any{"count": float64(2)}}, own[2])
			assert.Equal(t, float64(1), own[0]["id"], "user exports carry list positions, not row ids")
			assert.Empty(t, own[1]["channel_name"])
			assert.NotContains(t, own[1]["other"], "admin_info")

			if mainDB == model.LOG_DB {
				pool, err := mainDB.DB()
				require.NoError(t, err)
				pool.SetMaxOpenConns(1)
				// Give an accidental query while the cursor holds the only
				// connection a deadline so the test fails instead of hanging.
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				model.DB = mainDB.WithContext(ctx)
			}
			all := callLogHandler(t, ExportAllLogs, 3, common.RoleAdminUser, query+"&model_name=gpt-%25")
			require.Len(t, all, 4)
			assert.Equal(t, []any{"a-2", "b-1", "a-1"}, exportedRequestIds(all))
			assert.Equal(t, "primary", all[2]["channel_name"])
			assert.Contains(t, all[2]["other"], "admin_info")
			assert.Equal(t, true, all[3]["success"])

			if tc.kind != "clickhouse" {
				ownedRank, total, err := model.GetRanking("token", now-7200, now+1, 1, "", 20, 0, true)
				require.NoError(t, err)
				require.Len(t, ownedRank, 1)
				assert.Equal(t, 1, total)
				assert.EqualValues(t, 2, ownedRank[0].RequestCount)
				assert.EqualValues(t, 10, ownedRank[0].Quota)
			}
		})
	}
}

// TestBuildLogExportRow_OriginalQuotaClaudeSemantic 覆盖 Claude 语义下
// 输入 tokens 不扣减缓存的分支：原价必须与「输入花费」用同一个 inputTokens，
// 否则两列会在同一行上自相矛盾。
func TestBuildLogExportRow_OriginalQuotaClaudeSemantic(t *testing.T) {
	originalIdx := indexOfExportHeader(t, "原价金额")
	inputCostIdx := indexOfExportHeader(t, "输入花费")

	// Claude 语义：prompt_tokens 已不含缓存，不扣减。
	// 原价输入项 = 1000/1M*34.5 = 0.0345；乘 0.5 倍率后输入花费 = 0.01725
	claudeLog := &model.Log{
		CreatedAt: 1755000000, Type: 2, PromptTokens: 1000,
		Other: `{"model_ratio":17.25,"completion_ratio":1,"group_ratio":0.5,` +
			`"model_price":-1,"cache_tokens":400,"usage_semantic":"anthropic"}`,
	}

	row := buildLogExportRow(claudeLog, "$", 1.0, "USD")

	assert.Equal(t, "$0.017250", row[inputCostIdx], "输入花费按未扣减的 1000 tokens")
	assert.Equal(t, "$0.034500", row[originalIdx], "原价同样按 1000 tokens，且不乘倍率")
}

// TestBuildLogExportRow_NonStreamNoFrt 覆盖非流式、未测到首字的行：
// 首字时间必须留空而不是写 0，否则会污染下游对首字的统计。
func TestBuildLogExportRow_NonStreamNoFrt(t *testing.T) {
	log := &model.Log{CreatedAt: 1755000000, Type: 2, Other: `{}`}

	row := buildLogExportRow(log, "$", 1.0, "USD")

	require.Len(t, row, len(logExportHeader))
	assert.Equal(t, "否", row[indexOfExportHeader(t, "流式")])
	assert.Equal(t, "", row[indexOfExportHeader(t, "首字时间(s)")])
}

// TestFormatChannelForExport 锁定导出「渠道」列的三种形态：
// 渠道名已回填时带 ID 一并导出，渠道被删除导致取不到名字时退化为纯 ID，
// 无渠道的充值/管理/系统日志留空（不能写 0，否则会被当成真实渠道 ID）。
func TestFormatChannelForExport(t *testing.T) {
	tests := []struct {
		name string
		log  *model.Log
		want string
	}{
		{
			name: "有渠道名：名称带 ID",
			log:  &model.Log{ChannelId: 12, ChannelName: "官转-A"},
			want: "官转-A(12)",
		},
		{
			name: "渠道已删除取不到名字：退化为纯 ID",
			log:  &model.Log{ChannelId: 12},
			want: "12",
		},
		{
			name: "无渠道的日志：留空而非 0",
			log:  &model.Log{ChannelId: 0, ChannelName: "不该被用到"},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, formatChannelForExport(tt.log))
		})
	}
}

// TestFormatGroupRatioForExport 锁定导出「专属倍率」列的回退契约：
// 修改用户分组/标签后请求走普通分组倍率、专属倍率快照为哨兵值 -1 时，
// 该列必须回退展示 group_ratio，而不是留空（与前端 getGroupRatioText 一致）。
func TestFormatGroupRatioForExport(t *testing.T) {
	tests := []struct {
		name  string
		other logOtherExport
		want  string
	}{
		{
			name:  "命中用户分组专属倍率，展示专属倍率",
			other: logOtherExport{UserGroupRatio: 0.5, GroupRatio: 2.0},
			want:  "0.50",
		},
		{
			name:  "未命中专属（哨兵-1），回退普通分组倍率",
			other: logOtherExport{UserGroupRatio: -1, GroupRatio: 2.0},
			want:  "2.00",
		},
		{
			name:  "未命中专属且分组倍率为默认1，仍回退展示1",
			other: logOtherExport{UserGroupRatio: -1, GroupRatio: 1.0},
			want:  "1.00",
		},
		{
			name:  "两者均缺失（都为0），留空",
			other: logOtherExport{UserGroupRatio: 0, GroupRatio: 0},
			want:  "",
		},
		{
			name:  "专属为0视为未命中，回退普通分组倍率",
			other: logOtherExport{UserGroupRatio: 0, GroupRatio: 1.5},
			want:  "1.50",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, formatGroupRatioForExport(tt.other))
		})
	}
}

func TestLogExportRules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, _ := newAuditTestDatabase(t, "sqlite", "")
	useLogExportDatabases(t, db, db, common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Log{}, &model.QuotaData{}))
	now := time.Now().Unix()
	seedExportLogs(t, db, db, now)
	logSetting := operation_setting.GetLogSetting()
	previousSetting := *logSetting
	t.Cleanup(func() { *logSetting = previousSetting })
	recent := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", now-2*24*3600, now)
	tooLong := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", now-366*24*3600, now)

	t.Run("time range", func(t *testing.T) {
		rejected := callLogHandler(t, ExportAllLogs, 3, common.RoleAdminUser, tooLong)
		require.Len(t, rejected, 1)
		assert.Equal(t, false, rejected[0]["success"])
		assert.Equal(t, "The time range cannot exceed {{days}} days", rejected[0]["message_key"])
		assert.Equal(t, map[string]any{"days": float64(365)}, rejected[0]["message_params"])

		assert.Equal(t, false, callLogHandler(t, GetUserLogs, 1, common.RoleCommonUser, tooLong)[0]["success"])
		assert.Equal(t, false, callLogHandler(t, GetLogsSelfStat, 1, common.RoleCommonUser, tooLong)[0]["success"])
		assert.Equal(t, true, callLogHandler(t, GetUserLogs, 3, common.RoleAdminUser, tooLong)[0]["success"], "administrators search their own logs without a limit")

		// The dashboard follows the same range instead of its old one-month limit.
		fortyDays := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", now-40*24*3600, now)
		for _, handler := range []gin.HandlerFunc{GetUserQuotaDates, GetUserFlowQuotaDates} {
			assert.Equal(t, "The time range cannot exceed {{days}} days", callLogHandler(t, handler, 1, common.RoleCommonUser, tooLong)[0]["message_key"])
			assert.Equal(t, true, callLogHandler(t, handler, 1, common.RoleCommonUser, fortyDays)[0]["success"])
		}

		// Without a start, a user's search reaches back the whole range.
		listed := callLogHandler(t, GetUserLogs, 1, common.RoleCommonUser, "")[0]
		assert.Equal(t, true, listed["success"])
		assert.EqualValues(t, 2, listed["data"].(map[string]any)["total"])

		logSetting.MaxRangeDays = 400
		assert.Equal(t, true, callLogHandler(t, GetUserLogs, 1, common.RoleCommonUser, tooLong)[0]["success"])
		logSetting.MaxRangeDays = previousSetting.MaxRangeDays
	})

	t.Run("user export switch", func(t *testing.T) {
		logSetting.UserExportEnabled = false
		t.Cleanup(func() { logSetting.UserExportEnabled = previousSetting.UserExportEnabled })
		disabled := callLogHandler(t, ExportUserLogs, 1, common.RoleCommonUser, recent)
		require.Len(t, disabled, 1)
		assert.Equal(t, "Log export is disabled", disabled[0]["message_key"])
		assert.Equal(t, true, callLogHandler(t, ExportUserLogs, 3, common.RoleAdminUser, recent)[0]["success"], "administrators export their own logs even when users cannot")
	})

	t.Run("one export per user", func(t *testing.T) {
		release, ok, err := service.AcquireLogExportLock(1)
		require.NoError(t, err)
		require.True(t, ok)
		busy := callLogHandler(t, ExportUserLogs, 1, common.RoleCommonUser, recent)
		require.Len(t, busy, 1)
		assert.Equal(t, "Another log export is running. Try again after it finishes.", busy[0]["message_key"])
		other := callLogHandler(t, ExportUserLogs, 2, common.RoleCommonUser, recent)
		assert.Equal(t, true, other[len(other)-1]["success"], "other users are not blocked")
		release()
		assert.Len(t, callLogHandler(t, ExportUserLogs, 1, common.RoleCommonUser, recent), 3)
	})
}

func TestPrivateLogViewsExcludeArchiveIdentityCollisions(t *testing.T) {
	db, _ := newAuditTestDatabase(t, "sqlite", "")
	useLogExportDatabases(t, db, db, common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.Channel{}))
	previousSite := common.SiteName
	common.SiteName = "local-site"
	t.Cleanup(func() { common.SiteName = previousSite })

	now := time.Now().Unix()
	logs := []model.Log{
		{UserId: 1, TokenId: 11, Site: "local-site", Type: model.LogTypeConsume, Quota: 7, RequestId: "owned", CreatedAt: now},
		{UserId: 1, TokenId: 11, Type: model.LogTypeError, Ip: "192.0.2.1", Other: `{"status_code":500}`, RequestId: "legacy-local", CreatedAt: now},
		{UserId: 1, TokenId: 11, Site: "remote-site", SourceId: 77, Type: model.LogTypeConsume, Quota: 100, RequestId: "remote", CreatedAt: now},
		{UserId: 1, TokenId: 11, Site: "remote-site", Type: model.LogTypeError, Ip: "192.0.2.1", Other: `{"status_code":500}`, RequestId: "remote-display-only", CreatedAt: now},
		{UserId: 1, TokenId: 11, Site: "local-site", SourceId: 88, Type: model.LogTypeConsume, Quota: 200, RequestId: "local-archive", CreatedAt: now},
		{UserId: 2, TokenId: 11, Site: "local-site", Type: model.LogTypeConsume, Quota: 300, RequestId: "other-owner", CreatedAt: now},
	}
	require.NoError(t, db.Create(&logs).Error)
	require.NoError(t, db.Model(&model.Log{}).Where("request_id = ?", "legacy-local").
		Updates(map[string]any{"site": nil, "source_id": nil}).Error)

	rows := callLogHandler(t, GetUserLogs, 1, common.RoleCommonUser, "")[0]["data"].(map[string]any)
	assert.EqualValues(t, 2, rows["total"])
	adminRows := callLogHandler(t, GetAllLogs, 1, common.RoleAdminUser, "")[0]["data"].(map[string]any)
	assert.EqualValues(t, len(logs), adminRows["total"])
	adminExport := callLogHandler(t, ExportAllLogs, 1, common.RoleAdminUser, "")
	assert.Len(t, exportedRequestIds(adminExport), len(logs))
	selfExport := callLogHandler(t, ExportUserLogs, 1, common.RoleCommonUser, "")
	assert.ElementsMatch(t, []any{"owned", "legacy-local"}, exportedRequestIds(selfExport))

	byToken := callLogHandler(t, func(c *gin.Context) {
		c.Set("token_id", 11)
		GetLogByKey(c)
	}, 1, common.RoleCommonUser, "")[0]["data"].([]any)
	require.Len(t, byToken, 2)
	assert.Equal(t, "legacy-local", byToken[0].(map[string]any)["request_id"])
	assert.Equal(t, "owned", byToken[1].(map[string]any)["request_id"])

	stats := callLogHandler(t, GetLogsSelfStat, 1, common.RoleCommonUser, "")[0]["data"].(map[string]any)
	assert.EqualValues(t, 7, stats["quota"])
	assert.EqualValues(t, 1, stats["failed_count"])
	detail := callLogHandler(t, GetLogsSelfErrorDetail, 1, common.RoleCommonUser, "code=500")[0]["data"].([]any)
	require.Len(t, detail, 1)
	assert.EqualValues(t, 1, detail[0].(map[string]any)["error_count"])
	drilldown := callLogHandler(t, GetLogsSelfErrorDetailLogs, 1, common.RoleCommonUser, "code=500&ip=192.0.2.1")[0]["data"].([]any)
	require.Len(t, drilldown, 1)
	assert.Equal(t, "legacy-local", drilldown[0].(map[string]any)["request_id"])
}

func TestAcquireLogExportLock(t *testing.T) {
	for _, useRedis := range []bool{false, true} {
		t.Run(fmt.Sprintf("redis=%v", useRedis), func(t *testing.T) {
			previousRedis, previousClient := common.RedisEnabled, common.RDB
			common.RedisEnabled = useRedis
			if useRedis {
				server := miniredis.RunT(t)
				common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr()})
				require.NoError(t, common.RDB.Ping(context.Background()).Err())
			}
			t.Cleanup(func() { common.RedisEnabled, common.RDB = previousRedis, previousClient })

			release, ok, err := service.AcquireLogExportLock(1)
			require.NoError(t, err)
			require.True(t, ok)
			_, ok, err = service.AcquireLogExportLock(1)
			require.NoError(t, err)
			assert.False(t, ok, "a second export of the same user must wait")
			releaseOther, ok, err := service.AcquireLogExportLock(2)
			require.NoError(t, err)
			assert.True(t, ok)
			releaseOther()
			release()
			releaseAgain, ok, err := service.AcquireLogExportLock(1)
			require.NoError(t, err)
			assert.True(t, ok, "a finished export frees the user")
			releaseAgain()
		})
	}
}

func TestBuildLogExportRow_ComplexBillingDoesNotInventBreakdown(t *testing.T) {
	for _, tc := range []struct {
		name       string
		extra      string
		cacheWrite string
	}{
		{"tiered expression", `"billing_mode":"tiered_expr"`, "0"},
		{"split cache prices", `"cache_creation_tokens_5m":100,"cache_creation_tokens_12h":20`, "120"},
		{"tool surcharge", `"tool_surcharges":[{"type":"web_search"}]`, "0"},
		{"separate audio", `"audio_input_seperate_price":true`, "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &model.Log{Type: model.LogTypeConsume, Quota: 500, PromptTokens: 1000, CompletionTokens: 10,
				Other: `{"model_price":-1,"model_ratio":1,"completion_ratio":2,"group_ratio":1,` + tc.extra + "}"}
			row := buildLogExportRow(log, "$", 1, "USD")
			require.Len(t, row, len(logExportHeader))
			assert.Equal(t, tc.cacheWrite, row[indexOfExportHeader(t, "缓存创建tokens")])
			assert.Equal(t, formatAmountForExport(float64(log.Quota)/common.QuotaPerUnit, "$", 1, "USD"), row[indexOfExportHeader(t, "总花费")])
			for _, column := range []string{"输入花费", "输出花费", "缓存读取花费", "缓存创建花费", "原价金额"} {
				assert.Empty(t, row[indexOfExportHeader(t, column)], column)
			}
		})
	}
}

func TestBuildLogExportRowUsesNormalizedCacheWrites(t *testing.T) {
	log := &model.Log{Type: model.LogTypeConsume, Quota: 125, PromptTokens: 100,
		Other: `{"model_price":-1,"model_ratio":1,"group_ratio":1,"cache_write_tokens":50,"cache_creation_ratio":1.5}`}
	row := buildLogExportRow(log, "$", 1, "USD")
	assert.Equal(t, "50", row[indexOfExportHeader(t, "缓存创建tokens")])
	assert.Equal(t, "$0.000100", row[indexOfExportHeader(t, "输入花费")])
	assert.Equal(t, "$0.000150", row[indexOfExportHeader(t, "缓存创建花费")])
	assert.Equal(t, "$0.000250", row[indexOfExportHeader(t, "原价金额")])
}

func TestCSVExportUsesExplicitLogFilters(t *testing.T) {
	db, _ := newAuditTestDatabase(t, "sqlite", "")
	useLogExportDatabases(t, db, db, common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	require.NoError(t, db.Create(&[]model.Log{
		{Type: model.LogTypeConsume, ModelName: "my_model", Username: "ops-team", RequestId: "team"},
		{Type: model.LogTypeConsume, ModelName: "my_model", Username: "ops-finance", RequestId: "finance"},
		{Type: model.LogTypeConsume, ModelName: "myXmodel", Username: "ops-team", RequestId: "wrong-model"},
		{Type: model.LogTypeConsume, ModelName: "my_model", Username: "guest", RequestId: "wrong-user"},
	}).Error)
	logs, err := model.GetAllLogsForExport(model.LogTypeConsume, 0, 0, "my_model", "ops%", "", 0, "", "", "", "")
	require.NoError(t, err)
	ids := make([]string, 0, len(logs))
	for _, log := range logs {
		ids = append(ids, log.RequestId)
	}
	assert.ElementsMatch(t, []string{"team", "finance"}, ids)
}
