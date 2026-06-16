package worker

import (
	"context"
	"math/rand"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/client"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/store"
	"golang.org/x/time/rate"
)

type Submitter interface {
	Submit(store.Request)
}

type Options struct {
	RunID    string
	Model    config.Model
	Client   *client.Client
	Library  *prompts.Library
	Corpus   *prompts.Corpus
	Recorder Submitter
	Limiter  *rate.Limiter // 可为 nil
	Rng      *rand.Rand
}

type Worker struct {
	opts Options
	id   int

	inflight atomic.Int32
}

func New(id int, o Options) *Worker {
	if o.Rng == nil {
		o.Rng = rand.New(rand.NewSource(time.Now().UnixNano() + int64(id)))
	}
	return &Worker{opts: o, id: id}
}

func (w *Worker) Run(ctx context.Context) {
	for {
		if err := w.waitLimit(ctx); err != nil {
			return
		}
		if ctx.Err() != nil {
			return
		}
		w.tick(ctx)
	}
}

func (w *Worker) waitLimit(ctx context.Context) error {
	if w.opts.Limiter == nil {
		return nil
	}
	return w.opts.Limiter.Wait(ctx)
}

func (w *Worker) tick(ctx context.Context) {
	m := w.opts.Model
	filler := w.opts.Corpus.Stuff(w.opts.Rng, m.PromptTargetTokens)
	rendered, err := w.opts.Library.Render(w.opts.Rng, m.Categories, filler)
	if err != nil {
		w.opts.Recorder.Submit(store.Request{
			RunID: w.opts.RunID, Model: m.Name, Stream: m.Stream,
			Success: false, ErrorKind: "prepare", ErrorMsg: err.Error(),
			CreatedAt: time.Now().UnixMilli(),
		})
		return
	}

	w.inflight.Add(1)
	defer w.inflight.Add(-1)

	start := time.Now()
	res := w.opts.Client.Chat(ctx, client.ChatRequest{
		Model: m.Name, System: rendered.System, User: rendered.User,
		MaxTokens: m.MaxTokens, Temperature: m.Temperature, Stream: m.Stream,
	})
	lat := time.Since(start).Milliseconds()

	req := store.Request{
		RunID:               w.opts.RunID,
		Model:               m.Name,
		Category:            rendered.Category,
		TemplateID:          rendered.TemplateID,
		Stream:              m.Stream,
		StatusCode:          res.StatusCode,
		Success:             res.ErrorKind == client.KindOK,
		ErrorKind:           string(res.ErrorKind),
		ErrorMsg:            res.ErrorMsg,
		LatencyMs:           lat,
		PromptTokens:        int64(res.Usage.Prompt),
		CompletionTokens:    int64(res.Usage.Completion),
		CacheReadTokens:     int64(res.Usage.CacheReadTokens),
		CacheCreationTokens: int64(res.Usage.CacheCreationTokens),
		ReasoningTokens:     int64(res.Usage.ReasoningTokens),
		TotalTokens:         int64(res.Usage.Total),
		UsageEstimated:      res.Estimated,
		CreatedAt:           start.UnixMilli(),
	}
	w.opts.Recorder.Submit(req)
}

func (w *Worker) Inflight() int32 { return w.inflight.Load() }
