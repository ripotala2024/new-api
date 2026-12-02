package mirror

import (
 "errors"
 "fmt"
 "os"
 "path/filepath"
)

// A second read-only Store has its own single DuckDB slot and scratch
// directory. All facts are immutable and the caller passes a pinned Manifest;
// this Store never loads, publishes or mutates CURRENT. The main process
// retains the only data-root writer lock.
func newCustomerReadLane(main *Store,b EngineBudget)(*Store,error){
 if b==(EngineBudget{}){b=EngineBudget{MemoryMB:128,Threads:1,SpillMB:256}}
 r:=resourceSample()
 if e:=validateEngineBudget(b,r);e!=nil{return nil,e}
 cap,_:=budgetCeiling(r)
 if b.Threads!=1||cap-b.MemoryMB<128{return nil,fmt.Errorf("%w: customer and administrator lanes need at least 128 MB each within aggregate ceiling",errEngineBudget)}
 work:=filepath.Join(main.Root,"self-query-work")
 if e:=os.MkdirAll(work,0700);e!=nil{return nil,e}
 real,e:=filepath.EvalSymlinks(work);if e!=nil||real!=work{return nil,errors.New("invalid customer query work directory")}
 // The main engine is capped even when a customer request is not running.
 // This reserves memory at admission, not a claim about actual process RSS.
 main.reservedMemoryMB=b.MemoryMB;main.reservedSpillMB=b.SpillMB
 lane:=&Store{Root:main.Root,WorkRoot:work,MemoryMB:b.MemoryMB,budget:b,gate:make(chan struct{},1),reservedSpillMB:main.Budget().SpillMB}
 return lane,nil
}
func customerMaintenance(st SyncStatus)bool{
 return st.Bulk.State=="running"||st.Bulk.State=="stopping"||(st.Running&&st.Paused)
}
func(s *Server) customerLaneStatus(m Manifest)map[string]any{
 if s.selfStore==nil{return map[string]any{"enabled":false}}
 isolation:="independent read-only DuckDB lane; shared CPU and physical IO"
 if s.selfStore.gate==s.store.gate{isolation="independent read-only lane; shared single heavy engine slot"}
 return map[string]any{"enabled":true,"budget":s.selfStore.Budget(),"engine":s.selfStore.EngineStatus(m),"pending":s.selfJobs.Pending(),"admin_effective_budget":s.store.Budget(),"isolation":isolation}
}
