package mirror

import (
 "context"
 "database/sql"
 "errors"
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"
 "testing/fstest"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)

func updatedTaskFixture(t *testing.T,id,submit,updated int64,status string)bulkTestRow{
 t.Helper()
 row:=Row{ID:id,SubmitTime:submit,UpdatedAt:updated,TaskID:"task-fixture",Status:status,UserID:1}
 if e:=row.Normalize("task","bulk-test",false);e!=nil{t.Fatal(e)}
 return bulkTestRow{cursor:Cursor{Stamp:submit,ID:id},row:row}
}

func TestTaskRepairStartKeepsContinuousCursor(t *testing.T){
 for _,tc:=range []struct{
  name string
  p Progress
  coverage,proposed,want int64
 }{
  {"long idle gap",Progress{Repair:Cursor{Stamp:2000}},1000,7000,2000},
  {"partial same-second cursor",Progress{Repair:Cursor{Stamp:2500,ID:99},RepairEnd:4000},1000,7000,2500},
  {"handoff older than cursor",Progress{Repair:Cursor{Stamp:2500},HandoffFrom:1800},1000,7000,1800},
  {"no previous cursor or handoff",Progress{},1000,7000,1000},
  {"bootstrap handoff",Progress{HandoffFrom:2300},1000,7000,2300},
  {"recent overlap",Progress{Repair:Cursor{Stamp:7200}},1000,7000,7000},
  {"coverage floor",Progress{Repair:Cursor{Stamp:500},HandoffFrom:300},1000,7000,1000},
 }{
  t.Run(tc.name,func(t *testing.T){
   if got:=taskRepairStart(tc.p,tc.coverage,tc.proposed);got!=tc.want{t.Fatalf("start=%d want=%d",got,tc.want)}
  })
 }
}

func TestCatchupRepairsOldTaskUpdatesAndResumes(t *testing.T){
 for _,legacy:=range []bool{false,true}{
  name:="new-catchup";if legacy{name="pre-upgrade-checkpoint"}
  t.Run(name,func(t *testing.T){
   ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
   start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
   mid,end:=start+3*86400,start+5*86400
   from:=mid-3600
   repairFrom:=mid-7200
   updated:=mid+120
   root:=t.TempDir()
   store,e:=NewStore(root,400,start);if e!=nil{t.Fatal(e)}
   progress:=map[string]Progress{}
   for _,k:=range kinds{progress[k]=Progress{New:Cursor{Stamp:mid*specs[k].Scale},AsOf:mid}}
   // No restore handoff. An earlier task repair has only partially scanned
   // its frozen window. A created-time catchup would miss all four rows.
   p:=progress["task"];p.Repair=Cursor{Stamp:repairFrom,ID:7};p.RepairEnd=mid-1800;progress["task"]=p
   before:=[]Row{}
   for i:=int64(1);i<=4;i++{before=append(before,updatedTaskFixture(t,i,start+i,start+i,"IN_PROGRESS").row)}
   m,e:=store.Apply(ctx,map[string][]Row{"task":before},progress,mid,nil);if e!=nil{t.Fatal(e)}
   source:=&bulkFixture{rows:map[string][]bulkTestRow{"task":{
    updatedTaskFixture(t,1,start+1,repairFrom+1,"SUCCESS"),
    updatedTaskFixture(t,2,start+2,updated,"SUCCESS"),
    updatedTaskFixture(t,3,start+3,updated,"FAILURE"),
    updatedTaskFixture(t,4,start+4,end,"SUCCESS"), // exclusive cutoff
   }}}
   budget:=EngineBudget{MemoryMB:400,Threads:1,SpillMB:256}
   opt:=bulkRunOptions{Catchup:true,ExpectedSnapshot:m.ID,IOBytesPerSecond:4000000,AutoResume:true,Budget:&budget}
   if legacy{
    // Persist exactly the previous schema's completed created phase.
    cp:=&BulkCheckpoint{ID:"legacy-catchup",From:from,To:end,CertifiedEnd:end,Started:mid,KindIndex:len(kinds),BatchSize:1,Budget:budget,Catchup:true,IOBytesPerSecond:4000000,AutoResume:true}
    if !validBulkCheckpoint(cp){t.Fatal("old checkpoint not loadable")}
    m,e=store.applyWithCoverage(ctx,nil,progress,mid,nil,nil,applyOptions{Budget:budget,Checkpoint:cp,DeferRank:true});if e!=nil{t.Fatal(e)}
    opt.ExpectedSnapshot=m.ID;opt.ResumeID=cp.ID
   }
   s:=NewSyncer(store,Source{},config.Config{},30);s.Pause(true)
   first:=true
   source.onPull=func(kind,mode string,after Cursor,cutoff int64,limit int)error{
    if kind=="task"&&mode=="updated"{
     if cutoff!=end{t.Fatalf("changed frozen cutoff %d",cutoff)}
     if first{first=false;if after!=(Cursor{Stamp:repairFrom}){t.Fatalf("lost earlier correction: %+v",after)}}
     if after.ID==2{return errors.New("interrupt updated scan")}
    }
    return nil
   }
   work,_,e:=s.reserveBulk(ctx,from,end,1,true,opt);if e!=nil{t.Fatal(e)}
   n,e:=s.runBulk(work,source,from,end,1)
   if e==nil||n!=2{t.Fatalf("expected interrupted repair after 2 rows: %d %v",n,e)}
   partial:=store.Current();cp:=partial.Bulk
   if cp==nil||cp.TaskRepairFrom!=repairFrom||cp.TaskRepairDone||cp.KindIndex!=len(kinds)||cp.TaskRepairCursor!=(Cursor{Stamp:updated,ID:2})||partial.DataAsOf!=mid||partial.Progress["task"]!=p{
    t.Fatalf("incorrect checkpoint or premature watermark: %+v progress=%+v asof=%d",cp,partial.Progress["task"],partial.DataAsOf)
   }
   // Simulate service restart: both the native tie-break cursor and pause
   // admission are recovered from the same durable manifest as the data.
   reloaded,e:=NewStore(root,400,start);if e!=nil{t.Fatal(e)}
   s=NewSyncer(reloaded,Source{},config.Config{},30)
   if st:=s.Status();!st.Paused||st.Bulk.Phase!="task_repair"||st.Bulk.CompletedKinds!=3||s.Resume(){t.Fatalf("restart bypassed update phase %+v",st)}
   calls:=0
   source.onPull=func(kind,mode string,after Cursor,cutoff int64,limit int)error{
    calls++
    if kind!="task"||mode!="updated"||cutoff!=end||after!=(Cursor{Stamp:updated,ID:2}){t.Fatalf("incorrect resume %s %s %+v %d",kind,mode,after,cutoff)}
    return nil
   }
   opt.ExpectedSnapshot=partial.ID;opt.ResumeID=cp.ID
   work,_,e=s.reserveBulk(ctx,from,end,1,true,opt);if e!=nil{t.Fatal(e)}
   n,e=s.runBulk(work,source,from,end,1)
   if e!=nil||n!=3||calls!=1{t.Fatalf("resume %d calls=%d %v",n,calls,e)}
   final:=reloaded.Current();task:=final.Progress["task"]
   if final.Bulk!=nil||final.DataAsOf!=end||task.Repair!=(Cursor{Stamp:end})||task.RepairEnd!=0||task.HandoffFrom!=0||s.Status().Paused||!s.Status().Bulk.TaskRepairDone{t.Fatalf("incorrect publication %+v %+v",task,s.Status())}
   // The next ordinary repair starts no later than the certified cutoff,
   // even if the service is idle much longer than CorrectionSeconds.
   if got:=taskRepairStart(task,start,end+86400-300);got!=end{t.Fatalf("next ordinary sync skipped updated_at interval %d",got)}
   e=reloaded.Read(ctx,func(db *sql.DB)error{
    rows,e:=db.QueryContext(ctx,"SELECT id,status,updated_at,created_at FROM "+reloaded.relation(final,"task",start,mid,false)+" ORDER BY id");if e!=nil{return e};defer rows.Close()
    want:=[]string{"SUCCESS","SUCCESS","FAILURE","IN_PROGRESS"}
    for i:=0;i<len(want);i++{
     if !rows.Next(){t.Fatal("missing old task")}
     var id,ts,created int64;var status string
     if e=rows.Scan(&id,&status,&ts,&created);e!=nil{return e}
     if id!=int64(i+1)||status!=want[i]||created!=start+id{t.Fatalf("task %d %s %d %d",id,status,ts,created)}
     if i==1||i==2{if ts!=updated{t.Fatal("updated_at not persisted")}}
    }
    if rows.Next(){t.Fatal("duplicate old task after resume")};return rows.Err()
   });if e!=nil{t.Fatal(e)}
  })
 }
}

func TestCatchupPauseRequestIsNeverFalselyAcknowledged(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix();mid,end:=start+86400,start+2*86400
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 progress:=map[string]Progress{}
 for _,k:=range kinds{progress[k]=Progress{New:Cursor{Stamp:mid*specs[k].Scale},AsOf:mid}}
 p:=progress["task"];p.Repair=Cursor{Stamp:mid};progress["task"]=p
 m,e:=store.Apply(ctx,nil,progress,mid,nil);if e!=nil{t.Fatal(e)}
 s:=NewSyncer(store,Source{},config.Config{},30);s.Pause(true)
 server,e:=NewServer(Options{Mode:"mirror"},store,s,nil,fstest.MapFS{});if e!=nil{t.Fatal(e)}
 pause:=func()*httptest.ResponseRecorder{
  req:=httptest.NewRequest(http.MethodPost,apiPrefix+"/admin/sync",strings.NewReader(`{"action":"pause"}`))
  req.AddCookie(&http.Cookie{Name:"analytics_session",Value:server.session()})
  req.Header.Set("X-Analytics-Action","1");w:=httptest.NewRecorder();server.ServeHTTP(w,req);return w
 }
 source:=&bulkFixture{rows:map[string][]bulkTestRow{}}
 budget:=EngineBudget{MemoryMB:400,Threads:1,SpillMB:256}
 opt:=bulkRunOptions{Catchup:true,ExpectedSnapshot:m.ID,IOBytesPerSecond:4000000,AutoResume:true,Budget:&budget}
 work,_,e:=s.reserveBulk(ctx,mid-3600,end,5000,true,opt);if e!=nil{t.Fatal(e)}
 if w:=pause();w.Code!=409||!strings.Contains(w.Body.String(),"CATCHUP_AUTO_RESUME_ACTIVE"){t.Fatalf("conflicting pause returned %d %s",w.Code,w.Body.String())}
 if _,e=s.runBulk(work,source,mid-3600,end,5000);e!=nil{t.Fatal(e)}
 if s.Status().Paused{t.Fatal("configured auto resume not honored")}
 if w:=pause();w.Code!=200||!s.Status().Paused{t.Fatalf("post-completion pause %d",w.Code)}
 opt.ExpectedSnapshot=store.Current().ID;opt.AutoResume=false
 work,_,e=s.reserveBulk(ctx,end-3600,end+86400,5000,true,opt);if e!=nil{t.Fatal(e)}
 if w:=pause();w.Code!=200||!s.Status().Paused{t.Fatalf("idempotent paused catchup %d",w.Code)}
 if _,e=s.runBulk(work,source,end-3600,end+86400,5000);e!=nil{t.Fatal(e)}
 if !s.Status().Paused{t.Fatal("manual resume choice overwritten")}
}


// Model a source which still has created-time backlog even though old task
// updates are available. Limiting the fixture's created page avoids inserting
// thousands of rows merely to exercise this scheduling branch.
type shortTaskCreatedSource struct{*bulkFixture}
func(f shortTaskCreatedSource) Pull(ctx context.Context,kind,mode string,after Cursor,cutoff int64,limit int)(Page,error){
 if kind=="task"&&mode=="created"{limit=1}
 return f.bulkFixture.Pull(ctx,kind,mode,after,cutoff,limit)
}

func TestOrdinarySyncRepairsTasksWhileCreatedStreamHasBacklog(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 mid,cutoff:=start+86400,start+86400+180
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 progress:=map[string]Progress{}
 for _,k:=range kinds{progress[k]=Progress{New:Cursor{Stamp:mid*specs[k].Scale},AsOf:mid,HistoryCheckedAt:cutoff}}
 oldTask:=progress["task"];oldTask.Repair=Cursor{Stamp:mid};progress["task"]=oldTask
 before:=updatedTaskFixture(t,1,start+1,start+1,"IN_PROGRESS").row
 _,e=store.Apply(ctx,map[string][]Row{"task":{before}},progress,mid,nil);if e!=nil{t.Fatal(e)}
 s:=NewSyncer(store,Source{},config.Config{SyncIntervalSeconds:120,CorrectionSeconds:300,IOBytesPerSecond:4000000,DuckDBMemoryMB:400,Threads:1,DuckDBSpillMB:256,Timezone:"Asia/Shanghai"},30)
 repairCalls:=0
 source:=shortTaskCreatedSource{&bulkFixture{rows:map[string][]bulkTestRow{"task":{
  updatedTaskFixture(t,1,start+1,mid+10,"SUCCESS"),
  updatedTaskFixture(t,2,mid+1,mid+1,"IN_PROGRESS"),
  updatedTaskFixture(t,3,mid+2,mid+2,"IN_PROGRESS"),
 }},onPull:func(kind,mode string,after Cursor,upper int64,limit int)error{
  if kind=="task"&&mode=="updated"{repairCalls++;if upper!=cutoff{t.Fatalf("unexpected repair cutoff %d",upper)}}
  return nil
 }}}
 final,e:=s.once(ctx,source,func()time.Time{return time.Unix(cutoff+2,0)});if e!=nil{t.Fatal(e)}
 task:=final.Progress["task"]
 if repairCalls!=1||task.New!=(Cursor{Stamp:mid+1,ID:2})||task.Repair!=(Cursor{Stamp:cutoff})||task.RepairEnd!=0||final.DataAsOf!=mid+1{t.Fatalf("backlog blocked or incorrectly certified %+v %d",task,final.DataAsOf)}
 e=store.Read(ctx,func(db *sql.DB)error{
  var state string
  if e:=db.QueryRowContext(ctx,"SELECT status FROM "+store.relation(final,"task",start,mid,false)+" WHERE id=1").Scan(&state);e!=nil{return e}
  if state!="SUCCESS"{t.Fatalf("old task is still %s",state)}
  return nil
 });if e!=nil{t.Fatal(e)}
}
