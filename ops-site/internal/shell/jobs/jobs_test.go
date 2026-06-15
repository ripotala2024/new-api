package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

func TestScheduler_RunsOnInterval(t *testing.T) {
	var n atomic.Int32
	s := NewScheduler(slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Register(Job{Name: "tick", Interval: 20 * time.Millisecond, Run: func(ctx context.Context) error {
		n.Add(1)
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	time.Sleep(75 * time.Millisecond)
	cancel()
	s.Wait()
	if n.Load() < 2 {
		t.Fatalf("ran %d times, want >=2", n.Load())
	}
}

func TestScheduler_ErrorDoesNotStop(t *testing.T) {
	var n atomic.Int32
	s := NewScheduler(slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Register(Job{Name: "boom", Interval: 20 * time.Millisecond, Run: func(ctx context.Context) error {
		n.Add(1)
		return errors.New("boom")
	}})
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	time.Sleep(75 * time.Millisecond)
	cancel()
	s.Wait()
	if n.Load() < 2 {
		t.Fatalf("ran %d times despite errors, want >=2", n.Load())
	}
}
