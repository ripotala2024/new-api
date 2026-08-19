package upstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogBatchInsert_PostsAuthPathAndFields(t *testing.T) {
	var gotPath, gotAuth, gotUID, gotMethod string
	var payload struct {
		Logs []map[string]any `json:"logs"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		gotAuth = r.Header.Get("Authorization")
		gotUID = r.Header.Get("New-Api-User")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &payload)
		_, _ = w.Write([]byte(`{"success":true,"data":{"inserted":2,"skipped":1}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk-root", 9, srv.Client())
	inserted, skipped, err := c.LogBatchInsert(context.Background(), []LogRow{
		{ID: 501, UserID: 7, CreatedAt: 1700000000, Type: 2, Username: "alice", ModelName: "gpt-4o",
			Quota: 120, ChannelID: 42, RequestID: "req-a", Site: "zy-cn"},
		{ID: 502, UserID: 8, CreatedAt: 1700000001, Type: 2, RequestID: "req-b", Site: "zy-cn"},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, inserted)
	assert.Equal(t, 1, skipped)

	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/api/log/batch", gotPath)
	assert.Equal(t, "Bearer sk-root", gotAuth)
	assert.Equal(t, "9", gotUID)

	require.Len(t, payload.Logs, 2)
	first := payload.Logs[0]
	// source_id 取源站主键，是目标站的首选幂等键。
	assert.EqualValues(t, 501, first["source_id"])
	// channel_id 在官方 JSON 里的键名是 channel，键名错了目标站会把渠道记成 0。
	assert.EqualValues(t, 42, first["channel"])
	assert.EqualValues(t, 7, first["user_id"])
	assert.Equal(t, "req-a", first["request_id"])
	assert.Equal(t, "zy-cn", first["site"])
	assert.Equal(t, "alice", first["username"])
	// id 不得投递：目标库自增，源站主键无意义。
	assert.NotContains(t, first, "id")
	// channel_name 是主站只读投影列，投递会被忽略且易误导，不应出现。
	assert.NotContains(t, first, "channel_name")
}

// 源站 ID 为展示序号（ClickHouse 日志库）时不得投递 source_id：
// 该值是按页重排的连续序号，跨页会碰撞并让目标站误吞不相关的日志。
func TestLogBatchInsert_OmitsDisplayOnlyID(t *testing.T) {
	var payload struct {
		Logs []map[string]any `json:"logs"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &payload)
		_, _ = w.Write([]byte(`{"success":true,"data":{"inserted":1,"skipped":0}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk-root", 1, srv.Client())
	_, _, err := c.LogBatchInsert(context.Background(), []LogRow{
		{ID: 1, IDIsDisplayOnly: true, CreatedAt: 1700000000, Type: 2,
			RequestID: "req-ch", Site: "zy-cn"},
	})
	require.NoError(t, err)

	require.Len(t, payload.Logs, 1)
	// omitempty 使 source_id=0 不出现在 JSON 里，目标站据此回落 request_id 去重。
	assert.NotContains(t, payload.Logs[0], "source_id")
	assert.Equal(t, "req-ch", payload.Logs[0]["request_id"])
}

func TestLogBatchInsert_EmptyRowsSkipsRequest(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		_, _ = w.Write([]byte(`{"success":true,"data":{"inserted":0,"skipped":0}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk-root", 1, srv.Client())
	inserted, skipped, err := c.LogBatchInsert(context.Background(), nil)
	require.NoError(t, err)
	assert.Zero(t, inserted)
	assert.Zero(t, skipped)
	assert.False(t, called, "空批次不应发起 HTTP 请求")
}

// success=false 必须转成错误，否则同步侧会把失败当成功并推进游标造成丢数据。
func TestLogBatchInsert_SuccessFalseIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"message":"site is required for archived log"}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk-root", 1, srv.Client())
	_, _, err := c.LogBatchInsert(context.Background(), []LogRow{{RequestID: "r", Site: ""}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "site is required")
}

func TestLogBatchInsert_UnauthorizedMapsToUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"success":false,"message":"无权进行此操作"}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk-bad", 1, srv.Client())
	_, _, err := c.LogBatchInsert(context.Background(), []LogRow{{RequestID: "r", Site: "zy-cn"}})
	require.Error(t, err)
	var ue *UpstreamError
	require.ErrorAs(t, err, &ue)
	assert.Equal(t, "cn", ue.Station)
}

// LogList 需解析 site 与 user_id：两者都是同步链路的必需字段，
// site 参与幂等键，user_id 决定日志归属。
func TestLogList_ParsesSiteAndUserID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"total":1,"items":[
			{"id":5,"type":2,"created_at":1700000000,"user_id":77,
			 "request_id":"req-x","site":"zy-cn","model_name":"gpt-4o"}]}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk-x", 1, srv.Client())
	rows, total, err := c.LogList(context.Background(), LogFilter{}, 1, 100)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 77, rows[0].UserID)
	assert.Equal(t, "zy-cn", rows[0].Site)
}
