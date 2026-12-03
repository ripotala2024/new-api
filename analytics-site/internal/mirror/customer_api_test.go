package mirror

import (
 "net/http"
 "net/http/httptest"
 "testing"
)
func TestCustomerAPIMetricsPreserveLegacyHTTP200Failure(t *testing.T){
 s:=&Server{}
 handler:=s.observeCustomerAPI(0,func(w http.ResponseWriter,r *http.Request){
  selfFail(w,200,"insufficient privilege")
 })
 w:=httptest.NewRecorder();handler(w,httptest.NewRequest("GET","/api/log/self/ranking",nil))
 if w.Code!=200||s.customerMetrics[0].calls.Load()!=1||s.customerMetrics[0].failures.Load()!=1||s.customerMetrics[0].inFlight.Load()!=0{t.Fatal("legacy business error not counted")}
 s.observeCustomerAPI(0,func(w http.ResponseWriter,r *http.Request){selfFail(w,429,"busy")})(httptest.NewRecorder(),httptest.NewRequest("GET","/",nil))
 if s.customerMetrics[0].busy.Load()!=1||s.customerMetrics[0].failures.Load()!=2{t.Fatal("busy not counted")}
}
