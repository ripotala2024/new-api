package datasource

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// newLinkedTestStore 为 linked 测试构造隔离的内存 DB（避免 shared cache）。
func newLinkedTestStore(t *testing.T) *datasourcestore.Store {
	t.Helper()
	db, err := sql.Open("sqlite", "file::memory:")
	require.NoError(t, err)
	require.NoError(t, datasourcestore.ApplyMigrations(db))
	s, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestLinkedCreateThenList(t *testing.T) {
	store := newDSStore(t)
	lh := &linkedHandler{store: store}

	// POST 创建一个关联站点
	createReq := datasourcestore.LinkedSite{
		Name: "GitHub",
		URL:  "https://github.com",
		Icon: "github",
		Sort: 1,
	}
	body, err := json.Marshal(createReq)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(body))
	lh.Create(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var createResp map[string]any
	err = json.NewDecoder(rec.Body).Decode(&createResp)
	require.NoError(t, err)
	createdID := int64(createResp["id"].(float64))
	require.True(t, createdID > 0)

	// GET 列表验证
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/linked/sites", nil)
	lh.List(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var listResp map[string]any
	err = json.NewDecoder(rec.Body).Decode(&listResp)
	require.NoError(t, err)
	sites := listResp["sites"].([]any)
	require.Equal(t, 1, len(sites))
	site := sites[0].(map[string]any)
	assert.Equal(t, "GitHub", site["name"])
	assert.Equal(t, "https://github.com", site["url"])
}

func TestLinkedUpdate(t *testing.T) {
	store := newLinkedTestStore(t)
	lh := &linkedHandler{store: store}

	// 创建
	id, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "Test", URL: "http://test"})
	require.NoError(t, err)

	// PUT 更新
	updateReq := datasourcestore.LinkedSite{
		ID:   id,
		Name: "Test Updated",
		URL:  "http://test-updated",
	}
	body, err := json.Marshal(updateReq)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/linked/sites", bytes.NewReader(body))
	lh.Update(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	// 验证更新
	sites, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Equal(t, 1, len(sites))
	assert.Equal(t, "Test Updated", sites[0].Name)
	assert.Equal(t, "http://test-updated", sites[0].URL)
}

func TestLinkedDelete(t *testing.T) {
	store := newLinkedTestStore(t)
	lh := &linkedHandler{store: store}

	// 创建
	id, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "ToDelete", URL: "http://todelete"})
	require.NoError(t, err)

	// DELETE
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/linked/sites?id=%d", id), nil)
	lh.Delete(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	// 验证删除
	sites, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Equal(t, 0, len(sites))
}

// TestLinkedRegionRoundTrip 验证合法 region 经 Create 落库并在 List 原样返回。
func TestLinkedRegionRoundTrip(t *testing.T) {
	store := newLinkedTestStore(t)
	lh := &linkedHandler{store: store}

	body, err := json.Marshal(datasourcestore.LinkedSite{Name: "东京站", URL: "https://tk.example", Region: "东京"})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)

	sites, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Equal(t, 1, len(sites))
	assert.Equal(t, "东京", sites[0].Region)
}

// TestLinkedRegionValidation 覆盖 region 白名单：非法值 400、空值放行。
func TestLinkedRegionValidation(t *testing.T) {
	lh := &linkedHandler{store: newLinkedTestStore(t)}

	// 非法 region 必须 400
	bad, err := json.Marshal(datasourcestore.LinkedSite{Name: "X", URL: "https://x", Region: "上海"})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(bad)))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 空 region 合法（历史数据/未标注）
	ok, err := json.Marshal(datasourcestore.LinkedSite{Name: "Y", URL: "https://y"})
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(ok)))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestLinkedCreateAutoIcon(t *testing.T) {
	store := newLinkedTestStore(t)
	lh := &linkedHandler{store: store}

	// icon 留空 + 名称含地域关键词 → 自动生成
	body, err := json.Marshal(datasourcestore.LinkedSite{
		Name: "新加坡号池", URL: "http://sg/dashboard", Icon: "", Enabled: true, Sort: 1,
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)

	list, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "🇸🇬", list[0].Icon) // 号池但地域先命中
	assert.True(t, list[0].Enabled)
}

func TestLinkedCreateKeepsExplicitIcon(t *testing.T) {
	store := newLinkedTestStore(t)
	lh := &linkedHandler{store: store}
	body, err := json.Marshal(datasourcestore.LinkedSite{
		Name: "任意", URL: "http://x", Icon: "🎯", Enabled: true,
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)
	list, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "🎯", list[0].Icon) // 已有 icon 不覆盖
}

func TestNormalizeCategory(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "linked", true},
		{"linked", "linked", true},
		{"ops", "ops", true},
		{" ops ", "ops", true},
		{"bogus", "", false},
	}
	for _, c := range cases {
		got, ok := normalizeCategory(c.in)
		assert.Equal(t, c.ok, ok, "in=%q", c.in)
		if c.ok {
			assert.Equal(t, c.want, got, "in=%q", c.in)
		}
	}
}

func TestLinkedListCategoryDefault(t *testing.T) {
	got, ok := normalizeCategory("")
	require.True(t, ok)
	assert.Equal(t, "linked", got)
}

// purpose 列已废弃（监控站点迁至 ds_monitor_sites），API 不再接收它。
// 但存量库里的标注是 MigrateMonitorSitesFromLinked 的唯一数据源，必须扛过
// 一次普通的站点编辑——用户在升级前改过一次名字就丢掉迁移源是真实的数据损失。
func TestLinkedUpdateDoesNotWipeLegacyPurpose(t *testing.T) {
	store := newLinkedTestStore(t)
	lh := &linkedHandler{store: store}

	id, err := store.CreateLinked(datasourcestore.LinkedSite{
		Name: "模型智力测评", URL: "https://cctest.example", Enabled: true,
		Category: "linked", Purpose: "model_intel",
	})
	require.NoError(t, err)

	// 模拟用户在关联系统页改了个名字（请求体里没有 purpose 字段——它已不在 JSON 契约里）。
	body, err := json.Marshal(map[string]any{
		"id": id, "name": "智力测评（新）", "url": "https://cctest.example",
		"enabled": true, "category": "linked",
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Update(rec, httptest.NewRequest(http.MethodPut, "/api/linked/sites", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)

	got, found, err := store.GetLinked(id)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "智力测评（新）", got.Name)
	assert.Equal(t, "model_intel", got.Purpose, "编辑站点不得清掉存量用途标注")
}

// purpose 不再出现在 API 响应体里：它是内部迁移字段，暴露出去会诱使前端重新依赖它。
func TestLinkedListOmitsPurposeFromJSON(t *testing.T) {
	store := newLinkedTestStore(t)
	lh := &linkedHandler{store: store}
	_, err := store.CreateLinked(datasourcestore.LinkedSite{
		Name: "测评站", URL: "https://t.example", Enabled: true,
		Category: "linked", Purpose: "model_intel",
	})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	lh.List(rec, httptest.NewRequest(http.MethodGet, "/api/linked/sites", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "model_intel")
	assert.NotContains(t, rec.Body.String(), "purpose")
}
