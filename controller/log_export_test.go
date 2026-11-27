package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			assert.Equal(t, tt.want, service.LogExportChannel(tt.log))
		})
	}
}

// TestFormatGroupRatioForExport 锁定导出「专属倍率」列的回退契约：
// 修改用户分组/标签后请求走普通分组倍率、专属倍率快照为哨兵值 -1 时，
// 该列必须回退展示 group_ratio，而不是留空（与前端 getGroupRatioText 一致）。
func TestFormatGroupRatioForExport(t *testing.T) {
	tests := []struct {
		name  string
		other service.LogExportOther
		want  string
	}{
		{
			name:  "命中用户分组专属倍率，展示专属倍率",
			other: service.LogExportOther{UserGroupRatio: 0.5, GroupRatio: 2.0},
			want:  "0.50",
		},
		{
			name:  "未命中专属（哨兵-1），回退普通分组倍率",
			other: service.LogExportOther{UserGroupRatio: -1, GroupRatio: 2.0},
			want:  "2.00",
		},
		{
			name:  "未命中专属且分组倍率为默认1，仍回退展示1",
			other: service.LogExportOther{UserGroupRatio: -1, GroupRatio: 1.0},
			want:  "1.00",
		},
		{
			name:  "两者均缺失（都为0），留空",
			other: service.LogExportOther{UserGroupRatio: 0, GroupRatio: 0},
			want:  "",
		},
		{
			name:  "专属为0视为未命中，回退普通分组倍率",
			other: service.LogExportOther{UserGroupRatio: 0, GroupRatio: 1.5},
			want:  "1.50",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, service.LogExportGroupRatio(tt.other))
		})
	}
}
