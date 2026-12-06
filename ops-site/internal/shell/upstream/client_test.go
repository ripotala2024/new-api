package upstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// TestSQLQueryPostsRawSQL 验证 SQLQuery 把裸 SQL POST 到 /api/sql/query。
func TestSQLQueryPostsRawSQL(t *testing.T) {
	var gotPath, gotBody string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"success":true,"data":{"columns":["id"],"rows":[[1]],"row_count":1}}`))
	}))
	defer ts.Close()
	c := NewClient("cn", ts.URL, "sk-x", 1, ts.Client())
	res, err := c.SQLQuery(context.Background(), "SELECT id FROM users", 100)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/sql/query" {
		t.Errorf("path=%q", gotPath)
	}
	if !strings.Contains(gotBody, `"sql"`) || !strings.Contains(gotBody, `"max_rows"`) {
		t.Errorf("body=%q 缺 sql/max_rows", gotBody)
	}
	if res.RowCount != 1 {
		t.Errorf("rowCount=%d", res.RowCount)
	}
}

func TestClient_SQLExec_SendsAuthAndParsesResult(t *testing.T) {
	var gotAuth, gotUID, gotName string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotUID = r.Header.Get("New-Api-User")
		var body struct {
			Name   string         `json:"name"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotName = body.Name
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"columns":["id"],"rows":[[1]]}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk-cn", 7, srv.Client())
	res, err := c.SQLExec(context.Background(), "channels_list_all", map[string]any{"x": 1})
	if err != nil {
		t.Fatalf("SQLExec: %v", err)
	}
	if gotAuth != "Bearer sk-cn" || gotUID != "7" || gotName != "channels_list_all" {
		t.Fatalf("auth=%q uid=%q name=%q", gotAuth, gotUID, gotName)
	}
	if len(res.Columns) != 1 || len(res.Rows) != 1 {
		t.Fatalf("result = %+v", res)
	}
}

func TestClient_SQLExec_401ToUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"success":false,"message":"invalid token"}`))
	}))
	defer srv.Close()
	c := NewClient("cn", srv.URL, "bad", 1, srv.Client())
	_, err := c.SQLExec(context.Background(), "x", nil)
	ue, ok := err.(*UpstreamError)
	if !ok || ue.Code != "unauthorized" || ue.Station != "cn" {
		t.Fatalf("err = %#v", err)
	}
}

// TestClient_ErrorLogList_TypeAndPagination 验证 ErrorLogList 走 GET /api/log/?type=5，
// 分页抹平到 limit，并正确映射 channel(json)→ChannelID、other 等字段。
func TestClient_ErrorLogList_TypeAndPagination(t *testing.T) {
	var gotType, gotChannel, gotStart []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		gotType = append(gotType, q.Get("type"))
		gotChannel = append(gotChannel, q.Get("channel"))
		gotStart = append(gotStart, q.Get("start_timestamp"))
		p := q.Get("p")
		w.Header().Set("Content-Type", "application/json")
		switch p {
		case "1":
			// 满页 100 → 触发翻页
			items := make([]string, 0, 100)
			for i := 1; i <= 100; i++ {
				items = append(items, `{"id":`+strconv.Itoa(i)+`,"channel":42,"model_name":"m","content":"e","other":"{}"}`)
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"items":[` + strings.Join(items, ",") + `]}}`))
		default: // p=2：不足一页 → 停止
			_, _ = w.Write([]byte(`{"success":true,"data":{"items":[{"id":101,"channel":42,"channel_name":"cn","username":"u","model_name":"m","content":"e","other":"{\"status_code\":429}"}]}}`))
		}
	}))
	defer srv.Close()
	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	rows, err := c.ErrorLogList(context.Background(), 42, 1700000000, 150)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 101 {
		t.Fatalf("want 101 rows（两页 100+1）, got %d", len(rows))
	}
	// 全部请求都必须带 type=5、channel=42、start_timestamp=1700000000
	for i := range gotType {
		if gotType[i] != "5" || gotChannel[i] != "42" || gotStart[i] != "1700000000" {
			t.Fatalf("page %d 参数错误: type=%s channel=%s start=%s", i+1, gotType[i], gotChannel[i], gotStart[i])
		}
	}
	last := rows[100]
	if last.ID != 101 || last.ChannelID != 42 || last.ChannelName != "cn" || last.Username != "u" || last.Other != `{"status_code":429}` {
		t.Fatalf("字段映射错误: %+v", last)
	}
}

func TestClient_ChannelStatusUsesDedicatedOperation(t *testing.T) {
	for _, tc := range []struct{status int; change func(*Client) error}{
		{2, func(c *Client)error{return c.DisableChannel(context.Background(),42)}},
		{1, func(c *Client)error{return c.EnableChannel(context.Background(),42)}},
	} {
		calls:=0
		srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
			calls++
			if r.Method!=http.MethodPost||r.URL.Path!="/api/channel/42/status" {
				t.Errorf("wrong route: %s %s",r.Method,r.URL.Path)
			}
			var body map[string]int
			if json.NewDecoder(r.Body).Decode(&body)!=nil||len(body)!=1||body["status"]!=tc.status {
				t.Errorf("unexpected status body: %+v",body)
			}
			_,_=w.Write([]byte(`{"success":true,"data":true}`))
		}))
		c:=NewClient("cn",srv.URL,"fixture",1,srv.Client())
		err:=tc.change(c)
		srv.Close()
		if err!=nil||calls!=1 {t.Fatalf("status=%d err=%v calls=%d",tc.status,err,calls)}
	}
}

func TestClient_ChannelStatusNoopRequiresActualState(t *testing.T) {
	for _,tc:=range []struct{name,readBody string; ok bool}{
		{"already disabled",`{"success":true,"data":{"id":42,"status":2}}`,true},
		{"still enabled",`{"success":true,"data":{"id":42,"status":1}}`,false},
		{"wrong channel",`{"success":true,"data":{"id":41,"status":2}}`,false},
		{"missing channel",`{"success":false,"message":"not found"}`,false},
	} {
		t.Run(tc.name,func(t *testing.T){
			writes,reads:=0,0
			srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
				switch {
				case r.Method==http.MethodPost&&r.URL.Path=="/api/channel/42/status":
					writes++
					_,_=w.Write([]byte(`{"success":true,"data":false}`))
				case r.Method==http.MethodGet&&r.URL.Path=="/api/channel/42":
					reads++
					_,_=w.Write([]byte(tc.readBody))
				default:
					t.Error("unexpected fallback or write")
					w.WriteHeader(500)
				}
			}))
			defer srv.Close()
			c:=NewClient("cn",srv.URL,"fixture",1,srv.Client())
			err:=c.DisableChannel(context.Background(),42)
			if (err==nil)!=tc.ok||writes!=1||reads!=1{t.Fatalf("err=%v writes=%d reads=%d",err,writes,reads)}
		})
	}
}

func TestClient_ChannelStatusNeverFallsBackToSettings(t *testing.T) {
	for _,status:=range []int{200,403,404,307,500}{
		t.Run(strconv.Itoa(status),func(t *testing.T){
			calls:=0
			srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
				calls++
				if r.Method!=http.MethodPost||r.URL.Path!="/api/channel/42/status"{t.Error("unexpected fallback")}
				w.Header().Set("Location","/api/channel/")
				w.WriteHeader(status)
				_,_=w.Write([]byte(`{"success":true}`))
			}))
			defer srv.Close()
			c:=NewClient("cn",srv.URL,"fixture",1,srv.Client())
			if err:=c.DisableChannel(context.Background(),42);err==nil||calls!=1{t.Fatalf("err=%v calls=%d",err,calls)}
		})
	}
}

// TestClient_ChannelList_PaginatesUntilShortPage 验证 ChannelList 循环翻页抹平：
// 主站单页上限 100，两页（100+30）应合并为 130 条，且第一页满页后必须继续翻第二页。
func TestClient_ChannelList_PaginatesUntilShortPage(t *testing.T) {
	var gotPages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("p")
		gotPages = append(gotPages, p)
		w.Header().Set("Content-Type", "application/json")
		switch p {
		case "1":
			// 满页 100 条 → 触发继续翻页
			items := make([]string, 0, 100)
			for i := 1; i <= 100; i++ {
				items = append(items, `{"id":`+strconv.Itoa(i)+`,"name":"ch","status":1}`)
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"items":[` + strings.Join(items, ",") + `],"total":130}}`))
		case "2":
			// 不足一页 30 条 → 末页停止
			items := make([]string, 0, 30)
			for i := 101; i <= 130; i++ {
				items = append(items, `{"id":`+strconv.Itoa(i)+`,"name":"ch","status":1}`)
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"items":[` + strings.Join(items, ",") + `],"total":130}}`))
		default:
			t.Errorf("unexpected page p=%q（不该翻过末页）", p)
			_, _ = w.Write([]byte(`{"success":true,"data":{"items":[]}}`))
		}
	}))
	defer srv.Close()
	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	rows, err := c.ChannelList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 130 {
		t.Fatalf("want 130 channels（两页抹平）, got %d", len(rows))
	}
	if len(gotPages) != 2 || gotPages[0] != "1" || gotPages[1] != "2" {
		t.Fatalf("翻页序列错误: %v（应恰好 p=1,p=2）", gotPages)
	}
	if rows[0].ID != 1 || rows[129].ID != 130 {
		t.Fatalf("首尾渠道 id 错误: first=%d last=%d", rows[0].ID, rows[129].ID)
	}
}

// TestClient_ChannelList_SinglePage 验证不足一页时只请求一次。
func TestClient_ChannelList_SinglePage(t *testing.T) {
	var pages int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"items":[{"id":7,"name":"a","status":2,"base_url":"https://x","priority":5,"group":"default,vip"}],"total":1}}`))
	}))
	defer srv.Close()
	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	rows, err := c.ChannelList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if pages != 1 {
		t.Fatalf("请求了 %d 页，短页应只请求 1 次", pages)
	}
	if len(rows) != 1 || rows[0].ID != 7 || rows[0].Status != 2 || rows[0].BaseURL != "https://x" || rows[0].Priority != 5 || rows[0].Group != "default,vip" {
		t.Fatalf("字段解析错误: %+v", rows)
	}
}

// TestClient_DeleteLogs_SendsTargetTimestamp 验证 DeleteLogs 走 DELETE /api/log/ 带秒级 target_timestamp，返回删除行数。
func TestClient_DeleteLogs_SendsTargetTimestamp(t *testing.T) {
	var gotMethod, gotPath, gotTS string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		gotTS = r.URL.Query().Get("target_timestamp")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":88}`))
	}))
	defer srv.Close()
	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	n, err := c.DeleteLogs(context.Background(), 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodDelete || gotPath != "/api/log/" || gotTS != "1700000000" {
		t.Fatalf("method=%s path=%s ts=%s", gotMethod, gotPath, gotTS)
	}
	if n != 88 {
		t.Fatalf("deleted=%d, want 88", n)
	}
}

// TestLogListEncodesNonZeroFiltersAndParsesTotal 验证 LogList 仅拼接非零/非空过滤
// 字段（URL 编码而非手工 Sprintf），并正确解析单页 total。
func TestLogListEncodesNonZeroFiltersAndParsesTotal(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Write([]byte(`{"success":true,"data":{"page":1,"page_size":20,"total":57,` +
			`"items":[{"id":9,"type":2,"created_at":1700000000,"channel":42,"channel_name":"cn",` +
			`"username":"alice","model_name":"gpt-5.5","content":"ok","other":"{}"}]}}`))
	}))
	defer srv.Close()
	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())

	f := LogFilter{Type: 2, Username: "alice", ModelName: "gpt-5.5", StartSec: 1699990000}
	rows, total, err := c.LogList(context.Background(), f, 1, 20)
	if err != nil {
		t.Fatalf("LogList err: %v", err)
	}
	if total != 57 {
		t.Errorf("total = %d, want 57", total)
	}
	if len(rows) != 1 || rows[0].Username != "alice" || rows[0].ChannelID != 42 {
		t.Fatalf("rows 解析异常: %+v", rows)
	}
	if rows[0].Type != 2 {
		t.Errorf("Type = %d, want 2", rows[0].Type)
	}
	// 仅非零字段应出现：type/username/model_name/start_timestamp/p/page_size；
	// 不应出现空的 token_name/group/end_timestamp/channel。
	for _, want := range []string{"type=2", "username=alice", "model_name=gpt-5.5", "start_timestamp=1699990000", "p=1", "page_size=20"} {
		if !strings.Contains(gotQuery, want) {
			t.Errorf("query 缺 %q，实际 %q", want, gotQuery)
		}
	}
	for _, bad := range []string{"token_name=", "group=", "end_timestamp=", "channel="} {
		if strings.Contains(gotQuery, bad) {
			t.Errorf("query 不该含空字段 %q，实际 %q", bad, gotQuery)
		}
	}
}
func TestLogListEscapesSpecialChars(t *testing.T) {
	var gotRawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"items":[],"total":0}}`))
	}))
	defer srv.Close()

	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	_, _, err := c.LogList(context.Background(), LogFilter{
		Username:  "a b&c=d#e%f",
		ModelName: "x/y z",
	}, 1, 20)
	if err != nil {
		t.Fatalf("LogList: %v", err)
	}

	// 反解 RawQuery 验证编码正确性
	parsed, err := url.ParseQuery(gotRawQuery)
	if err != nil {
		t.Fatalf("ParseQuery(%q): %v", gotRawQuery, err)
	}

	if parsed.Get("username") != "a b&c=d#e%f" {
		t.Errorf("username=%q, want %q（URL 编码验证失败）", parsed.Get("username"), "a b&c=d#e%f")
	}
	if parsed.Get("model_name") != "x/y z" {
		t.Errorf("model_name=%q, want %q（URL 编码验证失败）", parsed.Get("model_name"), "x/y z")
	}
	if parsed.Get("p") != "1" || parsed.Get("page_size") != "20" {
		t.Errorf("pagination p=%s page_size=%s", parsed.Get("p"), parsed.Get("page_size"))
	}
}


func TestClient_TokenGetByIDUsesNormalizedPageSize(t *testing.T) {
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/token/all/search" || r.URL.Query().Get("page_size") != "100" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		page := r.URL.Query().Get("p")
		pages = append(pages, page)
		items := make([]map[string]any, 0, 100)
		if page == "1" {
			for id := 1; id <= 100; id++ {
				items = append(items, map[string]any{"id": id})
			}
		} else {
			items = append(items, map[string]any{"id": 101, "remain_quota": 80})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"items": items, "total": 101}})
	}))
	defer srv.Close()
	c := NewClient("cn", srv.URL, "fixture", 1, srv.Client())
	row, err := c.TokenGetByID(context.Background(), 101)
	if err != nil || row.ID != 101 || row.RemainQuota != 80 {
		t.Fatalf("row=%+v err=%v", row, err)
	}
	if strings.Join(pages, ",") != "1,2" {
		t.Fatalf("pages=%v", pages)
	}
}

func TestClient_AdjustTokenQuotaUsesDeltaAndSourceReceipt(t *testing.T) {
	for _, tc := range []struct {
		delta int64
		mode  string
	}{
		{40, "add"},
		{-40, "subtract"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != http.MethodPost || r.URL.Path != "/api/token/all/101/quota" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("Authorization") != "Bearer nap_fixture" || r.Header.Get("New-Api-User") != "7" {
					t.Error("missing station credentials")
				}
				var body struct {
					Mode string `json:"mode"`
					Value int64 `json:"value"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Mode != tc.mode || body.Value != 40 {
					t.Errorf("body=%+v err=%v", body, err)
				}
				// Simulate unrelated usage between source balance observations.
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
					"before": 100, "remain_quota": 95 + tc.delta, "delta": tc.delta,
				}})
			}))
			defer srv.Close()
			c := NewClient("cn", srv.URL, "nap_fixture", 7, srv.Client())
			got, err := c.AdjustTokenQuota(context.Background(), 101, tc.delta)
			if err != nil || got != (TokenQuotaResult{Before: 100, After: 95 + tc.delta, Delta: tc.delta}) || calls != 1 {
				t.Fatalf("result=%+v err=%v calls=%d", got, err, calls)
			}
		})
	}
}

func TestClient_AdjustTokenQuotaNeverFallsBackOrRetries(t *testing.T) {
	for _, tc := range []struct {
		name string
		status int
		body string
		code string
	}{
		{"missing route", 404, "not found", "quota_api_unavailable"},
		{"scope denial", 403, `{"success":false,"code":"ACCESS_TOKEN_SCOPE_DENIED"}`, "access_token_scope_denied"},
		{"server error", 500, "failed", "quota_outcome_unconfirmed"},
		{"business failure", 200, `{"success":false,"message":"not confirmed"}`, "quota_outcome_unconfirmed"},
		{"missing receipt", 200, `{"success":true}`, "quota_outcome_unconfirmed"},
		{"wrong delta", 200, `{"success":true,"data":{"before":100,"remain_quota":90,"delta":-10}}`, "quota_outcome_unconfirmed"},
		{"redirect", 307, "", "quota_outcome_unconfirmed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != http.MethodPost || r.URL.Path != "/api/token/all/101/quota" {
					t.Errorf("unexpected retry/fallback: %s %s", r.Method, r.URL.Path)
				}
				if tc.status == 307 {
					w.Header().Set("Location", "/wrong")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			c := NewClient("cn", srv.URL, "fixture", 7, srv.Client())
			_, err := c.AdjustTokenQuota(context.Background(), 101, 40)
			ue, ok := err.(*UpstreamError)
			if !ok || ue.Code != tc.code || calls != 1 {
				t.Fatalf("err=%v calls=%d", err, calls)
			}
		})
	}
}
