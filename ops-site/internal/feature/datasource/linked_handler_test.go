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

// TestLinkedPurposeRoundTrip 验证 purpose（用途标记）可写入并读回。
//
// 用途标记的存在意义：移动端「监控」tab 需要定位「模型智力监控」与「可用性监控」
// 两个外站。此前靠站点名关键词（cctest/测评/智力）猜，名称一改就失配——而名称是
// 给人看的、随时会改，不该承担功能寻址职责。
func TestLinkedPurposeRoundTrip(t *testing.T) {
	store := newLinkedTestStore(t)
	lh := &linkedHandler{store: store}

	body, err := json.Marshal(datasourcestore.LinkedSite{
		Name: "模型测评站", URL: "https://cctest.example", Purpose: datasourcestore.PurposeModelIntel,
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)

	sites, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Equal(t, 1, len(sites))
	assert.Equal(t, datasourcestore.PurposeModelIntel, sites[0].Purpose)
}

// TestLinkedPurposeValidation 覆盖 purpose 白名单：非法值 400、空值放行（绝大多数站点无用途）。
func TestLinkedPurposeValidation(t *testing.T) {
	lh := &linkedHandler{store: newLinkedTestStore(t)}

	bad, err := json.Marshal(datasourcestore.LinkedSite{Name: "X", URL: "https://x", Purpose: "随便写的"})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(bad)))
	assert.Equal(t, http.StatusBadRequest, rec.Code, "非法 purpose 必须 400")

	ok, err := json.Marshal(datasourcestore.LinkedSite{Name: "Y", URL: "https://y"})
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(ok)))
	assert.Equal(t, http.StatusOK, rec.Code, "空 purpose 合法——绝大多数站点不承担任何用途")
}

// TestLinkedPurposeUpdatePreserved 验证 PUT 能改 purpose，且不会被静默丢弃。
// 这条防的是「只在 Create 路径接了新字段、Update 路径忘了」这类半截改动。
func TestLinkedPurposeUpdatePreserved(t *testing.T) {
	store := newLinkedTestStore(t)
	lh := &linkedHandler{store: store}

	id, err := store.CreateLinked(datasourcestore.LinkedSite{
		Name: "测评站", URL: "https://t.example", Enabled: true, Category: "linked",
	})
	require.NoError(t, err)

	body, err := json.Marshal(datasourcestore.LinkedSite{
		ID: id, Name: "测评站", URL: "https://t.example",
		Enabled: true, Category: "linked", Purpose: datasourcestore.PurposeAvailability,
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Update(rec, httptest.NewRequest(http.MethodPut, "/api/linked/sites", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)

	got, found, err := store.GetLinked(id)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, datasourcestore.PurposeAvailability, got.Purpose)
}

// TestLinkedPurposeOnlyForLinkedCategory 验证用途标记只对 category=linked 有意义。
// ops（运维系统）不参与移动端监控 tab 的寻址，给它标用途是配置错误。
func TestLinkedPurposeOnlyForLinkedCategory(t *testing.T) {
	lh := &linkedHandler{store: newLinkedTestStore(t)}

	body, err := json.Marshal(datasourcestore.LinkedSite{
		Name: "运维站", URL: "https://ops.example",
		Category: "ops", Purpose: datasourcestore.PurposeModelIntel,
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(body)))
	assert.Equal(t, http.StatusBadRequest, rec.Code, "ops 分类不得标用途")
}
