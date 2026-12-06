package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/stretchr/testify/require"
)

type attributionTestNotifier struct {
	calls int
}

func (n *attributionTestNotifier) Send(context.Context, string) error {
	n.calls++
	return nil
}

// The background dispatcher is deliberately deduplicated by Analytics
// origin, not by PAT. A rejected read-only station cannot hide the next
// independently authorized station; once a claim starts, never fall through.
func TestAnalyticsEmbed_PATAlertDeliveryDoesNotStarveAuthorizedStation(t *testing.T) {
	readPAT := "nap_" + strings.Repeat("a", 43)
	writePAT := "nap_" + strings.Repeat("b", 43)
	thirdPAT := "nap_" + strings.Repeat("c", 43)
	receipt := "aeg_" + strings.Repeat("d", 64)
	target := "https://analytics.example.test"
	base := "https://api.example.test"
	stations := station.New([]station.Station{
		{ID: "read", BaseURL: base, AnalyticsURL: target, SK: readPAT, UID: 42},
		{ID: "write", BaseURL: base, AnalyticsURL: target, SK: writePAT, UID: 42},
		{ID: "duplicate", BaseURL: base, AnalyticsURL: target, SK: thirdPAT, UID: 42},
	}, "read")
	sender := &attributionTestNotifier{}
	srv := &Server{opts: Options{Deps: shell.Deps{Stations: stations, ErrmonNotify: sender}}}
	readRequests, writeRequests, claims := 0, 0, 0
	claimFails := false
	srv.analyticsClient = newMockAnalyticsClient(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case base + "/api/analytics/embed/grant":
			switch req.Header.Get("Authorization") {
			case "Bearer " + readPAT:
				readRequests++
				return jsonResponse(403, `{"success":false}`), nil
			case "Bearer " + writePAT:
				writeRequests++
				return jsonResponse(200, `{"success":true,"data":{"grant":"`+receipt+`"}}`), nil
			default:
				t.Fatal("unexpected station authorization attempt")
			}
		case target + "/api/analytics/v1/embed/ticket":
			require.Equal(t, "Bearer "+receipt, req.Header.Get("Authorization"))
			return jsonResponse(200, `{"frame":"framebody01234567.framesig890","ticket":"ticketbody0123456.ticketsig890"}`), nil
		case target + "/api/analytics/v1/embed/session":
			return jsonResponse(200, `{"role":"embed-error-alert-delivery","page":"error-alert-delivery","session":"sessionbody0123456.sessionsig890","expires_in_seconds":1800}`), nil
		case target + "/api/analytics/v1/error-alert-delivery/claim":
			claims++
			require.Equal(t, "sessionbody0123456.sessionsig890", req.Header.Get("X-Analytics-Embed-Session"))
			require.Empty(t, req.Header.Get("Authorization"))
			if claimFails {
				return jsonResponse(503, `{"error":"unavailable"}`), nil
			}
			return jsonResponse(200, `{"event":null}`), nil
		default:
			t.Fatal("unexpected request path")
		}
		return nil, nil
	})
	srv.registerErrorAttributionDelivery()
	require.Len(t, srv.jobs, 1)
	require.NoError(t, srv.jobs[0].Run(context.Background()))
	require.Equal(t, 1, readRequests)
	require.Equal(t, 1, writeRequests)
	require.Equal(t, 1, claims)

	// Cooldown for the denied station and reuse of the authorized session.
	require.NoError(t, srv.jobs[0].Run(context.Background()))
	require.Equal(t, 1, readRequests)
	require.Equal(t, 1, writeRequests)
	require.Equal(t, 2, claims)

	// A claim may have committed despite an error. Do not retry it via a
	// duplicate station in this cycle, nor hide the delivery failure.
	claimFails = true
	require.Error(t, srv.jobs[0].Run(context.Background()))
	require.Equal(t, 3, claims)
	require.Zero(t, sender.calls)
}
