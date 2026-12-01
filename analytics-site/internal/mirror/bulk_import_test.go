package mirror

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
 "sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/config"
)

type bulkTestRow struct {
	cursor Cursor
	row Row
}

type bulkFixture struct {
	rows map[string][]bulkTestRow
	onPull func(string, string, Cursor, int64, int) error
}

func (*bulkFixture) Validate() error { return nil }
func (*bulkFixture) Inventory(context.Context) (map[string]bool, error) {
	return map[string]bool{"common":true, "login":true, "drawing":true, "task":true, "channels":true, "users":true}, nil
}
func (f *bulkFixture) Pull(ctx context.Context, kind, mode string, after Cursor, cutoff int64, limit int) (Page, error) {
	if err := ctx.Err(); err != nil { return Page{}, err }
	if f.onPull != nil {
		if err := f.onPull(kind, mode, after, cutoff, limit); err != nil { return Page{}, err }
	}
	page := Page{Exhausted:true, Next:after}
	items:=f.rows[kind]
 if kind=="task"&&mode=="updated"{
  items=append([]bulkTestRow(nil),items...)
  for i:=range items{items[i].cursor=Cursor{Stamp:items[i].row.UpdatedAt,ID:items[i].row.ID}}
  sort.Slice(items,func(i,j int)bool{a,b:=items[i].cursor,items[j].cursor;return a.Stamp<b.Stamp||a.Stamp==b.Stamp&&a.ID<b.ID})
 }
	for _, item := range items {
		p := item.cursor
		if p.Stamp < after.Stamp || (p.Stamp == after.Stamp && p.ID <= after.ID) || p.Stamp >= cutoff { continue }
		if len(page.Rows) == limit {
			page.Exhausted = false
			break
		}
		page.Rows = append(page.Rows, item.row)
		page.Positions = append(page.Positions,p)
		page.Next = p
	}
	if page.Exhausted { page.Next = Cursor{Stamp:cutoff} }
	return page, nil
}

func fixtureRow(t *testing.T, kind string, epoch, id int64) bulkTestRow {
	t.Helper()
	stamp := epoch * specs[kind].Scale
	r := Row{ID:id, CreatedAt:epoch, SubmitTime:stamp, Type:2, UserID:1, Quota:10, ModelName:"fixture"}
	if err := r.Normalize(kind, "bulk-test", false); err != nil { t.Fatal(err) }
	return bulkTestRow{Cursor{Stamp:stamp, ID:id}, r}
}

func TestBulkImportPaginationAndReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	from := time.Date(2024,10,1,0,0,0,0,tz).Unix()
	to := from + 2*86400
	store, err := NewStore(t.TempDir(), 400, from+86400)
	if err != nil { t.Fatal(err) }
	s := NewSyncer(store, Source{}, config.Config{}, 30)
	s.Pause(true)
	f := &bulkFixture{rows:map[string][]bulkTestRow{}}
	for _, kind := range kinds {
		f.rows[kind] = []bulkTestRow{fixtureRow(t,kind,from,1), fixtureRow(t,kind,to,99)}
	}
	// Three source rows share the same timestamp: a stamp-only cursor would lose one.
	f.rows["common"] = []bulkTestRow{
		fixtureRow(t,"common",from,1), fixtureRow(t,"common",from,2),
		fixtureRow(t,"common",from,3), fixtureRow(t,"common",to,99),
	}
	calls := map[string]int{}
	f.onPull = func(kind, mode string, after Cursor, cutoff int64, limit int) error {
		calls[kind]++
		if !kindValid(kind) || mode != "created" || cutoff != to*specs[kind].Scale || limit != 2 {
			t.Fatalf("bad pull: %s %s %+v %d %d", kind,mode,after,cutoff,limit)
		}
		if !s.Status().Running || !s.Status().Paused { t.Fatal("bulk did not reserve writer") }
		if _, e := s.Once(ctx); e == nil { t.Fatal("ordinary sync ran concurrently") }
		if _, e := s.BulkImport(ctx,from,to,2); !errors.Is(e,errBulkBusy) { t.Fatalf("concurrent bulk: %v", e) }
		if calls[kind] == 1 && after != (Cursor{Stamp:from*specs[kind].Scale}) { t.Fatalf("initial cursor: %+v",after) }
		if kind == "common" && calls[kind] == 2 {
			if after.ID != 2 || store.Current().ID == "" || s.Status().Rows != 2 { t.Fatal("first page not committed before next pull") }
			if store.Current().DataAsOf != 0 { t.Fatal("partial scan advanced coverage") }
		}
		return nil
	}
	n, err := s.bulkImport(ctx,f,from,to,2)
	if err != nil || n != 6 { t.Fatalf("rows=%d err=%v",n,err) }
	if calls["common"] != 2 || len(calls) != 4 { t.Fatalf("calls=%v",calls) }
	m := store.Current()
	if m.CoverageStart != from || m.DataAsOf != to { t.Fatalf("coverage=%+v",m) }
	for _, kind := range kinds {
		p := m.Progress[kind]
		if p.New != (Cursor{Stamp:to*specs[kind].Scale}) || p.AsOf != to { t.Fatalf("%s progress=%+v",kind,p) }
	}
	if status:=s.Status(); status.Running || !status.Paused || status.Rows!=6 || status.LastError!="" { t.Fatalf("status=%+v",status) }
	// Replaying the range must not create duplicate logical rows.
	f.onPull = nil
	if n, err = s.bulkImport(ctx,f,from,to,2); err != nil || n != 6 { t.Fatalf("replay=%d %v",n,err) }
	current := store.Current()
	for _, kind := range kinds {
		want := int64(1)
		if kind == "common" { want = 3 }
		err = store.Read(ctx, func(db *sql.DB) error {
			var count int64
			e := db.QueryRowContext(ctx,"SELECT count(*) FROM "+store.relation(current,kind,from,to,false)).Scan(&count)
			if e == nil && count != want { t.Fatalf("%s logical count=%d want=%d",kind,count,want) }
			return e
		})
		if err != nil { t.Fatal(err) }
	}
	reloaded, err := NewStore(store.Root,400,from+86400)
	if err != nil { t.Fatal(err) }
	if reloaded.Current().CoverageStart != from || reloaded.Current().DataAsOf != to { t.Fatal("coverage not persisted") }
}

func TestBulkImportPartialFailure(t *testing.T) {
	from := time.Date(2024,10,1,0,0,0,0,tz).Unix()
	to := from + 86400
	store, err := NewStore(t.TempDir(),400,from)
	if err != nil { t.Fatal(err) }
	s := NewSyncer(store,Source{},config.Config{},30)
	f := &bulkFixture{rows:map[string][]bulkTestRow{"common":{fixtureRow(t,"common",from,1),fixtureRow(t,"common",from,2)}}}
	f.onPull = func(kind, mode string, after Cursor, cutoff int64, limit int) error {
		if after.ID == 1 { return errors.New("fixture failure") }
		return nil
	}
	n, err := s.bulkImport(context.Background(),f,from,to,1)
	if err == nil || n != 1 { t.Fatalf("rows=%d err=%v",n,err) }
	m := store.Current()
	if m.ID == "" || m.DataAsOf != 0 || len(m.Progress) != 0 { t.Fatalf("partial snapshot=%+v",m) }
	if status:=s.Status(); status.Running || status.Rows!=1 || status.LastError=="" { t.Fatalf("status=%+v",status) }
	runs:=s.Runs()
	if len(runs)!=1 || runs[0].Result!="failed" || runs[0].Rows!=1 { t.Fatalf("runs=%+v",runs) }
}

func TestBulkCoverageDoesNotSkipGaps(t *testing.T) {
	start:=int64(1700000000)
	end:=start+86400
	old:=Manifest{CoverageStart:start,DataAsOf:end,Progress:map[string]Progress{}}
	for _,kind:=range kinds {
		old.Progress[kind]=Progress{New:Cursor{Stamp:end*specs[kind].Scale},AsOf:end,HistoryCheckedAt:start}
	}
	for _, window := range [][2]int64{{start-2*86400,start-86400},{end+86400,end+2*86400}} {
		p,asOf,coverage:=bulkCoverage(old,window[0],window[1])
		if asOf!=end || coverage!=start || !reflect.DeepEqual(p,old.Progress) { t.Fatalf("gap incorrectly certified: %v %d %d",p,asOf,coverage) }
	}
	p,asOf,coverage:=bulkCoverage(old,start-86400,end+86400)
	if asOf!=end+86400 || coverage!=start-86400 { t.Fatalf("connected coverage=%d..%d",coverage,asOf) }
	for _,kind:=range kinds {
		if p[kind].New.Stamp!=(end+86400)*specs[kind].Scale || p[kind].HistoryCheckedAt!=start { t.Fatalf("%s %+v",kind,p[kind]) }
	}
}

func TestBulkImportHTTPValidation(t *testing.T) {
	store,err:=NewStore(t.TempDir(),400,1700000000)
	if err!=nil { t.Fatal(err) }
	syncer:=NewSyncer(store,Source{},config.Config{},30)
	server,err:=NewServer(Options{Mode:"mirror"},store,syncer,nil,fstest.MapFS{})
	if err!=nil { t.Fatal(err) }
	post:=func(body string, auth, action bool)*httptest.ResponseRecorder{
		r:=httptest.NewRequest(http.MethodPost,apiPrefix+"/admin/bulk-import",strings.NewReader(body))
		if auth { r.AddCookie(&http.Cookie{Name:"analytics_session",Value:server.session()}) }
		if action { r.Header.Set("X-Analytics-Action","1") }
		w:=httptest.NewRecorder()
		server.ServeHTTP(w,r)
		return w
	}
	valid:=`{"from_date":"2024-10-01","to_date":"2024-11-27"}`
	if w:=post(valid,false,true);w.Code!=401 { t.Fatalf("unauthenticated=%d",w.Code) }
	if w:=post(valid,true,false);w.Code!=403 { t.Fatalf("missing action header=%d",w.Code) }
	for _,tc:=range []struct{body,code string}{
		{`{"from_date":"2024/10/01","to_date":"2024-11-27"}`,"INVALID_BULK_DATE_RANGE"},
		{`{"from_date":"2024-10-1","to_date":"2024-11-27"}`,"INVALID_BULK_DATE_RANGE"},
		{`{"from_date":"2024-02-30","to_date":"2024-11-27"}`,"INVALID_BULK_DATE_RANGE"},
		{`{"from_date":"2024-10-01","to_date":"2024-10-01"}`,"INVALID_BULK_DATE_RANGE"},
		{`{"from_date":"2024-10-02","to_date":"2024-10-01"}`,"INVALID_BULK_DATE_RANGE"},
		{`{"from_date":"2024-01-01","to_date":"2025-01-01"}`,"INVALID_BULK_DATE_RANGE"},
		{`{"from_date":"2024-10-01","to_date":"2024-11-27","batch_size":10001}`,"INVALID_BULK_BATCH_SIZE"},
		{`{"from_date":"2024-10-01","to_date":"2024-11-27","batch_size":0}`,"INVALID_BULK_BATCH_SIZE"},
		{`{"from_date":"2024-10-01","to_date":"2024-11-27","batch_size":-1}`,"INVALID_BULK_BATCH_SIZE"},
		{`{"from_date":"2024-10-01","to_date":"2024-11-27","source_batch_mb":0}`,"INVALID_SOURCE_BATCH_MB"},
		{`{"from_date":"2024-10-01","to_date":"2024-11-27","source_batch_mb":65}`,"INVALID_SOURCE_BATCH_MB"},
		{`{"from_date":"2024-10-01","to_date":"2024-11-27","source_batch_mb":32}`,"USE_BULK_START_FOR_OPTIONS"},
		{`{"from_date":"2024-10-01","to_date":"2024-11-27","extra":1}`,"INVALID_BULK_IMPORT"},
	}{
		w:=post(tc.body,true,true)
		if w.Code!=400 || !strings.Contains(w.Body.String(),tc.code) { t.Fatalf("%s: %d %s",tc.body,w.Code,w.Body.String()) }
	}
	// A valid request (including the default batch and exact caps) reaches
	// the writer gate without touching PostgreSQL when another job is running.
	syncer.mu.Lock()
	syncer.status.Running=true
	syncer.mu.Unlock()
	for _,body:=range []string{valid,`{"from_date":"2024-01-01","to_date":"2024-12-31","batch_size":10000}`}{
		if w:=post(body,true,true);w.Code!=409 || !strings.Contains(w.Body.String(),"SYNC_BUSY") { t.Fatalf("busy=%d %s",w.Code,w.Body.String()) }
	}
}

func TestBulkJobLifecycleAndCancellation(t *testing.T) {
	from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
	to:=from+86400
	store,err:=NewStore(t.TempDir(),400,from)
	if err!=nil {t.Fatal(err)}
	s:=NewSyncer(store,Source{},config.Config{},30)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	defer cancel()
	entered:=make(chan struct{})
	release:=make(chan struct{})
	f:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{fixtureRow(t,"common",from,1),fixtureRow(t,"common",from,2)}}}
	f.onPull=func(kind,mode string,after Cursor,cutoff int64,limit int)error{
		if after.ID==1 {
			close(entered)
			<-release
			return errors.New("cancelled pull")
		}
		return nil
	}
	if _,err=s.startBulkImport(ctx,f,from,to,1,nil); !errors.Is(err,errBulkPause){t.Fatalf("unpaused start: %v",err)}
	s.Pause(true)
	job,err:=s.startBulkImport(ctx,f,from,to,1,nil)
	if err!=nil||job.ID==""||job.State!="running"{t.Fatalf("start: %+v %v",job,err)}
	defer func(){select{case <-release:default:close(release)};_ = s.WaitBulk(ctx)}()
	select{case <-entered:case <-ctx.Done():t.Fatal(ctx.Err())}
	st:=s.Status()
	if !st.Running||st.Bulk.Rows!=1||st.Bulk.Pages!=1||st.Bulk.Kind!="common"||st.Bulk.KindRows[0]!=1||st.Bulk.Rate<=0{t.Fatalf("progress: %+v",st)}
	if s.Resume(){t.Fatal("resume during bulk")}
	if _,err=s.StopBulkImport("old-id");!errors.Is(err,errBulkJob){t.Fatalf("stale stop: %v",err)}
	if _,err=s.startBulkImport(ctx,f,from,to,1,nil);!errors.Is(err,errBulkBusy){t.Fatalf("concurrent start: %v",err)}
	stopping,err:=s.StopBulkImport(job.ID)
	if err!=nil||stopping.State!="stopping"||!s.Status().Running{t.Fatalf("stop: %+v %v",stopping,err)}
	close(release)
	if err=s.WaitBulk(ctx);err!=nil{t.Fatal(err)}
	st=s.Status()
	if st.Running||!st.Paused||st.Bulk.State!="stopped"||st.Bulk.Rows!=1||store.Current().DataAsOf!=0{t.Fatalf("terminal: %+v",st)}
	if !s.Resume(){t.Fatal("resume after stop")}
	s.Pause(true)
	f.onPull=nil
	next,err:=s.startBulkImport(ctx,f,from,to,2,nil)
	if err!=nil||next.ID==job.ID{t.Fatalf("restart: %+v %v",next,err)}
	if _,err=s.StopBulkImport(job.ID);!errors.Is(err,errBulkJob){t.Fatalf("stale cancellation: %v",err)}
	if err=s.WaitBulk(ctx);err!=nil{t.Fatal(err)}
	if st=s.Status();st.Bulk.State!="success"||st.Bulk.Rows!=2||st.Bulk.CompletedKinds!=4||!st.Paused{t.Fatalf("completed: %+v",st)}
}

func TestBulkJobHTTPAuthAndPauseGate(t *testing.T) {
	store,err:=NewStore(t.TempDir(),400,1700000000)
	if err!=nil{t.Fatal(err)}
	s:=NewSyncer(store,Source{},config.Config{},30)
	server,err:=NewServer(Options{Mode:"mirror"},store,s,nil,fstest.MapFS{})
	if err!=nil{t.Fatal(err)}
	call:=func(path,body string,authenticated bool)*httptest.ResponseRecorder{
		r:=httptest.NewRequest("POST",apiPrefix+path,strings.NewReader(body))
		r.Header.Set("X-Analytics-Action","1")
		if authenticated{r.AddCookie(&http.Cookie{Name:"analytics_session",Value:server.session()})}
		w:=httptest.NewRecorder()
		server.ServeHTTP(w,r)
		return w
	}
	valid:=`{"from_date":"2024-10-01","to_date":"2024-10-02"}`
	if w:=call("/admin/bulk-import/start",valid,false);w.Code!=401{t.Fatalf("start auth: %d",w.Code)}
	if w:=call("/admin/bulk-import/stop",`{"id":"x"}`,false);w.Code!=401{t.Fatalf("stop auth: %d",w.Code)}
	if w:=call("/admin/bulk-import/start",valid,true);w.Code!=409||!strings.Contains(w.Body.String(),"PAUSE_SYNC_AND_WAIT_FIRST"){t.Fatalf("pause gate: %d %s",w.Code,w.Body.String())}
	if w:=call("/admin/bulk-import/start",`{"from_date":"bad","to_date":"2024-10-02"}`,true);w.Code!=400{t.Fatalf("invalid: %d",w.Code)}
	if w:=call("/admin/bulk-import/stop",`{"id":"x"}`,true);w.Code!=409{t.Fatalf("stale stop: %d",w.Code)}
}


// The real Portal route must leave both kinds of warming untouched on
// admission failures. Source{} intentionally has no configured PG endpoint:
// the final admitted job exercises reservation and then fails source
// validation without connecting anywhere.
func TestBulkStartHTTPPreemptsWarmOnlyAfterAdmission(t *testing.T) {
 for _,kind:=range []string{"automatic","manual"} {
  t.Run(kind,func(t *testing.T){
   ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
   defer cancel()
   from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
   store,err:=NewStore(t.TempDir(),400,from)
   if err!=nil{t.Fatal(err)}
   syncer:=NewSyncer(store,Source{},config.Config{},30)
   server,err:=NewServer(Options{Mode:"mirror"},store,syncer,nil,fstest.MapFS{})
   if err!=nil{t.Fatal(err)}
   server.jobContext=ctx
   warmCtx,cancelWarm:=context.WithCancel(ctx)
   defer cancelWarm()
   warmID:=""
   if kind=="automatic"{
    finish,ok:=server.jobs.beginWarm(warmCtx,cancelWarm)
    if !ok{t.Fatal("automatic warm not admitted")}
    defer finish()
   }else{
    warm,e:=server.jobs.Start(warmCtx,"manual","warm","snap",time.Minute,func(ctx context.Context)(json.RawMessage,error){
     <-ctx.Done()
     cancelWarm()
     return nil,ctx.Err()
    })
    if e!=nil{t.Fatal(e)}
    warmID=warm.ID
    awaitJob(t,server.jobs,warmID,func(v QueryJob)bool{return v.State=="running"})
   }
   call:=func(path,body string,code int,reason string){
    t.Helper()
    r:=httptest.NewRequest(http.MethodPost,apiPrefix+path,strings.NewReader(body))
    r.AddCookie(&http.Cookie{Name:"analytics_session",Value:server.session()})
    r.Header.Set("X-Analytics-Action","1")
    w:=httptest.NewRecorder()
    server.ServeHTTP(w,r)
    if w.Code!=code||!strings.Contains(w.Body.String(),reason){t.Fatalf("%s: got %d %s; want %d %s",body,w.Code,w.Body.String(),code,reason)}
   }
   assertWarm:=func(){
    t.Helper()
    if warmCtx.Err()!=nil{t.Fatal("rejected import canceled warming")}
    if warmID!=""{
     if v,_:=server.jobs.Get(warmID,false);v.State!="running"{t.Fatalf("rejected import changed warm: %+v",v)}
    }
   }
   valid:=`{"from_date":"2024-10-01","to_date":"2024-10-02","resources":{"memory_mb":128,"threads":1,"spill_mb":256}}`
   path:="/admin/bulk-import/start"
   call(path,`{"from_date":"bad","to_date":"2024-10-02"}`,400,"INVALID_BULK_DATE_RANGE")
   assertWarm()
   call(path,valid,409,"PAUSE_SYNC_AND_WAIT_FIRST")
   assertWarm()
   syncer.Pause(true)
   syncer.mu.Lock()
   syncer.status.Running=true
   syncer.mu.Unlock()
   call(path,valid,409,"SYNC_BUSY")
   assertWarm()
   // Legacy HTTP entry must also avoid premature preemption on busy.
   call("/admin/bulk-import",`{"from_date":"2024-10-01","to_date":"2024-10-02"}`,409,"SYNC_BUSY")
   assertWarm()
   syncer.mu.Lock()
   syncer.status.Running=false
   syncer.mu.Unlock()
   call(path,`{"from_date":"2024-10-01","to_date":"2024-10-02","resources":{"memory_mb":1,"threads":1,"spill_mb":256}}`,400,"UNSAFE_ENGINE_BUDGET")
   assertWarm()
   stale:=strings.TrimSuffix(valid,"}")+`,"resume_id":"expired"}`
   call(path,stale,409,"BULK_CHECKPOINT_CHANGED")
   assertWarm()
   if syncer.Status().Running{t.Fatal("rejected requests reserved writer")}
   // All checks pass now. No real source is used; admission itself is what
   // authorizes the preemption, not the eventual scan result.
   call(path,valid,202,`"state":"running"`)
   select{case <-warmCtx.Done():case <-ctx.Done():t.Fatal("accepted import did not preempt warm")}
   if warmID!=""{
    job:=awaitJob(t,server.jobs,warmID,func(v QueryJob)bool{return v.State=="canceled"})
    if job.Error!="WARM_PREEMPTED"{t.Fatalf("wrong warm outcome: %+v",job)}
   }
   if err=syncer.WaitBulk(ctx);err!=nil{t.Fatal(err)}
   if syncer.Status().Running{t.Fatal("writer did not release")}
  })
 }
}

// Verify the notification ordering for both execution entry points. The
// fixture refuses the very first source pull, so no data is imported.
func TestBulkReservationNotificationBeforeWorker(t *testing.T) {
 for _,async:=range []bool{false,true}{
  name:="legacy";if async{name="portal"}
  t.Run(name,func(t *testing.T){
   ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
   from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
   to:=from+86400
   store,err:=NewStore(t.TempDir(),400,from);if err!=nil{t.Fatal(err)}
   s:=NewSyncer(store,Source{},config.Config{},30)
   if async{s.Pause(true)}
   budget:=EngineBudget{MemoryMB:128,Threads:1,SpillMB:256}
   notified:=make(chan struct{})
   pulled:=make(chan bool,1)
   stop:=errors.New("fixture stops before first write")
   opt:=bulkRunOptions{Budget:&budget,onReserved:func(){
    // Status takes Syncer.mu; successful return proves the lock is not held.
    st:=s.Status()
    if !st.Running||st.Bulk.State!="running"||st.Bulk.ID==""{t.Errorf("notification before reservation: %+v",st)}
    close(notified)
   }}
   f:=&bulkFixture{onPull:func(string,string,Cursor,int64,int)error{
    select{case <-notified:pulled<-true;default:pulled<-false}
    return stop
   }}
   if async{
    if _,err=s.startBulkImport(ctx,f,from,to,1,nil,opt);err!=nil{t.Fatal(err)}
    if err=s.WaitBulk(ctx);err!=nil{t.Fatal(err)}
   }else{
    if _,err=s.bulkImport(ctx,f,from,to,1,opt);!errors.Is(err,stop){t.Fatalf("unexpected fixture outcome: %v",err)}
   }
   select{case ok:=<-pulled:if !ok{t.Fatal("source started before notification")};default:t.Fatal("source did not start")}
   if st:=s.Status();st.Running||st.Bulk.State!="failed"{t.Fatalf("unexpected terminal state: %+v",st)}
  })
 }
}

func TestBulkLiveStatusReconcilesCommittedProgress(t *testing.T) {
 from:=int64(1700000000)
 cp:=&BulkCheckpoint{ID:"bulk-current",From:from,To:from+86400,Started:from,BatchSize:10000,Rows:2036765,Pages:1174,KindRows:[4]int{2036765},Cursor:Cursor{Stamp:from+100,ID:1174}}
 store:=&Store{active:Manifest{Bulk:cp,GeneratedAt:from+200}}
 store.active.ID="snapshot-1174"
 syncer:=&Syncer{Store:store,status:SyncStatus{Running:true,Paused:true,Rows:1499508,Bulk:BulkImportStatus{ID:cp.ID,State:"running",Rows:1499508,Pages:1000,Kind:"common",Phase:"scan",Started:from,Rate:123,LastPageAt:from+100}}}
 st:=syncer.Status()
 if st.Bulk.Rows!=cp.Rows||st.Bulk.Pages!=cp.Pages||st.Rows!=cp.Rows||st.Bulk.LastPageAt!=from+200||st.Bulk.Rate!=0||st.SnapshotID!="snapshot-1174"||st.ObservedAt<=0{t.Fatalf("stale status: %+v",st)}
 syncer.status.Bulk.State="stopping"
 if st=syncer.Status();st.Bulk.State!="stopping"||st.Bulk.Rows!=cp.Rows{t.Fatalf("stop overwritten: %+v",st)}
 syncer.status.Bulk.State="stopped"
 if st=syncer.Status();st.Bulk.Rows!=1499508||st.Bulk.State!="stopped"{t.Fatalf("terminal overwritten: %+v",st)}
 syncer.status.Bulk.State="running";syncer.status.Bulk.ID="bulk-new"
 if st=syncer.Status();st.Bulk.Rows!=1499508||st.Bulk.ID!="bulk-new"{t.Fatalf("wrong job merged: %+v",st)}
}

func TestBulkLiveStatusHTTP(t *testing.T){
 store,err:=NewStore(t.TempDir(),400,1700000000);if err!=nil{t.Fatal(err)}
 s:=NewSyncer(store,Source{},config.Config{},30)
 server,err:=NewServer(Options{Mode:"mirror"},store,s,nil,fstest.MapFS{});if err!=nil{t.Fatal(err)}
 call:=func(auth bool)*httptest.ResponseRecorder{
  r:=httptest.NewRequest("GET",apiPrefix+"/admin/sync/status",nil)
  if auth{r.AddCookie(&http.Cookie{Name:"analytics_session",Value:server.session()})}
  w:=httptest.NewRecorder();server.ServeHTTP(w,r);return w
 }
 if w:=call(false);w.Code!=401{t.Fatalf("auth: %d",w.Code)}
 for _,pages:=range []int{1160,1174}{
  s.mu.Lock();s.status.Bulk=BulkImportStatus{ID:"bulk-test",State:"running",Pages:pages,Rows:pages*1000};s.mu.Unlock()
  w:=call(true)
  if w.Code!=200||w.Header().Get("Cache-Control")!="no-store"{t.Fatalf("status: %d %s",w.Code,w.Body.String())}
  var out SyncStatus
  if err:=json.Unmarshal(w.Body.Bytes(),&out);err!=nil||out.Bulk.Pages!=pages||out.Bulk.Rows!=pages*1000||out.ObservedAt<=0{t.Fatalf("live status: %+v %v",out,err)}
 }
}
