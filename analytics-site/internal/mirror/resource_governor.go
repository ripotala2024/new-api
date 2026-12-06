package mirror

import (
	"context"
	"sync"
	"time"
)

// Control callers keep the existing gate order for configuration, restart,
// and restore. Engine jobs explicitly identify their task class.
type resourceTask uint8

const (
	resourceControl resourceTask = iota
	resourceSync
	resourceCustomer
	resourceQuery
	resourceExport
	resourceMaintenance
	resourceCount
	resourceWarm
)

func (t resourceTask) label() string {
	switch t {
	case resourceSync:
		return "sync"
	case resourceCustomer:
		return "customer"
	case resourceQuery:
		return "query"
	case resourceExport:
		return "export"
	case resourceMaintenance:
		return "maintenance"
	case resourceCount:
		return "count"
	case resourceWarm:
		return "warm"
	default:
		return "control"
	}
}

type resourceTaskKey struct{}

func withResourceTask(ctx context.Context, task resourceTask) context.Context {
	return context.WithValue(ctx, resourceTaskKey{}, task)
}

func taskFromContext(ctx context.Context, fallback resourceTask) resourceTask {
	if task, ok := ctx.Value(resourceTaskKey{}).(resourceTask); ok {
		return task
	}
	return fallback
}

func (s *Store) readTask(ctx context.Context, count bool) resourceTask {
	if s.resourceLane == "customer" {
		return resourceCustomer
	}
	if count {
		return resourceCount
	}
	if _, ok := ctx.Value(exportReadKey{}).(bool); ok {
		return resourceExport
	}
	if isRankWarm(ctx) {
		return resourceWarm
	}
	return taskFromContext(ctx, resourceQuery)
}

type resourceWaiter struct {
	gate chan struct{}
	task resourceTask
	at time.Time
}

// The two existing channels still enforce store exclusion (and are shared
// in stable mode). One governor arbitrates waiters and leases across them.
// No scheduler goroutine, new connection pool, or additional engine slot.
type resourceGovernor struct {
	mu sync.Mutex
	changed chan struct{}
	waiters []*resourceWaiter
	active map[string]resourceEngineLease
	refused uint64
}

type resourceEngineLease struct {
	Lane string `json:"lane"`
	Task string `json:"task"`
	Budget EngineBudget `json:"budget"`
	Since int64 `json:"since"`
}

func newResourceGovernor() *resourceGovernor {
	return &resourceGovernor{
		changed: make(chan struct{}),
		active: make(map[string]resourceEngineLease),
	}
}

func (g *resourceGovernor) signalLocked() {
	close(g.changed)
	g.changed = make(chan struct{})
}

func (g *resourceGovernor) signal() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.signalLocked()
}

// Sync and customer work share priority. Waiting export and maintenance
// gain one priority level every 15 seconds, up to the sync/customer tier.
// Counts and automatic warming remain best-effort low-priority work.
func taskPriority(task resourceTask, waited time.Duration) int {
	switch task {
	case resourceControl:
		return 0
	case resourceSync, resourceCustomer:
		return 1
	case resourceQuery:
		return 2
	case resourceExport, resourceMaintenance:
		p := 3
		if task == resourceMaintenance {
			p = 4
		}
		return max(1, p-int(waited/(15*time.Second)))
	case resourceCount:
		return 5
	default:
		return 6
	}
}

func (g *resourceGovernor) bestLocked(gate chan struct{}, now time.Time) *resourceWaiter {
	var best *resourceWaiter
	for _, w := range g.waiters {
		if w.gate != gate {
			continue
		}
		if best == nil || taskPriority(w.task, now.Sub(w.at)) < taskPriority(best.task, now.Sub(best.at)) {
			best = w
		}
	}
	return best
}

func (g *resourceGovernor) removeLocked(w *resourceWaiter) {
	for i, item := range g.waiters {
		if item == w {
			copy(g.waiters[i:],g.waiters[i+1:])
			g.waiters[len(g.waiters)-1]=nil
			g.waiters=g.waiters[:len(g.waiters)-1]
			break
		}
	}
	g.signalLocked()
}

func (g *resourceGovernor) acquire(ctx context.Context, gate chan struct{}, task resourceTask) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.mu.Lock()
	w := &resourceWaiter{gate:gate, task:task, at:time.Now()}
	g.waiters = append(g.waiters,w)
	g.signalLocked()
	for {
		if err := ctx.Err(); err != nil {
			g.removeLocked(w)
			g.mu.Unlock()
			return err
		}
		if g.bestLocked(gate,time.Now()) == w {
			select {
			case gate <- struct{}{}:
				g.removeLocked(w)
				g.mu.Unlock()
				return nil
			default:
			}
		}
		changed := g.changed
		g.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		g.mu.Lock()
	}
}

func (g *resourceGovernor) tryIdle(gate chan struct{}) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bestLocked(gate,time.Now()) != nil {
		return false
	}
	select {
	case gate <- struct{}{}:
		return true
	default:
		return false
	}
}

func (g *resourceGovernor) lease(ctx context.Context, lane string, task resourceTask, budget EngineBudget, sample ResourceSample, flexible bool) (EngineBudget,func(),error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return budget,nil,err
	}
	ceiling,_ := budgetCeiling(sample)
	used:=0
	for _, active := range g.active {
		used+=active.Budget.MemoryMB
	}
	remaining:=ceiling-used
	// Under pressure in larger pods, leave 1/8 of the hard limit and the
	// peer's full outstanding lease uncommitted. Some of that peer's memory
	// may already be in the working set: this is deliberately conservative.
	// For 1 GiB and smaller, retain the original pressure-admission policy
	// and the existing half-memory aggregate bound.
	work, limit, _:=workingSet(sample)
	if used>0 && work!=nil && limit!=nil && *limit>1<<30 && memoryPressureLevel(sample)>=1 {
		reserve:=*limit/8
		if *work>=*limit || *limit-*work<=reserve {
			remaining=0
		}else{
			headroom:=(*limit-*work-reserve)/1000000
			remaining=min(remaining,int(min(headroom,uint64(32768)))-used)
		}
	}
	_, duplicate:=g.active[lane]
	if duplicate || memoryPressureLevel(sample)>=4 || remaining<128 || budget.MemoryMB<128 || (!flexible && budget.MemoryMB>remaining) {
		g.refused++
		return budget,nil,errResourcePressure
	}
	budget.MemoryMB=min(budget.MemoryMB,remaining)
	g.active[lane]=resourceEngineLease{Lane:lane,Task:task.label(),Budget:budget,Since:time.Now().Unix()}
	var once sync.Once
	return budget,func(){
		once.Do(func(){
			g.mu.Lock()
			defer g.mu.Unlock()
			delete(g.active,lane)
			g.signalLocked()
		})
	},nil
}

func (s *Store) leaseEngine(ctx context.Context, budget EngineBudget, flexible bool) (EngineBudget,func(),error) {
	if s.governor == nil {
		return budget,func(){},nil
	}
	return s.governor.lease(ctx,s.resourceLane,taskFromContext(ctx,resourceQuery),budget,resourceSample(),flexible)
}

type resourceGovernorView struct {
	CeilingMB int `json:"ceiling_mb"`
	LeasedMB int `json:"leased_mb"`
	LeasedThreads int `json:"leased_threads"`
	Active []resourceEngineLease `json:"active"`
	Waiting map[string]int `json:"waiting"`
	Refused uint64 `json:"refused"`
}

func (g *resourceGovernor) view(sample ResourceSample) resourceGovernorView {
	g.mu.Lock()
	defer g.mu.Unlock()
	ceiling,_:=budgetCeiling(sample)
	v:=resourceGovernorView{CeilingMB:ceiling,Active:[]resourceEngineLease{},Waiting:map[string]int{},Refused:g.refused}
	for _,lane:=range []string{"admin","customer"} {
		if active,ok:=g.active[lane];ok {
			v.Active=append(v.Active,active)
			v.LeasedMB+=active.Budget.MemoryMB
			v.LeasedThreads+=active.Budget.Threads
		}
	}
	for _,w:=range g.waiters {
		v.Waiting[w.task.label()]++
	}
	return v
}
