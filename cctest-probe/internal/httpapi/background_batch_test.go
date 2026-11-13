package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/scheduler"
)

type disconnectedBatchProbe struct {
	started chan context.Context
	release chan struct{}
}

func (p *disconnectedBatchProbe) Resume(context.Context) error { return nil }
func (p *disconnectedBatchProbe) RunOnce(ctx context.Context, tier, model, depth string) error {
	p.started <- ctx
	select {
	case <-p.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestAcceptedBatchSurvivesDisconnectedHTTPRequest(t *testing.T) {
	f := newServerFixture(t)
	probe := &disconnectedBatchProbe{started: make(chan context.Context, 4), release: make(chan struct{})}
	logger := slog.New(slog.DiscardHandler)
	sched, err := scheduler.NewScheduler(probe, f.live, logger)
	require.NoError(t, err)
	t.Cleanup(func() {
		select {
		case <-probe.release:
		default:
			close(probe.release)
		}
		sched.Wait()
	})
	f.handler = NewServer(f.live, f.store, sched, f.availTrigger, f.catalog, f.auth, f.images, logger)
	requestCtx, disconnect := context.WithCancel(context.Background())
	t.Cleanup(disconnect)
	req := httptest.NewRequest(http.MethodPost, "/api/probe-all", nil).WithContext(requestCtx)
	login := httptest.NewRecorder()
	f.auth.Login(login, loginRequest(testPassword, "1.2.3.4:5555"))
	for _, cookie := range login.Result().Cookies() {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	accepted := make(chan struct{})
	go func() { f.handler.ServeHTTP(rec, req); close(accepted) }()
	select {
	case <-accepted:
	case <-time.After(3 * time.Second):
		require.FailNow(t, "HTTP response waited for upstream checks to finish")
	}
	require.Equal(t, http.StatusAccepted, rec.Code)
	disconnect()
	select {
	case workCtx := <-probe.started:
		require.NoError(t, workCtx.Err(), "the browser must not own background work")
	case <-time.After(3 * time.Second):
		require.FailNow(t, "background work did not start")
	}
	assert.True(t, sched.BatchStatus().Running)
	rec = f.do(t, http.MethodPost, "/api/probe-all", "", true)
	assert.Equal(t, http.StatusConflict, rec.Code)
	rec = f.do(t, http.MethodGet, "/api/probe-all", "", true)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"running":true`)
	close(probe.release)
	sched.Wait()
	status := sched.BatchStatus()
	assert.False(t, status.Running)
	assert.Equal(t, 4, status.Completed)
	assert.Zero(t, status.Failed)
}
