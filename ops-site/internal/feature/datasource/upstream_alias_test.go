package datasource

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newAliasStore 建一个独立内存库（不共享 cache），避免与其他用例互相污染 targets。
func newAliasStore(t *testing.T) *datasourcestore.Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, datasourcestore.ApplyMigrations(db))
	s, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

// aliasListView 是别名用例关心的列表字段子集。
type aliasListView struct {
	Targets []struct {
		Name          string `json:"name"`
		Alias         string `json:"alias"`
		BaseURLMasked string `json:"base_url_masked"`
		SiteType      string `json:"site_type"`
		RPAAdapter    string `json:"rpa_adapter"`
	} `json:"targets"`
}

// listAliasView 调 List 并解析响应；monitor=true 时带 view=monitor 查询参数。
func listAliasView(t *testing.T, uh *upstreamHandler, monitor bool) aliasListView {
	t.Helper()
	url := "/api/upstream/targets"
	if monitor {
		url += "?view=monitor"
	}
	rec := httptest.NewRecorder()
	uh.List(rec, httptest.NewRequest(http.MethodGet, url, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var resp aliasListView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return resp
}

func newAliasHandler(t *testing.T) *upstreamHandler {
	t.Helper()
	return newUpstreamHandler(newAliasStore(t),
		func(context.Context, string, string, int64) (float64, error) { return 0, nil })
}

// TestListMonitorViewUsesAlias 是本功能的核心契约：监控页视图只露别名，
// 真实站点名不出现在响应里；登记页视图相反（真实名 + 别名独立字段）。
func TestListMonitorViewUsesAlias(t *testing.T) {
	uh := newAliasHandler(t)
	body := strings.NewReader(`{"name":"供应商甲-真实","base_url":"https://real.example.com","sk":"sk-x","alias":"渠道A","enabled":true}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusOK, rec.Code)

	mon := listAliasView(t, uh, true)
	require.Len(t, mon.Targets, 1)
	assert.Equal(t, "渠道A", mon.Targets[0].Name)
	assert.Empty(t, mon.Targets[0].Alias, "监控页不下发别名原文（名称已是别名）")

	reg := listAliasView(t, uh, false)
	require.Len(t, reg.Targets, 1)
	assert.Equal(t, "供应商甲-真实", reg.Targets[0].Name)
	assert.Equal(t, "渠道A", reg.Targets[0].Alias)
}

// TestListMonitorViewFallsBackToRealName 未设别名时监控页仍显示真实站点名。
func TestListMonitorViewFallsBackToRealName(t *testing.T) {
	uh := newAliasHandler(t)
	body := strings.NewReader(`{"name":"无别名站","base_url":"https://plain.example.com","sk":"sk-x","enabled":true}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusOK, rec.Code)

	mon := listAliasView(t, uh, true)
	require.Len(t, mon.Targets, 1)
	assert.Equal(t, "无别名站", mon.Targets[0].Name)
}

// TestListMonitorViewExcludesDisabledTargets 锁定余额监控页只展示启用中的站点；
// 登记页仍需保留已停用站点，供运维人员重新启用。
func TestListMonitorViewExcludesDisabledTargets(t *testing.T) {
	store := newAliasStore(t)
	uh := newUpstreamHandler(store,
		func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	ctx := context.Background()

	_, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "启用站点", BaseURL: "https://enabled.example.com", SK: "sk-enabled", Enabled: true,
	})
	require.NoError(t, err)
	_, err = store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "已停用站点", BaseURL: "https://disabled.example.com", SK: "sk-disabled", Enabled: false,
	})
	require.NoError(t, err)

	monitor := listAliasView(t, uh, true)
	require.Len(t, monitor.Targets, 1)
	assert.Equal(t, "启用站点", monitor.Targets[0].Name)

	registry := listAliasView(t, uh, false)
	require.Len(t, registry.Targets, 2)
}

// TestListMonitorViewMasksRPAPath 验证 RPA 站点余额页全路径在监控页被打码，
// 登记页仍明文（供编辑核对）；适配器名两处都明文（不敏感，展开面板需要）。
func TestListMonitorViewMasksRPAPath(t *testing.T) {
	uh := newAliasHandler(t)
	adapters := rpaAdapterNames()
	require.NotEmpty(t, adapters, "需要至少一个内置 RPA 适配器")
	adapter := adapters[0]
	rpaPath := "https://vendor.example.com/console/billing/balance"
	body := strings.NewReader(`{"name":"rpa站","base_url":"` + rpaPath +
		`","sk":"` + adapter + `","site_type":"rpa","enabled":true}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusOK, rec.Code)

	monRec := httptest.NewRecorder()
	uh.List(monRec, httptest.NewRequest(http.MethodGet, "/api/upstream/targets?view=monitor", nil))
	require.Equal(t, http.StatusOK, monRec.Code)
	assert.NotContains(t, monRec.Body.String(), "vendor.example.com", "监控页不得下发 RPA 站点主机名")
	assert.NotContains(t, monRec.Body.String(), "/console/billing", "监控页不得下发 RPA 站点路径")

	var mon aliasListView
	require.NoError(t, json.Unmarshal(monRec.Body.Bytes(), &mon))
	require.Len(t, mon.Targets, 1)
	assert.Equal(t, maskBaseURL(rpaPath), mon.Targets[0].BaseURLMasked)
	assert.Equal(t, adapter, mon.Targets[0].RPAAdapter)

	reg := listAliasView(t, uh, false)
	require.Len(t, reg.Targets, 1)
	assert.Equal(t, rpaPath, reg.Targets[0].BaseURLMasked, "登记页保留明文便于编辑核对")
	assert.Equal(t, adapter, reg.Targets[0].RPAAdapter)
}

// TestUpdateOmittedAliasKeepsValue 验证局部更新（如只切启用开关，请求体不带 alias）
// 不会把已设别名清空；显式传空串才清除。
func TestUpdateOmittedAliasKeepsValue(t *testing.T) {
	store := newAliasStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	ctx := context.Background()
	alias := "渠道A"
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "供应商甲", BaseURL: "https://a.example.com", SK: "sk-a", Enabled: true, Alias: &alias,
	})
	require.NoError(t, err)

	// 不带 alias 字段的局部更新（模拟列表页启用开关）。
	req := httptest.NewRequest(http.MethodPut, "/api/upstream/targets/1",
		strings.NewReader(`{"name":"供应商甲","base_url":"","sk":"","enabled":false}`))
	req.SetPathValue("id", "1")
	rec := httptest.NewRecorder()
	uh.Update(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	got, err := store.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "渠道A", got.AliasOrEmpty())
	assert.False(t, got.Enabled, "开关本身应已生效")

	// 显式空串 = 清除。
	req2 := httptest.NewRequest(http.MethodPut, "/api/upstream/targets/1",
		strings.NewReader(`{"name":"供应商甲","base_url":"","sk":"","enabled":false,"alias":""}`))
	req2.SetPathValue("id", "1")
	rec2 := httptest.NewRecorder()
	uh.Update(rec2, req2)
	require.Equal(t, http.StatusOK, rec2.Code)

	got2, err := store.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "", got2.AliasOrEmpty())
}

// TestTrendUsesAlias 验证趋势接口（仅监控页调用）名称也走别名脱敏。
func TestTrendUsesAlias(t *testing.T) {
	store := newAliasStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	alias := "渠道A"
	id, err := store.CreateUpstream(context.Background(), datasourcestore.UpstreamTarget{
		Name: "供应商甲-真实", BaseURL: "https://a.example.com", SK: "sk-a", Enabled: true, Alias: &alias,
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/api/upstream/targets/1/trend", nil)
	req.SetPathValue("id", "1")
	rec := httptest.NewRecorder()
	uh.Trend(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "供应商甲-真实")

	var resp struct {
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "渠道A", resp.Name)
	_ = id
}

// captureNotify 记录发出的钉钉文案，供断言脱敏。
type captureNotify struct{ msgs []string }

func (c *captureNotify) Send(_ context.Context, md string) error {
	c.msgs = append(c.msgs, md)
	return nil
}

// TestBalanceAlertUsesAlias 验证余额告警的钉钉文案用别名，不泄露真实供应商名。
func TestBalanceAlertUsesAlias(t *testing.T) {
	store := newAliasStore(t)
	ctx := context.Background()
	alias := "渠道A"
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "供应商甲-真实", BaseURL: "https://a.example.com", SK: "sk-a", Enabled: true, Alias: &alias,
	})
	require.NoError(t, err)
	require.NoError(t, store.UpsertMonitorConfig(ctx, datasourcestore.MonitorConfig{TargetID: id, Threshold: 10}))

	notes := &captureNotify{}
	clock := int64(1000)
	bal := 3.0
	j := pollAt(t, store, notes, &bal, &clock)
	j.PollByID(ctx, id)

	require.Len(t, notes.msgs, 1, "余额跌破阈值应发一条告警")
	assert.Contains(t, notes.msgs[0], "渠道A")
	assert.NotContains(t, notes.msgs[0], "供应商甲-真实")
}

// TestQueryFailedAlertUsesAlias 验证采集失败告警同样脱敏（需先有过一次成功采集）。
func TestQueryFailedAlertUsesAlias(t *testing.T) {
	store := newAliasStore(t)
	ctx := context.Background()
	alias := "渠道A"
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "供应商甲-真实", BaseURL: "https://a.example.com", SK: "sk-a", Enabled: true, Alias: &alias,
	})
	require.NoError(t, err)
	// 先写一条成功历史，让通用失败告警条件成立（从未成功的新站不报失败）。
	require.NoError(t, store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{
		TargetID: id, Balance: 100, OK: true, CheckedAt: 900,
	}))

	notes := &captureNotify{}
	clock := int64(1000)
	g := newAlertGate(store, nil)
	g.now = func() int64 { return clock }
	j := &PollJob{store: store, notify: notes, gate: g,
		now: func() int64 { return clock },
		queryFn: func(context.Context, string, string, int64) (float64, error) {
			return 0, assert.AnError
		}}
	j.PollByID(ctx, id)

	require.Len(t, notes.msgs, 1)
	assert.Contains(t, notes.msgs[0], "渠道A")
	assert.NotContains(t, notes.msgs[0], "供应商甲-真实")
}

// TestDisplayName 别名优先、留空回退真实名的取值规则。
func TestDisplayName(t *testing.T) {
	empty := ""
	alias := "渠道A"
	cases := []struct {
		name  string
		given datasourcestore.UpstreamTarget
		want  string
	}{
		{name: "别名非空用别名", given: datasourcestore.UpstreamTarget{Name: "真实", Alias: &alias}, want: "渠道A"},
		{name: "别名空串回退真实名", given: datasourcestore.UpstreamTarget{Name: "真实", Alias: &empty}, want: "真实"},
		{name: "别名 nil 回退真实名", given: datasourcestore.UpstreamTarget{Name: "真实"}, want: "真实"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, displayName(c.given))
		})
	}
}
