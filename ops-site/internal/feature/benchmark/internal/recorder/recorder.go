package recorder

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/store"
)

type Aggregator interface {
	Observe(r store.Request)
}

type Options struct {
	Store      *store.Store
	Agg        Aggregator
	BatchSize  int
	FlushEvery time.Duration
	QueueSize  int
}

type Recorder struct {
	opts      Options
	ch        chan store.Request
	dropTotal atomic.Int64
}

func New(o Options) *Recorder {
	if o.BatchSize == 0 {
		o.BatchSize = 50
	}
	if o.FlushEvery == 0 {
		o.FlushEvery = 200 * time.Millisecond
	}
	if o.QueueSize == 0 {
		o.QueueSize = 1024
	}
	return &Recorder{opts: o, ch: make(chan store.Request, o.QueueSize)}
}

// Submit 非阻塞投递；满则丢弃并计数（保护 worker 不被 IO 拖慢）。
func (r *Recorder) Submit(req store.Request) {
	select {
	case r.ch <- req:
	default:
		r.dropTotal.Add(1)
	}
}

func (r *Recorder) QueueLen() int { return len(r.ch) }
func (r *Recorder) DropTotal() int64 { return r.dropTotal.Load() }

func (r *Recorder) Run(ctx context.Context) {
	buf := make([]store.Request, 0, r.opts.BatchSize)
	tick := time.NewTicker(r.opts.FlushEvery)
	defer tick.Stop()
	flush := func(reason string) {
		if len(buf) == 0 {
			return
		}
		if err := r.opts.Store.InsertBatch(buf); err != nil {
			slog.Error("recorder insert", "err", err, "size", len(buf), "reason", reason)
		}
		if r.opts.Agg != nil {
			for _, req := range buf {
				r.opts.Agg.Observe(req)
			}
		}
		buf = buf[:0]
	}
	for {
		select {
		case <-ctx.Done():
			// 收尾：尽量排空 channel
			for {
				select {
				case req := <-r.ch:
					buf = append(buf, req)
					if len(buf) >= r.opts.BatchSize {
						flush("drain-batch")
					}
				default:
					flush("drain-end")
					return
				}
			}
		case req := <-r.ch:
			buf = append(buf, req)
			if len(buf) >= r.opts.BatchSize {
				flush("size")
			}
		case <-tick.C:
			flush("tick")
		}
	}
}
