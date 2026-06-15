package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
