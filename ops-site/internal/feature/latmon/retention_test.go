package latmon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetentionConfigAndCleanup(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	require.NoError(t, ApplyMigrations(s.db))
	cfg, err := s.GetConfig(ctx)
	require.NoError(t, err)
	assert.Equal(t, 7, cfg.RetentionDays)
	cfg.RetentionDays=3
	require.NoError(t, s.SaveConfig(ctx, cfg, "test", 1))
	// 旧调用方不传 retention_days，保留原设置。
	cfg.RetentionDays=0
	require.NoError(t, s.SaveConfig(ctx, cfg, "test", 2))
	cfg, err = s.GetConfig(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, cfg.RetentionDays)
	now := int64(10*86400)
	cutoff := now-3*86400
	makeBreach := func(channel int64, samples []Sample) Breach {
		return Breach{StationID:"main", ChannelID:channel, ModelName:"m", ThresholdMs:100, RatioPct:50, SampleTotal:2, SampleHit:2, Samples:samples}
	}
	id, _, err := s.IngestBreach(ctx, makeBreach(1, []Sample{
		{StationID:"main", SrcLogID:1, CreatedAt:cutoff-1, LatencyMs:900, IsStream:true},
		{StationID:"main", SrcLogID:2, CreatedAt:cutoff, LatencyMs:200},
	}), now)
	require.NoError(t, err)
	_, _, err = s.IngestBreach(ctx, makeBreach(2, []Sample{
		{StationID:"main", SrcLogID:3, CreatedAt:cutoff-1, LatencyMs:500},
	}), now)
	require.NoError(t, err)
	_, err = s.db.Exec("INSERT INTO lat_alert_state(event_id,first_at,last_at) SELECT id,1,1 FROM lat_event")
	require.NoError(t, err)
	require.NoError(t, s.PurgeExpired(ctx, now))
	require.NoError(t, s.PurgeExpired(ctx, now))
	ev, err := s.GetEvent(ctx, id)
	require.NoError(t, err)
	assert.EqualValues(t, 1, ev.HitCount)
	assert.EqualValues(t, 0, ev.StreamHits)
	assert.EqualValues(t, 1, ev.NonStreamHit)
	assert.EqualValues(t, 200, ev.MaxLatencyMs)
	assert.EqualValues(t, cutoff, ev.FirstSeen)
	for _, table := range []string{"lat_sample","lat_event","lat_alert_state"} {
		var count int
		require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&count))
		assert.Equal(t, 1, count)
	}
}
