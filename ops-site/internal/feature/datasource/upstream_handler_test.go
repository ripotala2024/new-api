package datasource

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
