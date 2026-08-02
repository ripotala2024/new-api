package datasource

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestParseTable_AliasColumnPresence 验证别名的导入语义由「表头是否有该列」决定：
// 无列 → nil（保留原别名，保护老模板回导）；有列 → 取值（空串=清除）。
func TestParseTable_AliasColumnPresence(t *testing.T) {
	cases := []struct {
		name      string
		records   [][]string
		wantNil   bool
		wantValue string
	}{
		{
			name: "无别名列时为 nil",
			records: [][]string{
				{"站点名称", "接口地址", "用户ID"},
				{"站点甲", "https://a.example.com", "1"},
			},
			wantNil: true,
		},
		{
			name: "有别名列且有值",
			records: [][]string{
				{"站点名称", "渠道别名", "接口地址", "用户ID"},
				{"站点甲", "渠道A", "https://a.example.com", "1"},
			},
			wantValue: "渠道A",
		},
		{
			name: "有别名列但留空 = 清除",
			records: [][]string{
				{"站点名称", "渠道别名", "接口地址", "用户ID"},
				{"站点甲", "", "https://a.example.com", "1"},
			},
			wantValue: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows, errs := parseTable(c.records)
			require.Empty(t, errs)
			require.Len(t, rows, 1)
			if c.wantNil {
				assert.Nil(t, rows[0].Alias)
				return
			}
			require.NotNil(t, rows[0].Alias)
			assert.Equal(t, c.wantValue, *rows[0].Alias)
		})
	}
}

// TestCommitRows_AliasUpdateSemantics 验证导入落库遵循同一语义：
// 缺列不动已设别名，带列则按值覆盖/清除。
func TestCommitRows_AliasUpdateSemantics(t *testing.T) {
	cases := []struct {
		name  string
		given *string
		want  string
	}{
		{name: "缺列保留原别名", given: nil, want: "原别名"},
		{name: "空串清除", given: strPtrIO(""), want: ""},
		{name: "非空覆盖", given: strPtrIO("新别名"), want: "新别名"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := newAliasStore(t)
			uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
			ctx := context.Background()
			orig := "原别名"
			id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
				Name: "站点甲", BaseURL: "https://a.example.com", SK: "sk-a", Enabled: true, Alias: &orig,
			})
			require.NoError(t, err)

			_, updated, _, errs := uh.commitRows(ctx,
				[]ImportRow{{Name: "站点甲", BaseURL: "https://a.example.com", UserID: 1, Enabled: true, Alias: c.given}},
				map[string]int64{"站点甲": id}, nil)
			require.Empty(t, errs)
			assert.Equal(t, 1, updated)

			got, err := store.GetUpstream(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, c.want, got.AliasOrEmpty())
		})
	}
}

// TestCommitRows_AliasOnInsert 验证新增行也写入别名。
func TestCommitRows_AliasOnInsert(t *testing.T) {
	store := newAliasStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	ctx := context.Background()

	inserted, _, _, errs := uh.commitRows(ctx,
		[]ImportRow{{Name: "新站", BaseURL: "https://new.example.com", UserID: 1, Alias: strPtrIO("渠道N")}},
		map[string]int64{}, nil)
	require.Empty(t, errs)
	require.Equal(t, 1, inserted)

	all, err := store.ListAllUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "渠道N", all[0].AliasOrEmpty())
}

// TestExportHeaderAndRowAlign 验证导出表头含渠道别名列且与行数据列序对齐（回导依赖列名匹配）。
func TestExportHeaderAndRowAlign(t *testing.T) {
	require.Contains(t, exportHeader, "渠道别名")
	row := exportRow(upstreamTargetView{Name: "站点甲", Alias: "渠道A", SiteType: "new-api"})
	require.Len(t, row, len(exportHeader), "行长度必须与表头一致")

	idx := -1
	for i, h := range exportHeader {
		if h == "渠道别名" {
			idx = i
			break
		}
	}
	require.GreaterOrEqual(t, idx, 0)
	assert.Equal(t, "渠道A", row[idx])
	assert.Equal(t, "站点甲", row[0], "首列仍是真实站点名")
}

// TestImportTemplateHeaderMatchesExample 模板表头与示例行列数一致，避免模板错位。
func TestImportTemplateHeaderMatchesExample(t *testing.T) {
	require.Contains(t, importHeader, aliasColumn)
	assert.Len(t, importExample, len(importHeader))
}

func strPtrIO(s string) *string { return &s }
