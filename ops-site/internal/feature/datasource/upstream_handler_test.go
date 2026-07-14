package datasource

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

	rows := []ImportRow{{Name: "imp1", BaseURL: "https://i.internal", SK: "sk-i", Threshold: 33, Enabled: true, ContactType: "微信", Contact: "wx-imp"}}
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

	existingID, err := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "imp2", BaseURL: "https://old.internal", SK: "sk-old"})
	require.NoError(t, err)

	rows := []ImportRow{{Name: "imp2", BaseURL: "https://new.internal", SK: "sk-new", Threshold: 77, Enabled: true, ContactType: "邮箱", Contact: "a@b.com"}}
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
}
