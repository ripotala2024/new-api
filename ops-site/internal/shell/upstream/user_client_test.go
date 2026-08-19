package upstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUserList_PathAndFieldMapping 锁住官方端点路径、分页参数与字段映射。
// 字段名映射错会让整张看板余额显示为 0，属静默失效，必须由测试覆盖。
func TestUserList_PathAndFieldMapping(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		_, _ = w.Write([]byte(`{"success":true,"data":{"total":2,"items":[
			{"id":7,"username":"alice","display_name":"Alice","role":1,"status":1,
			 "email":"a@x.com","group":"vip","quota":1500000,"used_quota":500000,
			 "request_count":42,"remark":"vip 客户","created_at":1700000000,"last_login_at":1700009999}
		]}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk-cn", 1, srv.Client())
	rows, total, err := c.UserList(context.Background(), 2, 50)
	require.NoError(t, err)

	assert.Equal(t, "/api/user/", gotPath, "必须走官方 REST 端点")
	assert.Contains(t, gotQuery, "p=2")
	assert.Contains(t, gotQuery, "page_size=50")
	assert.Equal(t, int64(2), total)

	require.Len(t, rows, 1)
	u := rows[0]
	assert.Equal(t, int64(7), u.ID)
	assert.Equal(t, "alice", u.Username)
	assert.Equal(t, "Alice", u.DisplayName)
	assert.Equal(t, 1, u.Role)
	assert.Equal(t, 1, u.Status)
	assert.Equal(t, "a@x.com", u.Email)
	assert.Equal(t, "vip", u.Group)
	assert.Equal(t, int64(1500000), u.Quota)
	assert.Equal(t, int64(500000), u.UsedQuota)
	assert.Equal(t, int64(42), u.RequestCount)
	assert.Equal(t, "vip 客户", u.Remark)
	assert.Equal(t, int64(1700000000), u.CreatedAt)
	assert.Equal(t, int64(1700009999), u.LastLoginAt)
}

// TestUserList_NormalizesPaging page<=0 归 1，pageSize 超上限收敛到 100（主站硬 cap）。
func TestUserList_NormalizesPaging(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"success":true,"data":{"total":0,"items":[]}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	_, _, err := c.UserList(context.Background(), 0, 9999)
	require.NoError(t, err)
	assert.Contains(t, gotQuery, "p=1")
	assert.Contains(t, gotQuery, "page_size=100")
}

// TestUserSearch_OmitsZeroRoleAndStatus role/status 为 0 时必须省略参数。
// 主站用 c.Query("role")!="" 判断是否过滤，传 role=0 会被当成「角色 0」而查空，
// 让页面看起来一个用户都没有。
func TestUserSearch_OmitsZeroRoleAndStatus(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		_, _ = w.Write([]byte(`{"success":true,"data":{"total":0,"items":[]}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	_, _, err := c.UserSearch(context.Background(), UserFilter{Keyword: "ali"}, 1, 20)
	require.NoError(t, err)

	assert.Equal(t, "/api/user/search", gotPath)
	assert.Contains(t, gotQuery, "keyword=ali")
	assert.NotContains(t, gotQuery, "role=", "role=0 必须省略")
	assert.NotContains(t, gotQuery, "status=", "status=0 必须省略")
	assert.NotContains(t, gotQuery, "group=", "空 group 不应发出")
}

// TestUserSearch_EncodesNonZeroFilters 非零过滤条件应完整编码，含中文分组名。
func TestUserSearch_EncodesNonZeroFilters(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Encode()
		_, _ = w.Write([]byte(`{"success":true,"data":{"total":0,"items":[]}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	_, _, err := c.UserSearch(context.Background(),
		UserFilter{Keyword: "a b", Group: "内部组", Role: 10, Status: 2}, 1, 20)
	require.NoError(t, err)

	assert.Contains(t, gotQuery, "role=10")
	assert.Contains(t, gotQuery, "status=2")
	assert.Contains(t, gotQuery, "keyword=a+b")
	assert.Contains(t, gotQuery, "group=%E5%86%85%E9%83%A8%E7%BB%84")
}

// TestUserList_UnauthorizedMapsToUpstreamError 401 必须归一为结构化错误，
// 让页面能提示「SK 权限不足」而不是抛裸 HTTP 状态。
func TestUserList_UnauthorizedMapsToUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"success":false,"message":"无权限"}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	_, _, err := c.UserList(context.Background(), 1, 10)
	require.Error(t, err)
	ue, ok := err.(*UpstreamError)
	require.True(t, ok, "应返回 *UpstreamError，实际 %T", err)
	assert.Equal(t, "unauthorized", ue.Code)
	assert.Equal(t, "cn", ue.Station)
}

// TestUserList_SuccessFalseIsError 主站 success=false 时不得当成空结果静默通过。
func TestUserList_SuccessFalseIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"message":"db down"}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	_, _, err := c.UserList(context.Background(), 1, 10)
	require.Error(t, err)
	ue, ok := err.(*UpstreamError)
	require.True(t, ok)
	assert.Equal(t, "upstream_error", ue.Code)
	assert.Contains(t, ue.Msg, "db down")
}
