package mirror

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestDisplayCurrencySettings(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	options := Options{Currency: Currency{Rate: 6.9, Symbol: "¥", QuotaPerUnit: 500000}}
	assets := fstest.MapFS{}
	server, err := NewServer(options, store, nil, nil, assets)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPut, apiPrefix+"/admin/currency", strings.NewReader(`{"usd_to_cny":7.25}`))
	w := httptest.NewRecorder()
	server.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || server.currency().Rate != 6.9 {
		t.Fatalf("unauthenticated request changed exchange rate: status=%d", w.Code)
	}
	for _, tc := range []struct {
		body string
		code int
		rate float64
	}{
		{`{"usd_to_cny":0}`, 400, 6.9},
		{`{"usd_to_cny":1001}`, 400, 6.9},
		{`{"usd_to_cny":7.25}`, 200, 7.25},
	} {
		w = httptest.NewRecorder()
		server.setCurrency(w, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(tc.body)))
		if w.Code != tc.code || server.currency().Rate != tc.rate {
			t.Fatalf("body=%s got status=%d rate=%v", tc.body, w.Code, server.currency().Rate)
		}
	}
	restarted, err := NewServer(options, store, nil, nil, assets)
	if err != nil {
		t.Fatal(err)
	}
	c := restarted.currency()
	bill := explainBilling(Record{"type": int64(2), "quota": int64(500000)}, c)
	if bill.RecordedQuota != 500000 || bill.RecordedDisplay != "¥7.250000" {
		t.Fatalf("display rate or source quota changed incorrectly: %+v", bill)
	}
	if csv := csvRow(Record{"type": int64(2), "quota": int64(500000)}, c); csv[12] != bill.RecordedDisplay {
		t.Fatalf("CSV amount does not match detail: %q", csv[12])
	}
}
