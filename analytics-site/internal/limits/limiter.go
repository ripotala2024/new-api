// Package limits provides application-layer pacing, not physical device IOPS.
// One serial background worker charges bounded work before each batch.
package limits

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Limiter struct {
	mu sync.Mutex
	bytesPerSecond int64
	opsPerSecond int64
	next time.Time
}

func New(bytesPerSecond, opsPerSecond int64) (*Limiter, error) {
	if bytesPerSecond <= 0 || bytesPerSecond > 1_000_000_000 || opsPerSecond < 0 || opsPerSecond > 100_000 { return nil, errors.New("invalid pacing budget") }
	return &Limiter{bytesPerSecond:bytesPerSecond,opsPerSecond:opsPerSecond},nil
}

// Delay reserves a bounded batch. No unbounded burst and no integer overflow.
// Cancellation may conservatively retain a reservation; it never permits excess work.
// A batch must be no larger than one second's byte/operation budget.
func (l *Limiter) Delay(now time.Time, bytes, ops int64) (time.Duration,error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if bytes < 0 || bytes > l.bytesPerSecond || ops < 0 || ops > 100_000 || (l.opsPerSecond > 0 && ops > l.opsPerSecond) {
		return 0,errors.New("batch exceeds pacing budget")
	}
	ceilDuration := func(amount, rate int64) time.Duration {
		return time.Duration((amount*int64(time.Second)+rate-1)/rate)
	}
	d := ceilDuration(bytes,l.bytesPerSecond)
	if l.opsPerSecond > 0 {
		if o := ceilDuration(ops,l.opsPerSecond); o > d { d=o }
	}
	start := now
	if l.next.After(start) { start=l.next }
	// Prevent an unlimited reservation queue even if the caller violates serial usage.
	if start.Sub(now)>time.Second { return 0,errors.New("pacing queue full") }
	l.next=start.Add(d)
	return l.next.Sub(now),nil
}

func (l *Limiter) Wait(ctx context.Context, bytes, ops int64) error {
	if err := ctx.Err(); err != nil { return err }
	d, err := l.Delay(time.Now(),bytes,ops)
	if err != nil { return err }
	timer := time.NewTimer(d)
	defer timer.Stop()
	select { case <-ctx.Done(): return ctx.Err(); case <-timer.C: return ctx.Err() }
}
