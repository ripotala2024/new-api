package mirror

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxLogExportJobs = 32
	maxLogExportBytes int64 = 48 << 30
	logExportPartBytes int64 = 64 << 20
	logExportRetention = 24*time.Hour
	logExportTimeout = 6*time.Hour
)
var (
	errLogExportBusy = errors.New("LOG_EXPORT_BUSY")
	errLogExportFull = errors.New("LOG_EXPORT_STORAGE_LIMIT")
	errLogExportNotFound = errors.New("LOG_EXPORT_NOT_FOUND")
	errLogExportState = errors.New("LOG_EXPORT_NOT_ACTIVE")
	errLogExportInvalid = errors.New("INVALID_LOG_EXPORT")
	errLogExportJournal = errors.New("LOG_EXPORT_JOURNAL_FAILED")
)

type LogExportJob struct {
	ID string `json:"id"`
	Query Query `json:"query"`
	Currency Currency `json:"currency"`
	State string `json:"state"`
	Phase string `json:"phase"`
	Rows int64 `json:"rows"`
	Bytes int64 `json:"bytes"`
	Name string `json:"name,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Error string `json:"error,omitempty"`
	CreatedAt int64 `json:"created_at"`
	UpdatedAt int64 `json:"updated_at"`
	ExpiresAt int64 `json:"expires_at,omitempty"`
 ResumeVersion int `json:"resume_version,omitempty"`
 SnapshotHash string `json:"snapshot_sha256,omitempty"`
 Restarts int `json:"restarts,omitempty"`
}
type logExportJournal struct {
	Version int `json:"version"`
	Jobs []LogExportJob `json:"jobs"`
}

type LogExportService struct {
	store *Store
	root string
	mu sync.Mutex
	jobs map[string]LogExportJob
	active string
	cancel context.CancelFunc
	done chan struct{}
	closed bool
	broken bool
}

func validLogExportID(id string) bool {
	if len(id)!=28 || !strings.HasPrefix(id,"log-"){return false}
	_,err:=hex.DecodeString(id[4:])
	return err==nil && id==strings.ToLower(id)
}
func logExportActive(state string)bool{return state=="queued"||state=="running"||state=="canceling"}
func logExportFilename(name string)bool{return name=="analytics-logs.csv"||name=="analytics-logs.zip"}
func validLogExportQuery(q Query,c Currency)bool{
	if q.Category!="common"||!validAnalyticsBillID(q.SnapshotID)||q.Start<946684800||q.End>4102444800||q.End<=q.Start||q.End-q.Start>366*86400||len(q.Filters)>16{return false}
	if c.QuotaPerUnit<=0||math.IsNaN(c.QuotaPerUnit)||math.IsInf(c.QuotaPerUnit,0)||c.Rate<=0||math.IsNaN(c.Rate)||math.IsInf(c.Rate,0){return false}
	for _,v:=range q.Filters{if len(v)>512{return false}}
	_,e:=plan(q)
	return e==nil
}

// Startup runs before accepting HTTP requests, with the service's exclusive
// data-root lock. Jobs store only pinned query/currency and artifact metadata.
func NewLogExportService(store *Store)(*LogExportService,error){
	if store==nil{return nil,errLogExportInvalid}
	root:=filepath.Join(store.Root,"log-exports")
	if e:=os.Mkdir(root,0700);e!=nil&&!errors.Is(e,os.ErrExist){return nil,e}
	info,e:=os.Lstat(root)
	if e!=nil{return nil,e}
	if !info.IsDir()||info.Mode().Perm()&0077!=0{return nil,errLogExportJournal}
	s:=&LogExportService{store:store,root:root,jobs:map[string]LogExportJob{}}
	path:=filepath.Join(root,"jobs.json")
	info,e=os.Lstat(path)
	if errors.Is(e,os.ErrNotExist){return s,nil}
	if e!=nil{return nil,e}
	if !info.Mode().IsRegular()||info.Size()>4<<20||info.Mode().Perm()&0077!=0{return nil,errLogExportJournal}
	raw,e:=os.ReadFile(path);if e!=nil{return nil,e}
	var journal logExportJournal
	if json.Unmarshal(raw,&journal)!=nil||journal.Version!=1||len(journal.Jobs)>maxLogExportJobs{return nil,errLogExportJournal}
	now:=time.Now().Unix()
	changed:=false
 recovering:=0
	for _,j:=range journal.Jobs{
		if !validLogExportID(j.ID)||!validLogExportQuery(j.Query,j.Currency)||j.Bytes<0||j.Bytes>maxLogExportBytes||j.Rows<0{return nil,errLogExportJournal}
		if _,exists:=s.jobs[j.ID];exists{return nil,errLogExportJournal}
		switch{
  case logExportActive(j.State):
   if j.ResumeVersion==logExportResumeVersion&&j.State!="canceling"&&validExportDigest(j.SnapshotHash)&&j.Restarts>=0&&j.Restarts<maxLogExportRestarts&&j.CreatedAt>0&&j.CreatedAt<=now&&now-j.CreatedAt<int64(logExportTimeout/time.Second){
    recovering++
    if recovering>1{return nil,errLogExportJournal}
    j.State,j.Phase,j.Error="queued","recovering",""
    j.Rows,j.Bytes,j.ExpiresAt=0,0,0
    j.Name,j.SHA256="",""
    j.Restarts++
    j.UpdatedAt=now
   }else{
    if e=s.removeJobFiles(j.ID);e!=nil{return nil,e}
    j.State,j.Phase,j.Error="canceled","done","LOG_EXPORT_INTERRUPTED"
    j.Name,j.SHA256,j.Bytes="","",0
    j.UpdatedAt,j.ExpiresAt=now,now+int64(logExportRetention/time.Second)
   }
   changed=true
		case j.State=="succeeded":
			digest,de:=hex.DecodeString(j.SHA256)
			if !logExportFilename(j.Name)||de!=nil||len(digest)!=32||j.ExpiresAt<=0{return nil,errLogExportJournal}
   if j.ResumeVersion==logExportResumeVersion{
    if e=cleanLogExportAttempt(filepath.Join(s.root,j.ID),true);e!=nil{return nil,e}
   }
		case j.State=="failed"||j.State=="canceled":
			if e=s.removeJobFiles(j.ID);e!=nil{return nil,e}
		default:return nil,errLogExportJournal
		}
		s.jobs[j.ID]=j
	}
	if changed{if e=s.saveLocked();e!=nil{return nil,e}}
	if e=s.pruneLocked(now);e!=nil{return nil,e}
	return s,nil
}
func (s *LogExportService) removeJobFiles(id string)error{
	if !validLogExportID(id){return errLogExportInvalid}
	path:=filepath.Join(s.root,id)
	st,e:=os.Lstat(path)
	if errors.Is(e,os.ErrNotExist){return nil}
	if e!=nil{return e}
	if !st.IsDir(){return errLogExportJournal}
	return os.RemoveAll(path)
}
func (s *LogExportService) saveLocked()error{
	journal:=logExportJournal{Version:1,Jobs:make([]LogExportJob,0,len(s.jobs))}
	for _,j:=range s.jobs{journal.Jobs=append(journal.Jobs,j)}
	sort.Slice(journal.Jobs,func(i,j int)bool{return journal.Jobs[i].ID<journal.Jobs[j].ID})
	if e:=durableJSON(filepath.Join(s.root,"jobs.json"),journal);e!=nil{
		// The atomic rename may have happened before a directory fsync error.
		// Fence new mutations until restart reconciles the durable journal.
		s.broken=true
		log.Printf("analytics log export journal write failed: %v",e)
		return errLogExportJournal
	}
	return nil
}
func (s *LogExportService) pruneLocked(now int64)error{
	if s.broken{return errLogExportJournal}
	changed:=false
	for id,j:=range s.jobs{
		if id==s.active||logExportActive(j.State)||j.ExpiresAt<=0||j.ExpiresAt>now{continue}
		if e:=s.removeJobFiles(id);e!=nil{return e}
		delete(s.jobs,id)
		changed=true
	}
	if changed{return s.saveLocked()}
	return nil
}
func (s *LogExportService) Prune()error{
	s.mu.Lock();defer s.mu.Unlock()
	return s.pruneLocked(time.Now().Unix())
}
func (s *LogExportService) List()[]LogExportJob{
	s.mu.Lock();defer s.mu.Unlock()
	out:=make([]LogExportJob,0,len(s.jobs))
	for _,j:=range s.jobs{out=append(out,j)}
	sort.Slice(out,func(i,j int)bool{if out[i].CreatedAt==out[j].CreatedAt{return out[i].ID>out[j].ID};return out[i].CreatedAt>out[j].CreatedAt})
	return out
}
func (s *LogExportService) Get(id string)(LogExportJob,bool){
	s.mu.Lock();defer s.mu.Unlock()
	j,ok:=s.jobs[id];return j,ok
}
func (s *LogExportService) Busy()bool{
	if s==nil{return false}
	s.mu.Lock();defer s.mu.Unlock()
	return s.active!=""
}
func sameLogExport(a LogExportJob,q Query,c Currency)bool{
	if a.Currency!=c||a.Query.SnapshotID!=q.SnapshotID||a.Query.Category!=q.Category||a.Query.Start!=q.Start||a.Query.End!=q.End||len(a.Query.Filters)!=len(q.Filters){return false}
	for k,v:=range q.Filters{if av,ok:=a.Query.Filters[k];!ok||av!=v{return false}}
	return true
}

// The request already holds a snapshot GC scope. Register the detached
// worker's lease before returning, and never resolve the snapshot again
// from a short-lived query ID. A single active job bounds worker growth.
func (s *LogExportService) Start(parent context.Context,m Manifest,q Query,c Currency)(LogExportJob,error){
	if m.ID!=q.SnapshotID||!validLogExportQuery(q,c){return LogExportJob{},errLogExportInvalid}
	s.mu.Lock();defer s.mu.Unlock()
	if s.closed||parent.Err()!=nil{return LogExportJob{},context.Canceled}
	if s.broken{return LogExportJob{},errLogExportJournal}
	if s.active!=""{
		j:=s.jobs[s.active]
		if logExportActive(j.State)&&j.State!="canceling"&&sameLogExport(j,q,c){return j,nil}
		return LogExportJob{},errLogExportBusy
	}
	now:=time.Now().Unix()
	if e:=s.pruneLocked(now);e!=nil{return LogExportJob{},e}
 for _,j:=range s.jobs{if logExportActive(j.State){return LogExportJob{},errLogExportBusy}}
	if len(s.jobs)>=maxLogExportJobs{return LogExportJob{},errLogExportFull}
	retained,e:=s.retainedBytesLocked();if e!=nil{return LogExportJob{},e}
	if e:=checkFree(s.root);e!=nil{return LogExportJob{},errSpillSpace}
	var idBytes [12]byte
	if _,e:=rand.Read(idBytes[:]);e!=nil{return LogExportJob{},e}
	id:="log-"+hex.EncodeToString(idBytes[:])
	q.Preset="custom"
	// Copy the filter map so the detached job owns the submitted scope.
	if q.Filters!=nil{filters:=make(map[string]string,len(q.Filters));for k,v:=range q.Filters{filters[k]=v};q.Filters=filters}
	manifestHash,e:=exportFingerprint(m);if e!=nil{return LogExportJob{},e}
 job:=LogExportJob{ID:id,Query:q,Currency:c,State:"queued",Phase:"queued",CreatedAt:now,UpdatedAt:now,ResumeVersion:logExportResumeVersion,SnapshotHash:manifestHash}
	s.jobs[id]=job
	if e:=s.saveLocked();e!=nil{delete(s.jobs,id);return LogExportJob{},e}
 s.startWorkerLocked(parent,m,job,retained)
 return job,nil
}
func(s *LogExportService)retainedBytesLocked()(int64,error){
 var retained int64
 for _,j:=range s.jobs{
  if j.State=="succeeded"{
   if j.Bytes<0||retained>maxLogExportBytes-j.Bytes{return 0,errLogExportFull}
   retained+=j.Bytes
  }
 }
 if retained>maxLogExportBytes-logExportPartBytes{return 0,errLogExportFull}
 return retained,nil
}

// Called after resource stores are configured but before accepting requests
// or launching snapshot GC. Acquire the lease before returning.
func(s *LogExportService)ResumeInterrupted(parent context.Context,allow bool)error{
 s.mu.Lock();defer s.mu.Unlock()
 if s.closed||parent.Err()!=nil{return context.Canceled}
 if s.broken{return errLogExportJournal}
 if s.active!=""{return errLogExportBusy}
 for id,j:=range s.jobs{
  if j.State!="queued"||j.Phase!="recovering"{continue}
  retained,e:=s.retainedBytesLocked()
  if !allow||e!=nil{
   if e=s.removeJobFiles(id);e!=nil{return e}
   j.State,j.Phase,j.Error="failed","done","LOG_EXPORT_INTERRUPTED"
   j.UpdatedAt=time.Now().Unix();j.ExpiresAt=j.UpdatedAt+int64(logExportRetention/time.Second)
   s.jobs[id]=j
   return s.saveLocked()
  }
  s.startWorkerLocked(parent,Manifest{},j,retained)
  break
 }
 return nil
}
func(s *LogExportService)startWorkerLocked(parent context.Context,m Manifest,job LogExportJob,retained int64){
 release:=s.store.beginGCScope(job.Query.SnapshotID)
 ctx,cancel:=context.WithDeadline(parent,time.Unix(job.CreatedAt,0).Add(logExportTimeout))
 s.active,s.cancel,s.done=job.ID,cancel,make(chan struct{})
 done:=s.done
 go func(){
  defer func(){
   release()
   cancel()
   s.mu.Lock()
   defer s.mu.Unlock()
   s.active,s.cancel="",nil
   close(done)
  }()
  s.run(ctx,m,job,retained)
 }()
}


func (s *LogExportService) Cancel(id string)(LogExportJob,error){
	s.mu.Lock();defer s.mu.Unlock()
	j,ok:=s.jobs[id];if !ok{return j,errLogExportNotFound}
	if s.active!=id||!logExportActive(j.State){return j,errLogExportState}
	if j.State!="canceling"{
		j.State,j.Phase,j.UpdatedAt="canceling","canceling",time.Now().Unix()
		s.jobs[id]=j
		e:=s.saveLocked()
  s.cancel()
  if e!=nil{return j,e}
	}
	return j,nil
}
func (s *LogExportService) Delete(id string)error{
	s.mu.Lock();defer s.mu.Unlock()
	if s.broken{return errLogExportJournal}
	j,ok:=s.jobs[id];if !ok{return errLogExportNotFound}
	if id==s.active||logExportActive(j.State){return errLogExportBusy}
	if e:=s.removeJobFiles(id);e!=nil{return e}
	delete(s.jobs,id)
	return s.saveLocked()
}
func (s *LogExportService) Close(ctx context.Context)error{
	s.mu.Lock();s.closed=true
	if s.cancel!=nil{s.cancel()}
	done:=s.done;s.mu.Unlock()
	if done==nil{return nil}
	select{case <-done:return nil;case <-ctx.Done():return ctx.Err()}
}

// Intermediate progress is bounded in memory; queued and terminal state are
// durable. There is no per-row journal fsync or materialized result slice.
func (s *LogExportService) progress(id,phase string,rows int64){
	s.mu.Lock();defer s.mu.Unlock()
	j:=s.jobs[id]
	if j.State=="canceling"{return}
	j.State,j.Phase,j.Rows,j.UpdatedAt="running",phase,rows,time.Now().Unix()
	s.jobs[id]=j
}
func (s *LogExportService) run(ctx context.Context,m Manifest,job LogExportJob,retained int64){
 var name,digest string
 var rows,size int64
 var e error
 if m.ID==""{
  s.progress(job.ID,"recovering",0)
  m,e=s.store.loadPinnedLogManifest(ctx,job)
 }
 if e==nil{
  s.progress(job.ID,"scanning",0)
  name,rows,size,digest,e=s.generate(ctx,m,job,retained)
 }
 s.mu.Lock()
 defer s.mu.Unlock()
 j:=s.jobs[job.ID]
 j.Rows=rows
 j.UpdatedAt=time.Now().Unix()
 j.ExpiresAt=j.UpdatedAt+int64(logExportRetention/time.Second)
 j.Phase="done"
 // User cancellation is persisted before signaling. Process shutdown
 // leaves the original job and committed scan receipts recoverable.
 if errors.Is(ctx.Err(),context.Canceled)&&j.State!="canceling"&&j.ResumeVersion==logExportResumeVersion&&!s.broken{
  j.State,j.Phase,j.Error="queued","recovering",""
  j.Rows,j.Bytes,j.ExpiresAt=0,0,0
  j.Name,j.SHA256="",""
 }else if e==nil&&ctx.Err()==nil&&j.State!="canceling"&&!s.broken{
  j.State,j.Name,j.Bytes,j.SHA256="succeeded",name,size,digest
 }else{
  switch{
  case errors.Is(ctx.Err(),context.Canceled)||j.State=="canceling":j.State,j.Error="canceled","LOG_EXPORT_CANCELED"
  case errors.Is(ctx.Err(),context.DeadlineExceeded):j.State,j.Error="failed","LOG_EXPORT_TIMEOUT"
  case errors.Is(e,errLogExportSnapshot):j.State,j.Error="failed","LOG_EXPORT_SNAPSHOT_UNAVAILABLE"
  case errors.Is(e,errExportCheckpoint):j.State,j.Error="failed","LOG_EXPORT_CHECKPOINT_INVALID"
  default:j.State,j.Error="failed","EXPORT_BUDGET_OR_QUERY_FAILED"
  }
  j.Name,j.Bytes,j.SHA256="",0,""
  if e!=nil{log.Printf("analytics log export %s failed: %s (%T)",job.ID,queryError(e),e)}
  if cleanup:=s.removeJobFiles(job.ID);cleanup!=nil{log.Printf("analytics log export %s cleanup failed: %v",job.ID,cleanup);s.broken=true}
 }
 s.jobs[job.ID]=j
 if e=s.saveLocked();e!=nil{
  // Do not expose success if the journal did not commit reliably.
  j.State,j.Phase,j.Error="failed","done","LOG_EXPORT_JOURNAL_FAILED"
  j.Name,j.Bytes,j.SHA256="",0,""
  s.jobs[job.ID]=j
 }else if j.State=="succeeded"&&j.ResumeVersion==logExportResumeVersion{
  // Only after terminal metadata commits can the receipts be discarded.
  if cleanup:=cleanLogExportAttempt(filepath.Join(s.root,j.ID),true);cleanup!=nil{
   s.broken=true
   log.Printf("analytics log export %s committed checkpoint cleanup failed: %v",j.ID,cleanup)
  }
 }
}

type logExportWriter struct{
	ctx context.Context
	dir string
	w io.Writer
}
func(w logExportWriter)Write(p []byte)(int,error){
	if e:=w.ctx.Err();e!=nil{return 0,e}
	if e:=checkFree(w.dir);e!=nil{return 0,e}
	return w.w.Write(p)
}

func(s *LogExportService)generate(ctx context.Context,m Manifest,job LogExportJob,retained int64)(name string,rows,size int64,digest string,err error){
	dir:=filepath.Join(s.root,job.ID)
	if err=cleanLogExportAttempt(dir,false);err!=nil{return}
 if err=syncBillDir(s.root);err!=nil{return}
 if job.ResumeVersion==logExportResumeVersion{ctx=context.WithValue(ctx,exportCheckpointKey{},filepath.Join(dir,"scan"))}
	budget:=&analyticsBillBudget{limit:maxLogExportBytes,used:retained}
	// The existing partitioner spools at most one 64 MiB CSV part. Reserve
	// it alongside sort runs and the final artifact in the same budget.
	if err=budget.reserve(logExportPartBytes);err!=nil{return}
	stage:=filepath.Join(dir,"output.tmp")
	writer,e:=newAnalyticsBillBudgetWriter(stage,maxLogExportBytes,budget)
	if e!=nil{err=e;return}
	defer writer.file.Close()
	last:=time.Now()
	archive,e:=writePartitionedCSV(ctx,logExportWriter{ctx,dir,writer},dir,exportHeader,50000,logExportPartBytes,func()error{return checkFree(dir)},func(emit func([]string)error)error{
		return s.store.exportRowsWithBudget(ctx,m,job.Query,job.Currency,dir,budget,func(row []string)error{
			if e:=emit(row);e!=nil{return e}
			rows++
			if rows==1||rows%4096==0||time.Since(last)>=time.Second{s.progress(job.ID,"writing",rows);last=time.Now()}
			return nil
		})
	})
	if e!=nil{err=e;return}
	if err=ctx.Err();err!=nil{return}
	s.progress(job.ID,"finalizing",rows)
	size,digest,err=writer.finish();if err!=nil{return}
	name="analytics-logs.csv";if archive{name="analytics-logs.zip"}
	if err=os.Rename(stage,filepath.Join(dir,name));err!=nil{return}
	err=syncBillDir(dir)
	return
}

// Open while holding the job lock so expiry/deletion cannot race the
// initial open. ServeContent can subsequently stream from the open fd.
func(s *LogExportService)Open(id string)(LogExportJob,*os.File,error){
	s.mu.Lock();defer s.mu.Unlock()
	j,ok:=s.jobs[id]
	if !ok||!validLogExportID(id){return j,nil,errLogExportNotFound}
	if s.broken||j.State!="succeeded"||j.ExpiresAt<=time.Now().Unix()||!logExportFilename(j.Name){return j,nil,errLogExportState}
	dir:=filepath.Join(s.root,id)
	st,e:=os.Lstat(dir)
	if e!=nil||!st.IsDir(){return j,nil,errLogExportNotFound}
	path:=filepath.Join(dir,j.Name)
	st,e=os.Lstat(path)
	if e!=nil||!st.Mode().IsRegular()||st.Size()!=j.Bytes{return j,nil,errLogExportNotFound}
	f,e:=os.Open(path)
	if e!=nil{return j,nil,e}
	return j,f,nil
}

func(s *LogExportService)runPrune(ctx context.Context){
	t:=time.NewTicker(15*time.Minute);defer t.Stop()
	for{select{
	case <-ctx.Done():return
	case <-t.C:if e:=s.Prune();e!=nil{log.Printf("analytics log export expiry cleanup: %v",e)}
	}}
}

