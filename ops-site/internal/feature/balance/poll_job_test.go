package balance

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// spyNotify 实现 notify.DingTalk，累加 Send 次数 + 记录最后消息。
type spyNotify struct {
	mu    sync.Mutex
	count int
	last  string
	err   error
}

func (s *spyNotify) Send(_ context.Context, markdown string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count++
	s.last = markdown
	return s.err
}

func TestPollJob_AlertOnBreachEdges(t *testing.T) {
	db := newTestDB(t)
	s := NewStore(db)
	ctx := context.Background()
	if _, err := s.CreateTarget(ctx, Target{Name: "站A", BaseURL: "https://a", SK: "sk", Threshold: 100, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	spy := &spyNotify{}
	seq := []float64{150, 90, 80, 120, 50} // ok, below(告警), below(去重), ok, below(再告警)
	idx := 0
	var clock int64 = 1000
	job := &PollJob{
		store:  s,
		notify: spy,
		queryFn: func(_ context.Context, _, _ string, _ int64) (float64, error) {
			v := seq[idx]
			idx++
			return v, nil
		},
		now: func() int64 { clock += 300; return clock },
	}
	for range seq {
		if err := job.runOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if spy.count != 2 {
		t.Fatalf("want 2 alerts (breach edges), got %d", spy.count)
	}
}

func TestPollJob_QueryFailIsolated(t *testing.T) {
	db := newTestDB(t)
	s := NewStore(db)
	ctx := context.Background()
	idA, _ := s.CreateTarget(ctx, Target{Name: "A", BaseURL: "https://a", SK: "k", Threshold: 100, Enabled: true})
	idB, _ := s.CreateTarget(ctx, Target{Name: "B", BaseURL: "https://b", SK: "k", Threshold: 100, Enabled: true})

	job := &PollJob{
		store:  s,
		notify: &spyNotify{},
		queryFn: func(_ context.Context, baseURL, _ string, _ int64) (float64, error) {
			if baseURL == "https://a" {
				return 0, errors.New("unreachable")
			}
			return 200, nil
		},
		now: func() int64 { return 5000 },
	}
	if err := job.runOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// A 写了 ok=0 失败点
	if _, ok, _ := s.LastSuccess(ctx, idA); ok {
		t.Errorf("target A should have no success point")
	}
	// B 正常成功
	if last, ok, _ := s.LastSuccess(ctx, idB); !ok || last.Balance != 200 {
		t.Errorf("target B success mismatch: %+v ok=%v", last, ok)
	}
}
