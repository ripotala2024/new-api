package errmon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetentionConfigAPI(t *testing.T) {
	mux := mountWithDB(t)
	call := func(method, body string, want int) string {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/f/errmon/api/config", strings.NewReader(body)))
		require.Equal(t, want, rec.Code, rec.Body.String())
		return rec.Body.String()
	}
	assert.Contains(t, call(http.MethodGet, "", 200), `"retention_days":7`)
	call(http.MethodPut, `{"retention_days":14}`, 200)
	call(http.MethodPut, `{"retention_days":0}`, 400)
	assert.Contains(t, call(http.MethodGet, "", 200), `"retention_days":14`)
}

func TestPurgeExpiredMixedEvent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	require.NoError(t, ApplyMigrations(s.db))
	now := int64(10*86400)
	cutoff := now-7*86400
	for _, lg := range []ErrorLog{
		logOf(func(l *ErrorLog) { l.SrcLogID=1; l.CreatedAt=cutoff-1 }),
		logOf(func(l *ErrorLog) { l.SrcLogID=2; l.CreatedAt=cutoff; l.RequestID="new" }),
		logOf(func(l *ErrorLog) { l.SrcLogID=3; l.CreatedAt=cutoff-1; l.ChannelID=8 }),
	} {
		_, err := s.IngestLog(ctx, lg)
		require.NoError(t, err)
	}
	_, err := s.db.Exec("INSERT INTO alert_state(event_id,first_at,last_at) SELECT id,1,1 FROM error_event")
	require.NoError(t, err)
	require.NoError(t, s.PurgeExpired(ctx, now))
	require.NoError(t, s.PurgeExpired(ctx, now))
	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 20)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, events, 1)
	assert.EqualValues(t, 1, events[0].LogCount)
	assert.EqualValues(t, cutoff, events[0].FirstSeen)
	assert.Equal(t, "new", events[0].FirstRequestID)
	var count int
	require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM alert_state").Scan(&count))
	assert.Equal(t, 1, count)
}
