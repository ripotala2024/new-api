package datasource

import (
	"bytes"
	"context"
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

func TestLinkedHandler_PortalListFiltersBySitePermAndManageIsolatesCategories(t *testing.T) {
	store := newLinkedTestStore(t)
	id1, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "灵妙", URL: "https://lm.example", Category: "linked", Enabled: true})
	require.NoError(t, err)
	_, err = store.CreateLinked(datasourcestore.LinkedSite{Name: "智源", URL: "https://zy.example", Category: "linked", Enabled: true})
	require.NoError(t, err)
	opsID, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "主站运维中心", URL: "https://ops.example", Category: "ops", Enabled: true})
	require.NoError(t, err)

	lh := newLinkedHandler(store)
	// 仅授 linked-site:id1 访问权 + datasource-linked 写权（无 datasource-ops 权）
	lh.withPerm(func(_ *http.Request, permID, required string) bool {
		if permID == sitePermForCategory("linked", id1) {
			return true
		}
		if permID == "datasource-linked" {
			return true
		}
		return false
	})

	// 门户视角仅返回已授权的站点 id1，不泄露另一关联站点
	rec := httptest.NewRecorder()
	lh.List(rec, httptest.NewRequest(http.MethodGet, "/api/linked/sites?category=linked", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var portalResp struct {
		Sites []datasourcestore.LinkedSite `json:"sites"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &portalResp))
	require.Len(t, portalResp.Sites, 1)
	assert.Equal(t, id1, portalResp.Sites[0].ID)

	// 管理视角 scope=manage 对有 datasource-linked 权限者返回全部 2 个 linked 站点
	recManage := httptest.NewRecorder()
	lh.List(recManage, httptest.NewRequest(http.MethodGet, "/api/linked/sites?category=linked&scope=manage", nil))
	require.Equal(t, http.StatusOK, recManage.Code)
	var manageResp struct {
		Sites []datasourcestore.LinkedSite `json:"sites"`
	}
	require.NoError(t, json.Unmarshal(recManage.Body.Bytes(), &manageResp))
	require.Len(t, manageResp.Sites, 2)

	// 无 datasource-ops 权限：manage 读 ops 403，新增/更新/删除 ops 均 403
	recOpsList := httptest.NewRecorder()
	lh.List(recOpsList, httptest.NewRequest(http.MethodGet, "/api/linked/sites?category=ops&scope=manage", nil))
	assert.Equal(t, http.StatusForbidden, recOpsList.Code)

	createOpsBody, _ := json.Marshal(datasourcestore.LinkedSite{Name: "非法运维站", URL: "https://bad.example", Category: "ops", Enabled: true})
	recOpsCreate := httptest.NewRecorder()
	lh.Create(recOpsCreate, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(createOpsBody)))
	assert.Equal(t, http.StatusForbidden, recOpsCreate.Code)

	recOpsDel := httptest.NewRecorder()
	lh.Delete(recOpsDel, httptest.NewRequest(http.MethodDelete, "/api/linked/sites?id="+strconv.FormatInt(opsID, 10), nil))
	assert.Equal(t, http.StatusForbidden, recOpsDel.Code)
}

func TestUpstreamHandler_MonitorOnlyEnforcesMaskingAndBlocksArbitraryProbe(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) {
		return 88.5, nil
	})
	id, err := store.CreateUpstream(context.Background(), datasourcestore.UpstreamTarget{
		Name: "secret-upstream", BaseURL: "https://secret.vendor.internal:8443", SK: "sk-live-secret-99999", Threshold: 10, Enabled: true,
	})
	require.NoError(t, err)

	// 仅授 datasource-monitor(write)，无 datasource-upstream 权限
	uh.withPerm(func(_ *http.Request, permID, _ string) bool {
		return permID == "datasource-monitor"
	})

	// List 强制脱敏（即便不传 view=monitor）
	listRec := httptest.NewRecorder()
	uh.List(listRec, httptest.NewRequest(http.MethodGet, "/api/upstream/targets", nil))
	require.Equal(t, http.StatusOK, listRec.Code)
	assert.NotContains(t, listRec.Body.String(), "secret.vendor.internal")
	assert.NotContains(t, listRec.Body.String(), "sk-live-secret-99999")

	// TestConn 禁止自定义 URL / SK 探测
	badRec := httptest.NewRecorder()
	uh.TestConn(badRec, httptest.NewRequest(http.MethodPost, "/api/upstream/test-connection",
		strings.NewReader(`{"id":`+strconv.FormatInt(id, 10)+`,"base_url":"http://169.254.169.254","sk":"x"}`)))
	assert.Equal(t, http.StatusForbidden, badRec.Code)

	// 仅传已登记 id 允许刷新，且响应中 base_url 被打码
	okRec := httptest.NewRecorder()
	uh.TestConn(okRec, httptest.NewRequest(http.MethodPost, "/api/upstream/test-connection",
		strings.NewReader(`{"id":`+strconv.FormatInt(id, 10)+`}`)))
	require.Equal(t, http.StatusOK, okRec.Code)
	assert.NotContains(t, okRec.Body.String(), "secret.vendor.internal")
	assert.Contains(t, okRec.Body.String(), "88.5")
}
