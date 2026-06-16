package upstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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

func TestClient_DisableChannel_PutsStatus2(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody struct {
		ID     int `json:"id"`
		Status int `json:"status"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer srv.Close()
	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
	if err := c.DisableChannel(context.Background(), 42); err != nil {
		t.Fatalf("DisableChannel: %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/api/channel/" || gotBody.ID != 42 || gotBody.Status != 2 {
		t.Fatalf("method=%s path=%s body=%+v", gotMethod, gotPath, gotBody)
	}
}
