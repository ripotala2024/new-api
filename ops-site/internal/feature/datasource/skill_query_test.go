package datasource

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSkillProtocolCandidate(t *testing.T) {
	for _, tc := range []struct {
		name, site, path, currency, response string
		want *float64
	}{
		{"new-api-negative", "new-api", "/api/user/self", "USD", `{"success":true,"data":{"quota":-500000}}`, skillFloat(-1)},
		{"new-api-missing", "new-api", "/api/user/self", "USD", `{"success":true,"data":{}}`, nil},
		{"new-api-zero-needs-proof", "new-api", "/api/user/self", "USD", `{"success":true,"data":{"quota":0}}`, nil},
		{"sub2api-zero", "sub2api", "/v1/usage", "USD", `{"balance":0,"remaining":99}`, skillFloat(0)},
		{"teamo", "teamo", "/v1/billing/balance", "USD", `{"balance":{"value":"2.5","currency":"CNY"}}`, skillFloat(2.5)},
		{"kiro", "kiro", "/api/slots/balances", "CREDIT", `{"balances":{"0":null,"1":{"remaining":3.5}}}`, skillFloat(3.5)},
		{"tinsura", "tinsura", "/api/v1/balance", "USD", `{"available_balance_usd":"-2","balance_usd":"20"}`, skillFloat(-2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != tc.path {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				fmt.Fprint(w, tc.response)
			}))
			defer srv.Close()
			c := SkillQueryConfig{TargetID:"test", AccountRef:"account", SiteType:tc.site,
				BaseURL:srv.URL, AllowedOrigins:[]string{srv.URL}, Currency:tc.currency, UserID:1}
			res, err := SkillQueryCandidate(context.Background(), c, "fixture-key")
			if err != nil || res.Status != "candidate" || res.AccountVerified || res.HumanActionRequired {
				t.Fatalf("unexpected candidate: %+v %v", res, err)
			}
			if (res.Balance == nil) != (tc.want == nil) || (tc.want != nil && *res.Balance != *tc.want) {
				t.Fatalf("balance mismatch: %+v", res.Balance)
			}
			if res.Today != nil || res.Week != nil || res.Month != nil || res.Total != nil || len(res.Evidence) != 1 || res.Evidence[0].Kind != "receipt" {
				t.Fatal("legacy candidate must not invent consumption or raw evidence")
			}
			if tc.site == "teamo" && res.Currency != nil {
				t.Fatal("legacy Teamo ignores currency: must remain unknown")
			}
		})
	}
}

func skillFloat(f float64) *float64 { return &f }

func TestSkillAuthFailureRedacted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, "fixture-secret-do-not-emit")
	}))
	defer srv.Close()
	c := SkillQueryConfig{TargetID:"test", AccountRef:"account", SiteType:"sub2api", BaseURL:srv.URL, AllowedOrigins:[]string{srv.URL}, Currency:"USD"}
	r, err := SkillQueryCandidate(context.Background(), c, "fixture-secret-do-not-emit")
	if err != nil || r.Status != "human_required" || r.ErrorCode == nil || *r.ErrorCode != "auth_expired" || !r.HumanActionRequired || r.Balance != nil {
		t.Fatalf("expected safe auth failure: %+v %v", r, err)
	}
	if strings.Contains(fmt.Sprintf("%+v", r), "fixture-secret-do-not-emit") {
		t.Fatal("secret leak")
	}
}

func TestSkillRejectUntrustedConfig(t *testing.T) {
	c := SkillQueryConfig{TargetID:"test", AccountRef:"account", SiteType:"sub2api", BaseURL:"https://upstream.example", AllowedOrigins:[]string{"https://other.example"}, Currency:"USD"}
	if _, err := SkillQueryCandidate(context.Background(), c, "fixture"); err == nil {
		t.Fatal("origin must be configured")
	}
	c.AllowedOrigins = []string{"https://upstream.example"}
	c.SiteType = "unknown"
	if _, err := SkillQueryCandidate(context.Background(), c, "fixture"); err == nil {
		t.Fatal("unknown site cannot fall back to new-api")
	}
	c.SiteType = "rpa"
	c.Adapter = "unknown"
	c.CDPURL = "http://browser:9222"
	if _, err := SkillQueryCandidate(context.Background(), c, ""); err == nil {
		t.Fatal("unregistered RPA adapter")
	}
}

func TestSkillKimiCandidate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":0,"status":true,"data":{"available_balance":12.5}}`)
	}))
	defer srv.Close()
	old := kimiBalanceEndpoint
	kimiBalanceEndpoint = srv.URL
	defer func(){ kimiBalanceEndpoint = old }()
	c := SkillQueryConfig{TargetID:"test", AccountRef:"account", SiteType:"kimi", BaseURL:"https://api.moonshot.cn", AllowedOrigins:[]string{"https://api.moonshot.cn"}, Currency:"CNY"}
	r, err := SkillQueryCandidate(context.Background(), c, "fixture")
	if err != nil || r.Status != "candidate" || r.Balance == nil || *r.Balance != 12.5 || r.Currency == nil || *r.Currency != "CNY" {
		t.Fatalf("unexpected Kimi result: %+v %v", r, err)
	}
}
