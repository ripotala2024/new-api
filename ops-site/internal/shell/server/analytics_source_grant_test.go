package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/stretchr/testify/require"
)

func TestAnalyticsEmbed_PATReceiptUsesSameStationAndNoCredentialFallback(t *testing.T) {
	pat := "nap_" + strings.Repeat("a", 43)
	grant := "aeg_" + strings.Repeat("b", 64)
	st := station.Station{ID: "a", BaseURL: "https://api.example.test", AnalyticsURL: "https://analytics.example.test", SK: pat, UID: 42}
	for _, write := range []bool{false, true} {
		calls := 0
		client := newMockAnalyticsClient(func(req *http.Request) (*http.Response, error) {
			calls++
			require.Equal(t, "42", req.Header.Get("New-Api-User"))
			require.Equal(t, http.MethodPost, req.Method)
			var body map[string]any
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			require.Equal(t, "bills", body["page"])
			require.Equal(t, "https://ops.example.test", body["parent_origin"])
			require.Equal(t, write, body["bill_write"] == true)
			if calls == 1 {
				require.Equal(t, st.BaseURL+"/api/analytics/embed/grant", req.URL.String())
				require.Equal(t, "Bearer "+pat, req.Header.Get("Authorization"))
				return jsonResponse(200, `{"success":true,"data":{"grant":"`+grant+`"}}`), nil
			}
			require.Equal(t, st.AnalyticsURL+"/api/analytics/v1/embed/ticket", req.URL.String())
			require.Equal(t, "Bearer "+grant, req.Header.Get("Authorization"))
			require.Equal(t, "1", req.Header.Get("X-Analytics-Action"))
			return jsonResponse(200, `{"frame":"framebody01234567.framesig890","ticket":"ticketbody0123456.ticketsig890"}`), nil
		})
		result, err := requestAnalyticsTicket(context.Background(), client, st.AnalyticsURL, "https://ops.example.test", "bills", st, write)
		require.NoError(t, err)
		require.Equal(t, 2, calls)
		require.NotContains(t, result.Frame+result.Ticket, pat)
		require.NotContains(t, result.Frame+result.Ticket, grant)
	}

	for _, status := range []int{302, 401, 403, 404, 503, 200} {
		calls := 0
		client := newMockAnalyticsClient(func(req *http.Request) (*http.Response, error) {
			calls++
			require.Equal(t, st.BaseURL+"/api/analytics/embed/grant", req.URL.String())
			response := jsonResponse(status, `{"success":true,"data":{"grant":"invalid"}}`)
			response.Header.Set("Location", "https://unexpected.example.test/")
			return response, nil
		})
		_, err := requestAnalyticsTicket(context.Background(), client, st.AnalyticsURL, "https://ops.example.test", "bills", st, true)
		require.Error(t, err)
		require.Equal(t, 1, calls, "must never fall back or follow redirects")
		require.NotContains(t, err.Error(), pat)
	}
	// A misconfigured Analytics server must not reflect the source receipt
	// in either an error page or a signed-ticket-shaped response.
	for _, responseStatus := range []int{403, 200} {
		calls := 0
		client := newMockAnalyticsClient(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return jsonResponse(200, `{"success":true,"data":{"grant":"`+grant+`"}}`), nil
			}
			if responseStatus == 403 {
				return jsonResponse(403, `{"error":"`+grant+`"}`), nil
			}
			return jsonResponse(200, `{"frame":"`+grant+`.signature","ticket":"ticketbody0123456.ticketsig890"}`), nil
		})
		_, err := requestAnalyticsTicket(context.Background(), client, st.AnalyticsURL, "https://ops.example.test", "bills", st, false)
		require.Error(t, err)
		require.NotContains(t, err.Error(), grant)
		require.Equal(t, 2, calls)
	}
}

func TestAnalyticsEmbed_LegacyResponseCannotReflectCredential(t *testing.T) {
	sk := "legacy-fixture-secret-never-reflect"
	st := station.Station{ID: "old", BaseURL: "https://api.example.test", AnalyticsURL: "https://analytics.example.test", SK: sk, UID: 42}
	for _, tc := range []struct {
		status int
		body string
		code string
	}{
		{403, `{"error":"`+sk+`"}`, "EMBED_TICKET_REJECTED"},
		{403, `{"error":"EMBED_SECURE_MIRROR_REQUIRED"}`, "EMBED_SECURE_MIRROR_REQUIRED"},
		{200, `{"frame":"`+sk+`.signature","ticket":"ticketbody0123456.ticketsig890"}`, "INVALID_TICKET_RESPONSE"},
		{200, `{"frame":"framebody01234567.framesig890","ticket":"`+sk+`.signature"}`, "INVALID_TICKET_RESPONSE"},
	} {
		client := newMockAnalyticsClient(func(req *http.Request) (*http.Response, error) {
			require.Equal(t, "Bearer "+sk, req.Header.Get("Authorization"))
			return jsonResponse(tc.status, tc.body), nil
		})
		result, err := requestAnalyticsTicket(context.Background(), client, st.AnalyticsURL, "https://ops.example.test", "bills", st, false)
		require.Error(t, err)
		require.Equal(t, tc.code, err.Error())
		require.NotContains(t, err.Error(), sk)
		require.Empty(t, result.Frame)
		require.Empty(t, result.Ticket)
	}
}
