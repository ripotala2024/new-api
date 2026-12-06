package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

func TestTraceFactoryUsesFreshScopedGrantWithoutForwardingPAT(t *testing.T) {
	pat := "nap_"+strings.Repeat("p",43)
	grant := "aeg_"+strings.Repeat("a",64)
	issued, queried := 0,0
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) {
		issued++
		if r.Method!=http.MethodPost || r.URL.Path!="/api/analytics/embed/grant" ||
			r.Header.Get("Authorization")!="Bearer "+pat || r.Header.Get("New-Api-User")!="7" {
			t.Error("wrong source authorization request")
		}
		var b struct {
			Page string `json:"page"`
			Parent string `json:"parent_origin"`
			BillWrite bool `json:"bill_write"`
		}
		if json.NewDecoder(r.Body).Decode(&b)!=nil || b.Page!="trace-lookup" || b.Parent!=traceGrantParent || b.BillWrite {
			t.Error("wrong trace purpose")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success":true,"data":map[string]string{"grant":grant}})
	}))
	defer source.Close()
	analytics := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) {
		queried++
		if r.Method!=http.MethodGet || r.URL.Path!="/api/log/" || r.URL.Query().Get("request_id")!="req-1" ||
			r.Header.Get("Authorization")!="Bearer "+grant || r.Header.Get("New-Api-User")!="7" {
			t.Error("wrong analytics trace request or forwarded PAT")
		}
		_,_ = w.Write([]byte(`{"success":true,"data":{"total":1,"items":[{"id":42,"request_id":"req-1"}]}}`))
	}))
	defer analytics.Close()
	reg:=station.New([]station.Station{{ID:"cn",BaseURL:source.URL,AnalyticsURL:analytics.URL,SK:pat,UID:7}},"cn")
	factory:=NewTraceFactory(reg,func(string)Upstream{t.Error("unexpected source fallback");return nil},analytics.Client())
	client:=factory("cn")
	for i:=0;i<2;i++ {
		rows,total,err:=client.LogList(context.Background(),LogFilter{RequestID:"req-1"},1,100)
		if err!=nil || total!=1 || len(rows)!=1 || rows[0].ID!=42 {
			t.Fatalf("unexpected trace result: total=%d, rows=%d, err=%v",total,len(rows),err)
		}
	}
	if issued!=2 || queried!=2 {t.Fatalf("issued=%d queried=%d",issued,queried)}
}

func TestTraceGrantDeniedDoesNotForwardOrDowngrade(t *testing.T) {
	pat := "nap_"+strings.Repeat("p",43)
	for _,status:=range []int{401,403,302,500,200} {
		t.Run(http.StatusText(status),func(t *testing.T){
			calls:=0
			source:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
				calls++
				w.Header().Set("Location","/wrong")
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(map[string]any{"success":false,"message":pat})
			}))
			defer source.Close()
			target:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
				t.Error("analytics contacted after grant denial")
				w.WriteHeader(500)
			}))
			defer target.Close()
			reg:=station.New([]station.Station{{ID:"cn",BaseURL:source.URL,AnalyticsURL:target.URL,SK:pat,UID:7}},"cn")
			client:=NewTraceFactory(reg,func(string)Upstream{t.Error("unexpected fallback");return nil},target.Client())("cn")
			_,_,err:=client.LogList(context.Background(),LogFilter{RequestID:"req-1"},1,100)
			if err==nil || strings.Contains(err.Error(),pat) || calls!=1 {t.Fatalf("invalid failure contract, calls=%d",calls)}
		})
	}
}
