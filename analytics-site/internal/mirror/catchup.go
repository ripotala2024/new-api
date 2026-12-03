package mirror

import (
 "context"
 "errors"
 "net/http"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/limits"
)

const defaultCatchupIO int64=4000000
const catchupOverlapSeconds int64=3600
var errCatchupNotNeeded=errors.New("snapshot is current or not initialized")

func validCatchupRate(n int64)bool{return n>=1000000&&n<=16000000}
func paceCatchupSource(ctx context.Context,pacer *limits.Limiter,n int)error{
 // Raw source bytes and normalized staging are charged separately.
 // The PG transaction has already closed; never pace inside it.
 for n>0{part:=n;if part>64*1024{part=64*1024}
  if e:=pacer.Wait(ctx,int64(part),1);e!=nil{return e};n-=part
 }
 return ctx.Err()
}
func catchupWindow(m Manifest,now int64)(from,to int64,err error){
 if m.ID==""||m.CoverageStart<=0||m.DataAsOf<m.CoverageStart||now-m.DataAsOf<60{return 0,0,errCatchupNotNeeded}
 from=m.DataAsOf-catchupOverlapSeconds
 if from<m.CoverageStart{from=m.CoverageStart}
 // The created-time window is separate from the task updated_at phase;
 // reserveBulkState preserves any earlier outstanding repair/handoff cursor.
 to=now-2
 if to-from>maxBulkDays*86400{to=from+maxBulkDays*86400}
 if !validBulkRange(from,to)||to<=m.DataAsOf{return 0,0,errBulkRange}
 return from,to,nil
}
type catchupRequest struct{
 ResumeID string `json:"resume_id,omitempty"`
 BatchSize *int `json:"batch_size,omitempty"`
 SourceTimeoutSeconds *int `json:"source_timeout_seconds,omitempty"`
 IOBytesPerSecond *int64 `json:"io_bytes_per_second,omitempty"`
 Resources *EngineBudget `json:"resources,omitempty"`
 AutoResume *bool `json:"auto_resume,omitempty"`
}

func(s *Server) defaultCatchupRate()int64{if s.opt.CatchupIO>0{return s.opt.CatchupIO};return defaultCatchupIO}
func(s *Server) defaultCatchupBatch()int{if s.opt.CatchupBatch>0{return s.opt.CatchupBatch};return defaultBulkBatchSize}
func (s *Server) startCatchup(w http.ResponseWriter,r *http.Request){
 if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
 if s.opt.Mode!="mirror"{fail(w,409,"DEMO_HAS_NO_PG_SYNC");return}
 var body catchupRequest
 if decode(w,r,&body)!=nil{fail(w,400,"INVALID_BULK_IMPORT");return}
 m:=s.store.Current()
 opt:=bulkRunOptions{Catchup:true,ExpectedSnapshot:m.ID,IOBytesPerSecond:s.defaultCatchupRate(),AutoResume:true,Budget:body.Resources,ResumeID:body.ResumeID,onReserved:s.jobs.stopWarm}
 batch:=s.defaultCatchupBatch()
 var from,to int64
 if body.ResumeID!=""{
  cp:=m.Bulk
  if !validBulkCheckpoint(cp)||!cp.Catchup||cp.ID!=body.ResumeID{fail(w,409,"BULK_CHECKPOINT_CHANGED");return}
  from,to=cp.From,cp.To
  opt.IOBytesPerSecond=cp.IOBytesPerSecond;opt.AutoResume=cp.AutoResume
  batch=cp.BatchSize
  if opt.Budget==nil{b:=cp.Budget;opt.Budget=&b}
 }else{
  if m.Bulk!=nil{fail(w,409,"BULK_CHECKPOINT_CHANGED");return}
  var e error;from,to,e=catchupWindow(m,time.Now().Unix())
  if e!=nil{fail(w,409,"CATCHUP_NOT_NEEDED");return}
 }
 if body.IOBytesPerSecond!=nil{opt.IOBytesPerSecond=*body.IOBytesPerSecond}
 if body.AutoResume!=nil{opt.AutoResume=*body.AutoResume}
 if body.BatchSize!=nil{batch=*body.BatchSize}
 if body.SourceTimeoutSeconds!=nil{if !validBulkSourceTimeout(*body.SourceTimeoutSeconds){fail(w,400,"INVALID_SOURCE_TIMEOUT");return};opt.SourceTimeoutSeconds=*body.SourceTimeoutSeconds}
 if !validCatchupRate(opt.IOBytesPerSecond){fail(w,400,"INVALID_CATCHUP_RATE");return}
 if batch<1||batch>MaxBatchRows{fail(w,400,"INVALID_BULK_BATCH_SIZE");return}
 job,e:=s.syncer.StartBulkImport(s.jobContext,from,to,batch,s.queueWarm,opt)
 switch{
 case errors.Is(e,errBulkBusy):fail(w,409,"SYNC_BUSY")
 case errors.Is(e,errBulkPause):fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST")
 case errors.Is(e,errBulkCheckpoint):fail(w,409,"BULK_CHECKPOINT_CHANGED")
 case errors.Is(e,errEngineBudget):fail(w,400,"UNSAFE_ENGINE_BUDGET")
 case errors.Is(e,errSpillSpace):fail(w,507,"SPILL_DISK_LOW")
 case errors.Is(e,errBulkRange):fail(w,409,"CATCHUP_NOT_NEEDED")
 case e!=nil:fail(w,503,"BULK_IMPORT_START_FAILED")
 default:writeJSON(w,202,job)
 }
}
