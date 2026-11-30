package mirror

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBillExportIncludesGroupAndTokenSummaries(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, tz)
	end := start.AddDate(0, 0, 2)
	store, err := NewStore(t.TempDir(), 128, start.Unix())
	require.NoError(t, err)
	rows := []Row{
		{ID: 1, Type: 2, CreatedAt: start.Unix() + 1, UserID: 2, Username: "示例用户", TokenID: 3, TokenName: "示例令牌", GroupName: "示例组", ModelName: "=模型", Quota: 500000, PromptTokens: 1200},
		{ID: 2, Type: 6, CreatedAt: end.Unix() - 1, UserID: 2, Username: "示例用户", TokenID: 3, TokenName: "示例令牌", GroupName: "示例组", ModelName: "=模型", Quota: 100000, PromptTokens: 99},
		{ID: 3, Type: 2, CreatedAt: start.Unix() + 1, UserID: 4, TokenID: 5, GroupName: "其他组", Quota: 700000},
	}
	for i := range rows {
		require.NoError(t, rows[i].Normalize("common", "local", false))
	}
	m, err := store.Apply(ctx, map[string][]Row{"common": rows}, map[string]Progress{}, end.Unix(), nil)
	require.NoError(t, err)
	jobs, err := NewAnalyticsBillJobStore(store.Root)
	require.NoError(t, err)
	scope := AnalyticsBillScope{SnapshotID: m.ID, StartDate: "2025-01-01", EndDate: "2025-01-02", UserID: 2, TokenID: 3, PreviewConfirmed: true, Currency: Currency{QuotaPerUnit: 500000, Rate: 6.9, Symbol: "¥"}}
	preview, err := store.BillPreflight(ctx, m, scope, end)
	require.NoError(t, err)
	require.Equal(t, "示例用户", preview.UserName)
	require.Equal(t, "示例令牌", preview.TokenName)
	job, _, err := jobs.CreateOrReuse(scope)
	require.NoError(t, err)
	runner, err := NewAnalyticsBillRunner(store, jobs)
	require.NoError(t, err)
	require.NoError(t, runner.Run(ctx, job.ID))
	job, ok := jobs.Get(job.ID)
	require.True(t, ok)
	require.Equal(t, analyticsBillStateSucceeded, job.State)
	// 模拟尚未保存名称字段的旧任务，从该任务自己的详单找回名称。
	require.Empty(t, job.Scope.UserName)
	historical := billJobWithSubjectNames(store.Root, job)
	require.Equal(t, preview.UserName, historical.Scope.UserName)
	require.Equal(t, preview.TokenName, historical.Scope.TokenName)
	hash, err := analyticsBillScopeHash(historical.Scope)
	require.NoError(t, err)
	require.Equal(t, job.ConditionHash, hash)
	files := map[string]string{}
	for _, artifact := range job.Artifacts {
		files[artifact.Kind] = filepath.Join(store.Root, artifact.Path)
	}

	readZIP := func(zipPath, name string) string {
		t.Helper()
		z, e := zip.OpenReader(zipPath)
		require.NoError(t, e)
		defer z.Close()
		f, e := z.Open(name)
		require.NoError(t, e)
		defer f.Close()
		b, e := io.ReadAll(f)
		require.NoError(t, e)
		return string(b)
	}
	groupRaw := readZIP(files["archive"], "分组汇总.csv")
	tokenRaw := readZIP(files["archive"], "令牌汇总.csv")
	groupCSV, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(groupRaw, "\uFEFF"))).ReadAll()
	require.NoError(t, err)
	require.Len(t, groupCSV, 3)
	require.Equal(t, []string{"分组汇总", "示例组", "", "2", "500000", "100000", "400000", "6.900000", "1.380000", "5.520000", "1200", "0", "0", "0"}, groupCSV[1])
	require.Equal(t, "'=模型", groupCSV[2][2])
	require.NotContains(t, groupRaw, "其他组")
	tokenCSV, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(tokenRaw, "\uFEFF"))).ReadAll()
	require.NoError(t, err)
	require.Len(t, tokenCSV, 4)
	require.Equal(t, []string{"令牌汇总", "2", "3", "示例令牌", "", ""}, tokenCSV[1][:6])
	require.Equal(t, []string{"归属分组汇总", "2", "3", "示例令牌", "示例组", ""}, tokenCSV[2][:6])
	require.Equal(t, groupCSV[1][3:], tokenCSV[3][6:])
	workbook := readZIP(files["excel"], "xl/workbook.xml")
	require.Contains(t, workbook, `name="分组汇总"`)
	require.Contains(t, workbook, `name="令牌汇总"`)
	require.Contains(t, readZIP(files["excel"], "xl/worksheets/sheet2.xml"), "5.520000")
	require.Contains(t, readZIP(files["excel"], "xl/worksheets/sheet3.xml"), "示例令牌")
}
