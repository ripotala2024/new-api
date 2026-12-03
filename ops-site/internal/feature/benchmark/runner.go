package benchmark

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/client"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/recorder"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/store"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/worker"
	"github.com/google/uuid"
)

// runner 的配置、clients 与 scheduler 操作统一由 Handler.mu 串行化。
// recorder 与聚合器仍由原有并发安全实现管理，热更新不丢累计统计。
type runner struct {
	db *sql.DB
	settings *benchSettings
	secret, envSK string
	lib *prompts.Library
	cfg *config.Config
	st *store.Store
	agg *metrics.Aggregator
	rec *recorder.Recorder
	recCancel context.CancelFunc
	sched *worker.Scheduler
	clients map[string]*client.Client
	runID string
	logger *slog.Logger
	ready bool
	initErr string
}

func newRunner(db *sql.DB, sk string, logger *slog.Logger) *runner {
	if logger==nil{logger=slog.Default()}
	r:=&runner{db:db,envSK:sk,secret:os.Getenv("OPS_SECRET_KEY"),logger:logger,
		st:store.NewStore(db),clients:map[string]*client.Client{}}
	settings,seed,err:=loadSettings(db)
	if err!=nil{r.initErr="读取压测配置失败";return r}
	lib,err:=prompts.LoadFS(assetsFS,"assets/prompts")
	if err!=nil{r.initErr="加载题库失败";return r}
	r.lib=lib
	cfg,err:=resolveSettings(settings,lib,r.secret,sk)
	if err!=nil{r.initErr=err.Error();return r}
	if seed {
		if err=saveSettings(db,settings);err!=nil{r.initErr="初始化压测配置失败";return r}
	}
	raw,err:=assetsFS.ReadFile("assets/corpus/chunks.txt")
	if err!=nil{r.initErr="读取语料失败";return r}
	corpus,err:=prompts.LoadCorpusBytes(raw)
	if err!=nil{r.initErr="解析语料失败";return r}
	r.runID=uuid.NewString()
	cfgJSON,_:=json.Marshal(cfg) // Model.APIKey json:"-"，禁止运行快照落明文。
	if err=r.st.UpsertRun(store.Run{ID:r.runID,StartedAt:time.Now().UnixMilli(),ConfigJSON:string(cfgJSON)});err!=nil{
		logger.Warn("benchmark: upsert run failed", "err",err)
	}
	r.agg=metrics.NewAggregator(time.Now)
	r.rec=recorder.New(recorder.Options{Store:r.st,Agg:r.agg,BatchSize:50,FlushEvery:200*time.Millisecond,QueueSize:4096})
	r.sched=worker.NewScheduler(r.runID,lib,corpus,r.rec)
	recCtx, cancel := context.WithCancel(context.Background())
	r.recCancel = cancel
	go r.rec.Run(recCtx)
	_,_,_ = r.installSettings(settings,cfg)
	return r
}

func newBenchClient(m config.Model) *client.Client {
	return client.New(client.Config{BaseURL:m.BaseURL,APIKey:m.APIKey,Timeout:m.Timeout})
}

func sameModel(a,b config.Model)bool{return reflect.DeepEqual(a,b)}

func (r *runner) findModel(name string)(*config.Model,error){
	if r.cfg!=nil{for i:=range r.cfg.Models{if r.cfg.Models[i].Name==name{return &r.cfg.Models[i],nil}}}
	return nil,fmt.Errorf("model not found")
}

func (r *runner) pruneOnce()error{
	// 配置损坏时拒绝猜测保留期，避免误删。
	if r.settings==nil{return nil}
	cutoff:=time.Now().Add(-time.Duration(r.settings.RetainDays)*24*time.Hour).UnixMilli()
	return r.st.PruneBefore(cutoff)
}
