package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

type queuedCheck struct {
	tier, model string
	ctx         context.Context
}

type queueProbe struct {
	started chan queuedCheck
	release chan struct{}
	resume  chan struct{}
}

func (p *queueProbe) Resume(ctx context.Context) error {
	if p.resume == nil {
		return nil
	}
	select {
	case <-p.resume:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (p *queueProbe) RunOnce(ctx context.Context, tier, model, depth string) error {
	p.started <- queuedCheck{tier, model, ctx}
	select {
	case <-p.release:
		if tier == "tier3" {
			return errors.New("upstream unavailable")
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestBackgroundBatchQueuesBeyondEightAndRejectsDuplicate(t *testing.T) {
	cfg := twoTierFourModelConfig()
	cfg.Schedule.Concurrency = 8
	cfg.Tiers = append(cfg.Tiers, config.Tier{ID: "tier3", SK: "sk-third", Models: []string{"gpt-6.1-sol"}})
	probe := &queueProbe{started: make(chan queuedCheck, 9), release: make(chan struct{})}
	s, err := NewScheduler(probe, liveOf(cfg), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() {
		select {
		case <-probe.release:
		default:
			close(probe.release)
		}
		s.Wait()
	})
	accepted, err := s.StartBatch(store.DepthDeep, "")
	require.NoError(t, err)
	assert.True(t, accepted.Running)
	assert.Equal(t, 9, accepted.Queued)
	for range 8 {
		select {
		case job := <-probe.started:
			assert.NotEqual(t, "tier3", job.tier, "the ninth configured job must remain queued")
			require.NoError(t, job.ctx.Err())
		case <-time.After(3 * time.Second):
			require.FailNow(t, "background workers did not start")
		}
	}
	status := s.BatchStatus()
	assert.Equal(t, 8, status.Active)
	assert.Equal(t, 1, status.Queued)
	assert.Zero(t, status.Completed)
	_, err = s.StartBatch(store.DepthDeep, "")
	require.ErrorIs(t, err, ErrBatchRunning)
	require.ErrorIs(t, s.TriggerManual(context.Background(), "tier1", "gpt-6.1-sol", store.DepthDeep), ErrBatchRunning)
	s.tick(context.Background(), at(t, "2026-10-27 03:00"))
	assert.Empty(t, probe.started, "cron and repeat clicks cannot submit another round")

	probe.release <- struct{}{}
	select {
	case job := <-probe.started:
		assert.Equal(t, "tier3", job.tier)
	case <-time.After(3 * time.Second):
		require.FailNow(t, "queued job did not start after a slot became free")
	}
	status = s.BatchStatus()
	assert.Equal(t, 8, status.Active)
	assert.Equal(t, 1, status.Completed)
	assert.Zero(t, status.Queued)
	close(probe.release)
	s.Wait()
	status = s.BatchStatus()
	assert.False(t, status.Running)
	assert.Equal(t, 9, status.Completed)
	assert.Equal(t, 1, status.Failed)
	assert.Zero(t, status.Cancelled)
	assert.Zero(t, status.Active)
	assert.Equal(t, "failed", status.Jobs[8].State)
}

func TestBackgroundBatchStopsOnlyWithServiceLifecycle(t *testing.T) {
	probe := &queueProbe{started: make(chan queuedCheck, 8), release: make(chan struct{})}
	s, err := NewScheduler(probe, liveOf(twoTierFourModelConfig()), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	s.Start(ctx)
	require.Eventually(t, func() bool { return !s.BatchStatus().Recovering }, time.Second, time.Millisecond)
	_, err = s.StartBatch(store.DepthDeep, "")
	require.NoError(t, err)
	select {
	case <-probe.started:
	case <-time.After(3 * time.Second):
		require.FailNow(t, "batch did not start")
	}
	stop()
	s.Wait()
	status := s.BatchStatus()
	assert.False(t, status.Running)
	assert.Equal(t, 8, status.Cancelled)
	assert.Zero(t, status.Failed, "shutdown cancellation must not be reported as a model failure")
	assert.Zero(t, status.Queued)
	_, err = s.StartBatch(store.DepthDeep, "")
	require.ErrorIs(t, err, context.Canceled)
}

func TestSingleCheckSurvivesRequestAndBlocksAnotherBatch(t *testing.T) {
	probe := &queueProbe{started: make(chan queuedCheck, 1), release: make(chan struct{})}
	s, err := NewScheduler(probe, liveOf(twoTierFourModelConfig()), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() {
		select {
		case <-probe.release:
		default:
			close(probe.release)
		}
		s.Wait()
	})
	requestCtx, disconnect := context.WithCancel(context.Background())
	t.Cleanup(disconnect)
	done := make(chan error, 1)
	go func() { done <- s.TriggerManual(requestCtx, "tier1", "gpt-6.1-sol", store.DepthDeep) }()
	select {
	case job := <-probe.started:
		disconnect()
		require.NoError(t, job.ctx.Err())
	case <-time.After(3 * time.Second):
		require.FailNow(t, "single check did not start")
	}
	assert.Equal(t, 1, s.BatchStatus().Active)
	_, err = s.StartBatch(store.DepthDeep, "")
	require.ErrorIs(t, err, ErrBatchRunning)
	close(probe.release)
	require.NoError(t, <-done)
	assert.False(t, s.BatchStatus().Running)
}

func TestBackgroundBatchWaitsForRestartRecovery(t *testing.T) {
	probe := &queueProbe{resume: make(chan struct{})}
	s, err := NewScheduler(probe, liveOf(twoTierFourModelConfig()), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(func() { stop(); s.Wait() })
	s.Start(ctx)
	assert.True(t, s.BatchStatus().Recovering)
	_, err = s.StartBatch(store.DepthDeep, "")
	require.ErrorIs(t, err, ErrBatchRunning)
	close(probe.resume)
	require.Eventually(t, func() bool { return !s.BatchStatus().Recovering }, time.Second, time.Millisecond)
}
