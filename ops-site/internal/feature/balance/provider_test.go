package balance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQueryBalance_OK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Authorization 无 Bearer 前缀；New-Api-User 传 userID
		if r.Header.Get("Authorization") != "sk-x" || r.Header.Get("New-Api-User") != "7" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"quota":40000000}}`))
	}))
	defer srv.Close()
	bal, err := QueryBalance(context.Background(), srv.URL, "sk-x", 7)
	if err != nil {
		t.Fatal(err)
	}
	if bal != 80 { // 40000000/500000
		t.Fatalf("want 80 got %v", bal)
	}
}

func TestQueryBalance_AuthFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(401)
	}))
	defer srv.Close()
	if _, err := QueryBalance(context.Background(), srv.URL, "bad", 1); err == nil {
		t.Fatal("want error on 401")
	}
}

func TestQueryBalance_SuccessFalse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"data":{}}`))
	}))
	defer srv.Close()
	if _, err := QueryBalance(context.Background(), srv.URL, "sk", 1); err == nil {
		t.Fatal("want error on success=false")
	}
}

func TestQueryBalance_Validation(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"负值", `{"success":true,"data":{"quota":-1}}`},
		{"超上限", `{"success":true,"data":{"quota":600000000000000}}`},
		{"非法JSON", `{bad`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			if _, err := QueryBalance(context.Background(), srv.URL, "sk", 1); err == nil {
				t.Fatalf("want error for %s", c.name)
			}
		})
	}
}
