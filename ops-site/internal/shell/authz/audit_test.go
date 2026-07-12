package authz

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteAndListAudit(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().Unix()
	require.NoError(t, s.WriteAudit(AuditEntry{
		TS: now, Username: "alice", FeatureID: "channel",
		Method: "POST", Path: "/f/channel/api/disable", Station: "cn", StatusCode: 200,
	}))
	got, err := s.ListAudit(AuditFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "alice", got[0].Username)
	assert.Equal(t, 200, got[0].StatusCode)
}

func TestPurgeAuditBefore(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().Add(-100 * 24 * time.Hour).Unix()
	fresh := time.Now().Unix()
	require.NoError(t, s.WriteAudit(AuditEntry{TS: old, Username: "a", Method: "POST", Path: "/x"}))
	require.NoError(t, s.WriteAudit(AuditEntry{TS: fresh, Username: "b", Method: "POST", Path: "/y"}))
	n, err := s.PurgeAuditBefore(time.Now().Add(-90 * 24 * time.Hour).Unix())
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	got, _ := s.ListAudit(AuditFilter{Limit: 10})
	assert.Len(t, got, 1)
}

func TestAuditCleanupJobRuns(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().Add(-100 * 24 * time.Hour).Unix()
	require.NoError(t, s.WriteAudit(AuditEntry{TS: old, Username: "a", Method: "POST", Path: "/x"}))
	job := s.AuditCleanupJob(90 * 24 * time.Hour)
	require.NoError(t, job.Run(context.Background()))
	got, _ := s.ListAudit(AuditFilter{Limit: 10})
	assert.Empty(t, got)
}
