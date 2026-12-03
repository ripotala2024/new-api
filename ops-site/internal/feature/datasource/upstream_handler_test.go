package datasource

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

// TestUpstreamCreateThenListMasked 验证 Create → List 契约，SK 明文不外泄。
func TestUpstreamCreateThenListMasked(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	body := strings.NewReader(`{"name":"up","base_url":"https://u.com","sk":"sk-xyz","threshold":5}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusOK, rec.Code)
	rec2 := httptest.NewRecorder()
	uh.List(rec2, httptest.NewRequest(http.MethodGet, "/api/upstream/targets", nil))
	assert.NotContains(t, rec2.Body.String(), "sk-xyz") // SK 脱敏
	assert.Contains(t, rec2.Body.String(), "up")
}

// TestUpstreamListReturnsSKMasked 验证列表 view 输出 sk_masked 字段，
// 值等于 maskSK(明文 SK)，且响应体不含明文 SK。
func TestUpstreamListReturnsSKMasked(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	plainSK := "sk-1234567890abcdef"
	body := strings.NewReader(`{"name":"skup","base_url":"https://sk.example.com","sk":"` + plainSK + `","threshold":5}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusOK, rec.Code)

	rec2 := httptest.NewRecorder()
	uh.List(rec2, httptest.NewRequest(http.MethodGet, "/api/upstream/targets", nil))
	require.Equal(t, http.StatusOK, rec2.Code)
	assert.NotContains(t, rec2.Body.String(), plainSK) // 明文 SK 绝不外泄

	var resp struct {
		Targets []struct {
			Name     string `json:"name"`
			SKMasked string `json:"sk_masked"`
		} `json:"targets"`
	}
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &resp))

	var found *string
	for _, target := range resp.Targets {
		if target.Name == "skup" {
			found = &target.SKMasked
			break
		}
	}
	require.NotNil(t, found, "expected target 'skup' in list response")
	assert.Equal(t, maskSK(plainSK), *found)
}

// TestUpstreamTestConn_EmptyURLUsesSavedAndFlags 验证测试连接时 base_url 留空会从库补全，
// 且响应显式回传 used_saved_url=true 与实际使用的 base_url——避免"留空测的是旧地址却被误以为测的是新输入"。
func TestUpstreamTestConn_EmptyURLUsesSavedAndFlags(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	var gotURL string
	uh := newUpstreamHandler(store, func(_ context.Context, baseURL, _ string, _ int64) (float64, error) {
		gotURL = baseURL
		return 12.5, nil
	})
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "tc", BaseURL: "https://saved.internal", SK: "sk-saved", UserID: 7, Enabled: true})
	require.NoError(t, err)

	// base_url/sk 留空，只带 id：应补全为库中已存地址。
	body := strings.NewReader(`{"id":` + strconv.FormatInt(id, 10) + `,"base_url":"","sk":""}`)
	rec := httptest.NewRecorder()
	uh.TestConn(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/test-connection", body))
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		OK           bool    `json:"ok"`
		Balance      float64 `json:"balance"`
		BaseURL      string  `json:"base_url"`
		UsedSavedURL bool    `json:"used_saved_url"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.True(t, resp.OK)
	assert.Equal(t, "https://saved.internal", gotURL) // 实际查询用的是库中地址
	assert.Equal(t, "https://saved.internal", resp.BaseURL)
	assert.True(t, resp.UsedSavedURL) // 明示用了已保存地址
}

// TestUpstreamTestConn_ExplicitURLNotFlagged 验证显式传入 base_url 时不触发补全，used_saved_url=false。
func TestUpstreamTestConn_ExplicitURLNotFlagged(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 1, nil })
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "tc2", BaseURL: "https://saved2.internal", SK: "sk2", UserID: 3, Enabled: true})
	require.NoError(t, err)

	body := strings.NewReader(`{"id":` + strconv.FormatInt(id, 10) + `,"base_url":"https://typed.internal","sk":"sk-typed","user_id":3}`)
	rec := httptest.NewRecorder()
	uh.TestConn(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/test-connection", body))
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		BaseURL      string `json:"base_url"`
		UsedSavedURL bool   `json:"used_saved_url"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "https://typed.internal", resp.BaseURL)
	assert.False(t, resp.UsedSavedURL)
}

// TestUpstreamTestConn_KimiUsesOfficialAPI 验证 kimi 站点的"测试连接"走 Kimi 官方接口，
// 而非默认 queryFn 的 new-api /api/user/self——否则会拿 Kimi SK 去打站点 base_url 得到 404。
func TestUpstreamTestConn_KimiUsesOfficialAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer sk-kimi-real", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"status":true,"data":{"available_balance":88.5}}`))
	}))
	defer srv.Close()

	oldEndpoint := kimiBalanceEndpoint
	kimiBalanceEndpoint = srv.URL + "/v1/users/me/balance"
	defer func() { kimiBalanceEndpoint = oldEndpoint }()

	store := newDSStore(t)
	ctx := context.Background()
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) {
		return 0, fmt.Errorf("default queryFn must not be called for kimi")
	})
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "Kimi", SiteType: "kimi", BaseURL: "https://irrelevant.example.com",
		SK: "sk-kimi-real", Enabled: true,
	})
	require.NoError(t, err)

	body := strings.NewReader(`{"id":` + strconv.FormatInt(id, 10) + `,"base_url":"","sk":""}`)
	rec := httptest.NewRecorder()
	uh.TestConn(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/test-connection", body))
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		OK      bool    `json:"ok"`
		Balance float64 `json:"balance"`
		Error   string  `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.True(t, resp.OK, "kimi 测试连接应成功，实际错误：%s", resp.Error)
	assert.InDelta(t, 88.5, resp.Balance, 0.01)
}

// TestUpstreamCreateEmptySKRejected 验证新建上游站点时 SK 必填，与运营站点 Upsert 的
// "sk required for new station" 校验同构。
func TestUpstreamCreateEmptySKRejected(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	body := strings.NewReader(`{"name":"noKey","base_url":"https://nokey.com","sk":""}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusBadRequest, rec.Code)

	var resp struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "sk required for new upstream", resp.Error)
}

// TestUpstreamUpdateEmptySKKeepsOriginal 验证通过 handler Update 留空 SK 时，
// GetUpstream 读回的明文 SK 仍是建站时的原值（store 层 upstreamSKForUpdate 统一负责保留）。
func TestUpstreamUpdateEmptySKKeepsOriginal(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })

	createBody := strings.NewReader(`{"name":"keepme","base_url":"https://keep.com","sk":"sk-orig"}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", createBody))
	require.Equal(t, http.StatusOK, rec.Code)
	var createResp struct {
		ID int64 `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &createResp))

	updateBody := strings.NewReader(`{"name":"keepme-renamed","base_url":"https://keep.com","sk":"","enabled":true}`)
	updateReq := httptest.NewRequest(http.MethodPut, "/api/upstream/targets/"+strconv.FormatInt(createResp.ID, 10), updateBody)
	updateReq.SetPathValue("id", strconv.FormatInt(createResp.ID, 10))
	rec2 := httptest.NewRecorder()
	uh.Update(rec2, updateReq)
	require.Equal(t, http.StatusOK, rec2.Code)

	got, err := store.GetUpstream(context.Background(), createResp.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-orig", got.SK)
	assert.Equal(t, "keepme-renamed", got.Name)
}

// TestUpstreamUpdateNewSKReplacesOriginal 验证通过 handler Update 带上新 SK 时，
// GetUpstream 读回的明文 SK 变为新值。
func TestUpstreamUpdateNewSKReplacesOriginal(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })

	createBody := strings.NewReader(`{"name":"replaceme","base_url":"https://replace.com","sk":"sk-orig"}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", createBody))
	require.Equal(t, http.StatusOK, rec.Code)
	var createResp struct {
		ID int64 `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &createResp))

	updateBody := strings.NewReader(`{"name":"replaceme","base_url":"https://replace.com","sk":"sk-new","enabled":true}`)
	updateReq := httptest.NewRequest(http.MethodPut, "/api/upstream/targets/"+strconv.FormatInt(createResp.ID, 10), updateBody)
	updateReq.SetPathValue("id", strconv.FormatInt(createResp.ID, 10))
	rec2 := httptest.NewRecorder()
	uh.Update(rec2, updateReq)
	require.Equal(t, http.StatusOK, rec2.Code)

	got, err := store.GetUpstream(context.Background(), createResp.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-new", got.SK)
}

// TestUpstreamUpdateNonexistentEmptySKReturns404 验证更新不存在 id（留空 SK）时返回 404，
// 而非 store 层 SELECT 原密文失败退化成 500。
func TestUpstreamUpdateNonexistentEmptySKReturns404(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })

	body := strings.NewReader(`{"name":"ghost","base_url":"https://ghost.com","sk":"","enabled":true}`)
	req := httptest.NewRequest(http.MethodPut, "/api/upstream/targets/999", body)
	req.SetPathValue("id", "999")
	rec := httptest.NewRecorder()
	uh.Update(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

// TestUpstreamUpdateNonexistentNewSKReturns404 验证更新不存在 id（带新 SK）时返回 404 而非静默 200，
// 并确认库里确实没有被写入这一行。
func TestUpstreamUpdateNonexistentNewSKReturns404(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })

	body := strings.NewReader(`{"name":"ghost","base_url":"https://ghost.com","sk":"sk-new","enabled":true}`)
	req := httptest.NewRequest(http.MethodPut, "/api/upstream/targets/999", body)
	req.SetPathValue("id", "999")
	rec := httptest.NewRecorder()
	uh.Update(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	_, err := store.GetUpstream(context.Background(), 999)
	require.ErrorIs(t, err, sql.ErrNoRows) // 确认库里没有被静默写入
}

// TestImportCommit_WritesMonitorConfig 验证批量导入把监控字段（阈值/联系人）写入 config 表，
// 而不是随建站路径丢弃。
func TestImportCommit_WritesMonitorConfig(t *testing.T) {
	s := newDSStore(t)
	ctx := context.Background()
	h := newUpstreamHandler(s, func(context.Context, string, string, int64) (float64, error) { return 0, nil })

	rows := []ImportRow{{Name: "imp1", BaseURL: "https://i.internal", UserID: 1, Threshold: 33, Enabled: true, ContactType: "微信", Contact: "wx-imp"}}
	ins, upd, touched, errs := h.commitRows(ctx, rows, map[string]int64{}, nil)
	require.Empty(t, errs)
	assert.Equal(t, 1, ins)
	assert.Equal(t, 0, upd)
	require.Len(t, touched, 1)

	cfg, err := s.GetMonitorConfig(ctx, touched[0])
	require.NoError(t, err)
	assert.Equal(t, 33.0, cfg.Threshold)
	assert.Equal(t, "微信", cfg.ContactType)
	assert.Equal(t, "wx-imp", cfg.Contact)
}

// TestImportCommit_UpdateWritesMonitorConfig 验证按名已存在的行走更新分支时，同样把监控字段落 config。
func TestImportCommit_UpdateWritesMonitorConfig(t *testing.T) {
	s := newDSStore(t)
	ctx := context.Background()
	h := newUpstreamHandler(s, func(context.Context, string, string, int64) (float64, error) { return 0, nil })

	existingID, err := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "imp2", BaseURL: "https://old.internal", SK: "sk-old", UserID: 1})
	require.NoError(t, err)

	rows := []ImportRow{{Name: "imp2", BaseURL: "https://new.internal", UserID: 1, Threshold: 77, Enabled: true, ContactType: "邮箱", Contact: "a@b.com"}}
	ins, upd, touched, errs := h.commitRows(ctx, rows, map[string]int64{"imp2": existingID}, nil)
	require.Empty(t, errs)
	assert.Equal(t, 0, ins)
	assert.Equal(t, 1, upd)
	require.Len(t, touched, 1)
	assert.Equal(t, existingID, touched[0])

	cfg, err := s.GetMonitorConfig(ctx, existingID)
	require.NoError(t, err)
	assert.Equal(t, 77.0, cfg.Threshold)
	assert.Equal(t, "邮箱", cfg.ContactType)
	assert.Equal(t, "a@b.com", cfg.Contact)

	// 导入不改 SK：更新后原密钥应保留。
	got, err := s.GetUpstream(ctx, existingID)
	require.NoError(t, err)
	assert.Equal(t, "sk-old", got.SK, "导入更新不应清空/覆盖原 SK")
	assert.Equal(t, "https://new.internal", got.BaseURL, "base_url 应被更新")
}

// TestImportPreservesRPATypeAndCurrency 回归：更新已有 RPA 站点时，
// 若导入行未带类型/币种（如用模板导入），不得把 site_type 覆盖成 new-api、清空币种。
func TestImportPreservesRPATypeAndCurrency(t *testing.T) {
	s := newDSStore(t)
	ctx := context.Background()
	h := newUpstreamHandler(s, func(context.Context, string, string, int64) (float64, error) { return 0, nil })

	// 建一个 RPA 站点：SK 存适配器名，类型 rpa，币种 USD。
	rpaID, err := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "rpaSite", BaseURL: "https://rpa.example.com", SK: "cloubic",
		SiteType: "rpa", RPACurrency: "USD",
	})
	require.NoError(t, err)

	// 用“模板式”导入行更新它（不含类型/币种字段）。
	rows := []ImportRow{{Name: "rpaSite", BaseURL: "https://rpa.example.com", UserID: 1, Threshold: 10, Enabled: true}}
	_, upd, _, errs := h.commitRows(ctx, rows, map[string]int64{"rpaSite": rpaID}, nil)
	require.Empty(t, errs)
	assert.Equal(t, 1, upd)

	got, err := s.GetUpstream(ctx, rpaID)
	require.NoError(t, err)
	assert.Equal(t, "rpa", got.SiteType, "RPA 类型不应被覆盖成 new-api")
	assert.Equal(t, "USD", got.RPACurrency, "币种不应被清空")
	assert.Equal(t, "cloubic", got.SK, "适配器（存于 SK）应保留")
}

// TestImportRestoresRPATypeFromExport 回归：导出行带“站点类型/币种”列，
// 回导时应把类型/币种正确还原（RPA 标签 → rpa 码）。
func TestImportRestoresRPATypeFromExport(t *testing.T) {
	// 直接走解析：模拟导出后的表头与一行 RPA 数据。
	records := [][]string{
		{"站点名称", "站点类型", "币种", "接口地址", "余额", "状态", "预警阈值", "今日消耗", "近7日消耗", "本月消耗", "累计消耗", "最后检查", "启用", "用户ID", "联系方式", "联系人"},
		{"rpaSite", "RPA", "USD", "https://rpa.example.com", "", "未知", "10.00", "0", "0", "0", "0", "", "是", "", "微信", "wx"},
	}
	rows, errs := parseTable(records)
	require.Empty(t, errs)
	require.Len(t, rows, 1)
	assert.Equal(t, "rpa", rows[0].SiteType, "RPA 标签应还原为 rpa 码")
	assert.Equal(t, "USD", rows[0].RPACurrency)
	assert.Equal(t, "https://rpa.example.com", rows[0].BaseURL, "RPA 明文地址应原样保留")
	assert.True(t, rows[0].Enabled)
}

// exportCells 把 Export 响应体（xlsx）读回二维字符串表，供断言。
func exportCells(t *testing.T, uh *upstreamHandler) [][]string {
	t.Helper()
	rec := httptest.NewRecorder()
	uh.Export(rec, httptest.NewRequest(http.MethodGet, "/api/upstream/export", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "spreadsheetml")
	assert.Contains(t, rec.Header().Get("Content-Disposition"), "attachment")
	f, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes()))
	require.NoError(t, err)
	defer f.Close()
	rows, err := f.GetRows(f.GetSheetList()[0])
	require.NoError(t, err)
	return rows
}

// flatten 把二维表拍平成单串，便于 Contains/NotContains 断言。
func flatten(rows [][]string) string {
	var b strings.Builder
	for _, r := range rows {
		for _, c := range r {
			b.WriteString(c)
			b.WriteByte('\t')
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// TestUpstreamExportXLSX 验证 xlsx 导出：表头、站点名齐全，明文 SK 不外泄。
func TestUpstreamExportXLSX(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	body := strings.NewReader(`{"name":"expsite","base_url":"https://exp.example.com","sk":"sk-secret-xyz","threshold":5}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusOK, rec.Code)

	rows := exportCells(t, uh)
	require.GreaterOrEqual(t, len(rows), 2)   // 表头 + 至少一行
	assert.Equal(t, "站点名称", rows[0][0])       // 表头
	out := flatten(rows)
	assert.Contains(t, out, "expsite")         // 数据行
	assert.NotContains(t, out, "sk-secret-xyz") // SK 明文不外泄
}

// TestExportedXLSXCanBeImported 回归：导出的业务快照 xlsx 可直接回导；
// 多余只读列（余额/状态/消耗等）被忽略，SK 不参与往返。
func TestExportedXLSXCanBeImported(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	id, err := store.CreateUpstream(context.Background(), datasourcestore.UpstreamTarget{
		Name: "roundtrip", BaseURL: "https://round.example.com", SK: "sk-kept", UserID: 42, Enabled: true,
	})
	require.NoError(t, err)
	require.NoError(t, store.UpsertMonitorConfig(context.Background(), datasourcestore.MonitorConfig{TargetID: id, Threshold: 123}))

	rec := httptest.NewRecorder()
	uh.Export(rec, httptest.NewRequest(http.MethodGet, "/api/upstream/export", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	// 注：测试共享内存库，导出会含其它测试的行；这里只挑本用例的行断言。
	rows, _ := parseImportXLSX(bytes.NewReader(rec.Body.Bytes()))
	var row *ImportRow
	for i := range rows {
		if rows[i].Name == "roundtrip" {
			row = &rows[i]
			break
		}
	}
	require.NotNil(t, row, "导出的 xlsx 应能被解析出本站点行")
	// new-api 地址导出为打码值，回导被识别为“不修改”→ 置空（交 store COALESCE 保留原值）。
	assert.Equal(t, "", row.BaseURL)
	assert.Equal(t, int64(42), row.UserID)
	assert.Equal(t, 123.0, row.Threshold)
	assert.True(t, row.Enabled)

	// 回导（作为更新）后：原真实地址与 SK 保留不变。
	uh2 := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	_, upd, _, cerrs := uh2.commitRows(context.Background(), []ImportRow{*row}, map[string]int64{"roundtrip": id}, nil)
	require.Empty(t, cerrs)
	assert.Equal(t, 1, upd)
	got, err := store.GetUpstream(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, "https://round.example.com", got.BaseURL, "真实地址应保留")
	assert.Equal(t, "sk-kept", got.SK, "SK 应保留")
}

// TestImportTemplateOmitsSK 验证导入模板不含 SK 列，避免敏感字段进入导入/导出链路。
func TestImportTemplateOmitsSK(t *testing.T) {
	buf, err := importTemplateXLSX()
	require.NoError(t, err)
	f, err := excelize.OpenReader(bytes.NewReader(buf))
	require.NoError(t, err)
	defer f.Close()
	rows, err := f.GetRows(f.GetSheetList()[0])
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	joined := strings.Join(rows[0], ",")
	assert.NotContains(t, joined, "SK")
	assert.Equal(t, importHeader, rows[0])
}

// TestUpstreamExportRPAFields 验证 rpa 站点导出含币种与类型标签。
func TestUpstreamExportRPAFields(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	body := strings.NewReader(`{"name":"rpasite","base_url":"https://rpa.example.com/bill","sk":"cloubic","site_type":"rpa","rpa_currency":"CNY","threshold":5}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusOK, rec.Code)

	out := flatten(exportCells(t, uh))
	assert.Contains(t, out, "rpasite")
	assert.Contains(t, out, "RPA") // 类型标签
	assert.Contains(t, out, "CNY") // 币种
}

// TestUpstreamScrapedConsumeOverridesComputed 验证 RPA 站点最近一条 history 若带页面直抓消耗，
// List 返回的 today/month/total_consumed 用抓取值（而非余额差推算的 0）。
func TestUpstreamScrapedConsumeOverridesComputed(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "rpaScrape", BaseURL: "https://s.com", SK: "onebool", Threshold: 5, Enabled: true, SiteType: "rpa", RPACurrency: "USD",
	})
	require.NoError(t, err)

	today, week, total := 1.5, 39.09, 3049.60
	require.NoError(t, store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{
		TargetID: id, Balance: 828.63, OK: true, CheckedAt: nowSecUpstream(),
		ScrapedToday: &today, ScrapedWeek: &week, ScrapedTotal: &total,
	}))

	rec := httptest.NewRecorder()
	uh.List(rec, httptest.NewRequest(http.MethodGet, "/api/upstream/targets", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Targets []struct {
			Name          string  `json:"name"`
			TodayConsumed float64 `json:"today_consumed"`
			Last7Consumed float64 `json:"last7_consumed"`
			TotalConsumed float64 `json:"total_consumed"`
		} `json:"targets"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	var found bool
	for _, tg := range resp.Targets {
		if tg.Name == "rpaScrape" {
			found = true
			assert.Equal(t, today, tg.TodayConsumed) // 抓取值覆盖推算
			assert.Equal(t, week, tg.Last7Consumed)
			assert.Equal(t, total, tg.TotalConsumed)
		}
	}
	require.True(t, found)
}

func TestBuildTargetViewConsumeDailyFallback(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "mixed", BaseURL: "https://mixed.example.com", SK: "sk-test", Enabled: true,
	})
	require.NoError(t, err)
	for date, amount := range map[string]float64{
		"2026-10-26": 100, "2026-10-28": 4, "2026-11-01": 8, "2026-11-02": 9, "2026-11-03": 5, "2026-11-04": 100,
	} {
		require.NoError(t, store.UpsertUpstreamDaily(ctx, id, date, 200, 200-amount, amount, 0, 200-amount))
	}
	target, err := store.GetUpstream(ctx, id)
	require.NoError(t, err)
	h := newUpstreamHandler(store, nil)
	v := h.buildTargetView(ctx, target, "2026-11-03", true)
	assert.Equal(t, 5.0, v.TodayConsumed)
	assert.Equal(t, 26.0, v.Last7Consumed)
	assert.Equal(t, 22.0, v.MonthConsumed)

	require.NoError(t, store.UpsertDailyConsume(ctx, id, "2026-11-01", 0))
	require.NoError(t, store.UpsertDailyConsume(ctx, id, "2026-11-02", 2))
	require.NoError(t, store.UpsertDailyConsume(ctx, id, "2026-10-30", 3))
	v = h.buildTargetView(ctx, target, "2026-11-03", true)
	assert.Equal(t, 5.0, v.TodayConsumed)
	assert.Equal(t, 14.0, v.Last7Consumed)
	assert.Equal(t, 7.0, v.MonthConsumed)
	assert.Equal(t, 0.0, v.TotalConsumed)
}
