package service

import (
	"bytes"
	"encoding/csv"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func TestBillExportSummaryLayout(t *testing.T) {
	db := setupBillExportTest(t)
	ctx := t.Context()
	settings := operation_setting.GetGeneralSetting()
	quotaPerUnit, displayType := common.QuotaPerUnit, settings.QuotaDisplayType
	t.Cleanup(func() {
		common.QuotaPerUnit, settings.QuotaDisplayType = quotaPerUnit, displayType
	})
	common.QuotaPerUnit, settings.QuotaDisplayType = 1000, operation_setting.QuotaDisplayTypeUSD

	start := time.Date(2025, 1, 8, 0, 0, 0, 0, billLocation)
	vip := model.Log{UserId: 7, TokenId: 42, TokenName: "vip-token", Group: "vip", ModelName: "request-model", Type: model.LogTypeConsume}
	first, second, third, refund := vip, vip, vip, vip
	first.CreatedAt, first.Quota, first.PromptTokens, first.CompletionTokens = start.Add(time.Hour).Unix(), 1000, 12, 3
	first.Other = `{"user_group_ratio":0.55,"group_ratio":2,"usage_semantic":"openai","cache_tokens":2,"cache_creation_tokens":1}`
	second.CreatedAt, second.Quota, second.PromptTokens, second.CompletionTokens = start.Add(2*time.Hour).Unix(), 2000, 7, 4
	second.Other = `{"user_group_ratio":-1,"group_ratio":1,"usage_semantic":"anthropic","cache_tokens":5}`
	third.CreatedAt, third.Quota, third.Other = start.Add(25*time.Hour).Unix(), 3000, `{"user_group_ratio":0.8}`
	refund.CreatedAt, refund.Type, refund.Quota, refund.Other = start.Add(26*time.Hour).Unix(), model.LogTypeRefund, 500, first.Other
	logs := []model.Log{first, second, third, refund, {
		CreatedAt: start.Add(27 * time.Hour).Unix(), UserId: 6, Group: "basic", ModelName: "other-model", Type: model.LogTypeConsume, Quota: 1000, Other: `{}`,
	}}
	require.NoError(t, db.Create(&logs).Error)

	bill, err := CreateBillExport(ctx, 7, BillExportRequest{StartDate: "2025-01-08", EndDate: "2025-01-09"})
	require.NoError(t, err)
	_, claimed, err := model.ClaimSystemTask(bill.Task.ID, model.SystemTaskTypeBillExport, "bill-summary-test", time.Now().Add(time.Minute).Unix())
	require.NoError(t, err)
	require.True(t, claimed)
	require.NoError(t, executeBillExport(ctx, bill, "bill-summary-test"))

	dir := filepath.Join(os.Getenv("BILL_EXPORT_DIR"), bill.ID, bill.TaskID, "files")
	book, err := excelize.OpenFile(filepath.Join(dir, "汇总.xlsx"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, book.Close()) })
	assert.Equal(t, []string{"分组汇总", "分组模型汇总", "令牌汇总", "令牌模型汇总"}, book.GetSheetList())

	groups, err := book.GetRows("分组汇总")
	require.NoError(t, err)
	require.Len(t, groups, 3)
	assert.Equal(t, []string{"分组名称", "消费金额", "倍率"}, groups[0])
	assert.Equal(t, []string{"vip", "$6.000000", "1；0.8；0.55"}, groups[2])
	basicRatio, err := book.GetCellValue("分组汇总", "C2")
	require.NoError(t, err)
	assert.Empty(t, basicRatio)

	metrics := []string{"消费", "净消费", "流水笔数", "非缓存输入 tokens", "输出 tokens", "缓存读取 tokens", "缓存创建 tokens"}
	for _, tc := range []struct {
		sheet           string
		headers, labels []string
	}{
		{"分组模型汇总", []string{"分组", "请求模型"}, []string{"vip", "request-model"}},
		{"令牌汇总", []string{"用户 ID", "令牌 ID", "令牌名称"}, []string{"7", "42", "vip-token"}},
		{"令牌模型汇总", []string{"用户 ID", "令牌 ID", "令牌名称", "请求模型"}, []string{"7", "42", "vip-token", "request-model"}},
	} {
		t.Run(tc.sheet, func(t *testing.T) {
			rows, err := book.GetRows(tc.sheet)
			require.NoError(t, err)
			require.Len(t, rows, 3)
			assert.Equal(t, append(tc.headers, metrics...), rows[0])
			assert.Equal(t, append(tc.labels, "$6.000000", "$5.500000", "4", "16", "7", "7", "1"), rows[2])
		})
	}

	for _, tc := range []struct {
		date   string
		ratios []string
	}{
		{"2025-01-08", []string{"0.55", "1.00"}},
		{"2025-01-09", []string{"0.80", "0.55", ""}},
	} {
		t.Run(tc.date, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, tc.date+"-part-001.csv"))
			require.NoError(t, err)
			bom := []byte("\xef\xbb\xbf")
			require.True(t, bytes.HasPrefix(data, bom))
			rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, bom))).ReadAll()
			require.NoError(t, err)
			require.Len(t, rows, len(tc.ratios)+1)
			assert.Equal(t, append(LogExportHeader(), "原始 quota"), rows[0])
			ratioColumn := slices.Index(rows[0], "专属倍率")
			require.NotEqual(t, -1, ratioColumn)
			for i, ratio := range tc.ratios {
				assert.Equal(t, ratio, rows[i+1][ratioColumn])
			}
		})
	}
}

func TestBillRowCountsDeduplicatesCacheWriteRepresentations(t *testing.T) {
	row := billSnapshotRow{
		Log: model.Log{Type: model.LogTypeConsume, PromptTokens: 100, CompletionTokens: 10, Quota: 1000},
		Aux: LogExportOther{UsageSemantic: "openai", CacheTokens: 20, CacheCreationTokens: 30, CacheWriteTokens: 30, CacheCreation5m: 10, CacheCreation1h: 20},
		AuxValid: true,
	}
	counts, err := billRowCounts(row)
	require.NoError(t, err)
	assert.Equal(t, int64(50), counts[billInput])
	assert.Equal(t, int64(30), counts[billCacheCreate])
	assert.Equal(t, int64(1000), counts[billConsume])
	row.Aux.CacheCreationTokens = 0
	row.Aux.CacheWriteTokens = 0
	counts, err = billRowCounts(row)
	require.NoError(t, err)
	assert.Equal(t, int64(50), counts[billInput])
	assert.Equal(t, int64(30), counts[billCacheCreate])
	row.Aux.UsageSemantic = "anthropic"
	counts, err = billRowCounts(row)
	require.NoError(t, err)
	assert.Equal(t, int64(100), counts[billInput])
	assert.Equal(t, int64(30), counts[billCacheCreate])
}
