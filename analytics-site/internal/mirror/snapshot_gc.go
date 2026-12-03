package mirror

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/snapshotgc"
)

type snapshotGCConfig struct {
	Mode string `json:"mode"`
	IntervalSeconds int `json:"interval_seconds"`
	Batch int `json:"batch"`
	WarnPercent int `json:"warn_percent"`
	UrgentPercent int `json:"urgent_percent"`
}
func readSnapshotGCConfig(get func(string)string)(c snapshotGCConfig,e error){
	c.Mode=get("ANALYTICS_SNAPSHOT_GC_MODE");if c.Mode==""{c.Mode="preview"}
	switch c.Mode{case "off","preview","manual","auto":default:return c,errors.New("invalid ANALYTICS_SNAPSHOT_GC_MODE")}
	c.IntervalSeconds,e=envIntFrom(get,"ANALYTICS_SNAPSHOT_GC_INTERVAL_SECONDS",600,60,3600);if e!=nil{return}
	c.Batch,e=envIntFrom(get,"ANALYTICS_SNAPSHOT_GC_BATCH",512,64,2048);if e!=nil{return}
	c.WarnPercent,e=envIntFrom(get,"ANALYTICS_SNAPSHOT_GC_WARN_PERCENT",75,50,95);if e!=nil{return}
	c.UrgentPercent,e=envIntFrom(get,"ANALYTICS_SNAPSHOT_GC_URGENT_PERCENT",85,55,98);if e!=nil{return}
	if c.WarnPercent>=c.UrgentPercent{return c,errors.New("snapshot GC warning must be below urgent threshold")}
	return
}
type snapshotGCRequest struct {
	Action string `json:"action"`
	Current string `json:"current"`
	PlanSHA256 string `json:"plan_sha256"`
}
type snapshotGCState struct {
	State string `json:"state"`
	Action string `json:"action,omitempty"`
	StartedAt int64 `json:"started_at,omitempty"`
	FinishedAt int64 `json:"finished_at,omitempty"`
	Error string `json:"error,omitempty"`
	Plan *snapshotgc.Stats `json:"plan,omitempty"`
	Result *snapshotgc.Result `json:"result,omitempty"`
	LastApplyAt int64 `json:"last_apply_at,omitempty"`
	LastApply *snapshotgc.Result `json:"last_apply,omitempty"`
}
type snapshotGCController struct {
	cfg snapshotGCConfig // immutable for this process; settings apply on restart
	mu sync.Mutex
	state snapshotGCState
	requests chan snapshotGCRequest
}
func newSnapshotGCController(c snapshotGCConfig)*snapshotGCController{
	if c.Mode==""{c,_=readSnapshotGCConfig(func(string)string{return ""})}
	return &snapshotGCController{cfg:c,state:snapshotGCState{State:"idle"},requests:make(chan snapshotGCRequest,1)}
}
func(g *snapshotGCController) reserve(req snapshotGCRequest)bool{
	g.mu.Lock();defer g.mu.Unlock()
	if g.state.State=="queued"||g.state.State=="running"{return false}
	g.state.State="queued";g.state.Action=req.Action;g.state.Error=""
	select{case g.requests<-req:return true;default:g.state.State="idle";return false}
}
func(g *snapshotGCController) view()snapshotGCState{g.mu.Lock();defer g.mu.Unlock();return g.state}
func(s *Server) snapshotGCStatus(w http.ResponseWriter,r *http.Request){
	if !s.authenticated(r){fail(w,403,"STORAGE_GC_ADMIN_REQUIRED");return}
	g:=s.snapshotGC;if g==nil||s.opt.Mode!="mirror"{fail(w,409,"STORAGE_GC_MIRROR_ONLY");return}
	total,free,known:=storageCapacity(s.store.Root)
	percent:=float64(0);if known&&total>0&&free<=total{percent=float64(total-free)*100/float64(total)}
	writeJSON(w,200,map[string]any{"config":g.cfg,"status":g.view(),"capacity_known":known,"capacity_bytes":total,"free_bytes":free,"used_percent":percent,
		"keep_versions":snapshotgc.Keep,"grace_seconds":int(snapshotgc.Grace.Seconds())})
}
func(s *Server) snapshotGCAction(w http.ResponseWriter,r *http.Request){
	if !s.authenticated(r){fail(w,403,"STORAGE_GC_ADMIN_REQUIRED");return}
	g:=s.snapshotGC;if g==nil||s.opt.Mode!="mirror"||g.cfg.Mode=="off"{fail(w,409,"STORAGE_GC_DISABLED");return}
	var req snapshotGCRequest
	if decode(w,r,&req)!=nil||(req.Action!="preview"&&req.Action!="apply"){fail(w,400,"INVALID_STORAGE_GC_REQUEST");return}
	if req.Action=="apply"{
		if g.cfg.Mode!="manual"&&g.cfg.Mode!="auto"{fail(w,409,"STORAGE_GC_PREVIEW_ONLY");return}
		last:=g.view()
		if last.Plan==nil||last.Plan.Current!=req.Current||last.Plan.PlanSHA256!=req.PlanSHA256||len(req.PlanSHA256)!=64{fail(w,409,"STORAGE_GC_PLAN_CHANGED");return}
	}
	if !g.reserve(req){fail(w,409,"STORAGE_GC_BUSY");return}
	writeJSON(w,202,g.view())
}
var errSnapshotGCDeferred=errors.New("snapshot GC deferred: writer, maintenance, memory pressure or snapshot changed")
func(s *Server) gcEligible()bool{
	if s.opt.Mode!="mirror"||s.syncer==nil||s.kubeRestarting.Load()||s.activationBlocked(){return false}
	if m:=s.store.Current();m.ID==""||m.Bulk!=nil{return false}
	if s.store.resourceManaged&&memoryPressureLevel(resourceSample())>=2{return false}
	return true
}
func(s *Server) gcSweep(ctx context.Context,p *snapshotgc.Plan)(snapshotgc.Result,error){
	var empty snapshotgc.Result
	// Never queue in front of foreground work. The syncer flag spans source
	// buffering, import batches and restore admission, not only DuckDB work.
	if !s.gcEligible()||s.store.waiting.Load()>0||!s.syncer.mu.TryLock(){return empty,errSnapshotGCDeferred}
	defer s.syncer.mu.Unlock()
	if s.syncer.status.Running||s.syncer.status.PGMaintenanceHold||s.syncer.activationPending||s.activationBlocked(){return empty,errSnapshotGCDeferred}
	select{case s.store.gate<-struct{}{}:defer s.store.release();default:return empty,errSnapshotGCDeferred}
	// No publication or maintenance writer can now start. Do not block new
	// HTTP admission during the scan; fence lease registration only for this
	// bounded sweep and recompute roots. Any older new lease aborts the plan.
	s.store.gcLeases.mu.Lock();defer s.store.gcLeases.mu.Unlock()
	roots:=s.store.gcRootsLocked()
	if roots.Current!=p.Stats.Current{return empty,errSnapshotGCDeferred}
	work,cancel:=context.WithTimeout(ctx,2*time.Second);defer cancel()
	return p.Sweep(work,roots,s.snapshotGC.cfg.Batch)
}
func(s *Server) executeSnapshotGC(ctx context.Context,req snapshotGCRequest){
	g:=s.snapshotGC
	g.mu.Lock();g.state.State="running";g.state.Action=req.Action;g.state.StartedAt=time.Now().Unix();g.state.FinishedAt=0;g.state.Error="";g.state.Result=nil;g.mu.Unlock()
	var plan *snapshotgc.Plan
	var result *snapshotgc.Result
	var err error
	if !s.gcEligible(){err=errSnapshotGCDeferred}else{
		roots:=s.store.gcRoots()
		work,cancel:=context.WithTimeout(ctx,20*time.Second)
		plan,err=snapshotgc.Build(work,s.store.Root,roots,time.Now());cancel()
		if err==nil&&req.Action=="apply"&&(req.Current!=plan.Stats.Current||req.PlanSHA256!=plan.Stats.PlanSHA256){err=errors.New("snapshot GC preview changed; preview again")}
		if err==nil&&(req.Action=="apply"||req.Action=="auto"){
			r,e:=s.gcSweep(ctx,plan);result=&r;err=e
		}
	}
	g.mu.Lock()
	g.state.FinishedAt=time.Now().Unix()
	if plan!=nil{v:=plan.Stats;g.state.Plan=&v}
	g.state.Result=result
	if result!=nil&&(result.RemovedManifests>0||result.RemovedParquet>0||result.RemovedDirs>0){
		g.state.LastApplyAt=time.Now().Unix();g.state.LastApply=result
	}
	switch{case err==nil:g.state.State="success"
	case errors.Is(err,errSnapshotGCDeferred):g.state.State="deferred";g.state.Error=err.Error()
	default:g.state.State="failed";g.state.Error=scrub(err.Error())}
	state:=g.state;g.mu.Unlock()
	if result!=nil||err!=nil&&!errors.Is(err,errSnapshotGCDeferred){log.Printf("analytics snapshot GC action=%s state=%s result=%+v error=%s",req.Action,state.State,result,state.Error)}
}
func(s *Server) runSnapshotGC(ctx context.Context){
	g:=s.snapshotGC
	if g==nil||s.opt.Mode!="mirror"||g.cfg.Mode=="off"{return}
	ticker:=time.NewTicker(30*time.Second);defer ticker.Stop()
	var last time.Time
	for{
		select{
		case <-ctx.Done():return
		case req:=<-g.requests:
			s.executeSnapshotGC(ctx,req);last=time.Now()
		case now:=<-ticker.C:
			interval:=time.Duration(g.cfg.IntervalSeconds)*time.Second
			total,free,known:=storageCapacity(s.store.Root)
			urgent:=known&&total>0&&free<=total&&float64(total-free)*100/float64(total)>=float64(g.cfg.UrgentPercent)
			state:=g.view()
			if state.State=="queued"||state.State=="running"{continue}
			// A large backlog is swept in small batches, never a multi-GiB
			// DuckDB operation. Retry after a short idle interval at high water.
			if g.cfg.Mode=="auto"&&(urgent||state.Result!=nil&&state.Result.More||state.State=="deferred"){interval=30*time.Second}
			if g.cfg.Mode!="auto"&&urgent{interval=min(interval,2*time.Minute)}
			if !last.IsZero()&&now.Sub(last)<interval{continue}
			action:="preview";if g.cfg.Mode=="auto"{action="auto"}
			// Reserve against a manual request atomically.
			g.mu.Lock()
			if g.state.State=="queued"||g.state.State=="running"{g.mu.Unlock();continue}
			g.state.State="running";g.mu.Unlock()
			s.executeSnapshotGC(ctx,snapshotGCRequest{Action:action});last=time.Now()
		}
	}
}
