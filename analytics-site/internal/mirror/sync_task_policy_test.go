package mirror

import "testing"

func TestFinishBulkStateRespectsLateStop(t *testing.T){
 for _,tc:=range []struct{
  name,result string
  catchup,auto,stop,wantPaused,wantAuto bool
 }{
  {"normal auto resume","success",true,true,false,false,true},
  {"late stop after durable publish","success",true,true,true,true,false},
  {"explicit manual resume","success",true,false,false,true,false},
  {"stopped before publish","stopped",true,true,true,true,true},
  {"failed before publish","failed",true,true,false,true,true},
  {"unlimited bulk","success",false,false,true,true,false},
 }{
  t.Run(tc.name,func(t *testing.T){
   status:=SyncStatus{Paused:true,Bulk:BulkImportStatus{State:"running",Phase:"publish",AutoResume:tc.auto,RankDaysRemaining:2}}
   cp:=&BulkCheckpoint{Catchup:tc.catchup,AutoResume:tc.auto}
   finishBulkState(&status,cp,tc.result,tc.stop)
   if status.Bulk.State!=tc.result||status.Paused!=tc.wantPaused||status.Bulk.AutoResume!=tc.wantAuto{t.Fatalf("unexpected terminal state %+v",status)}
   if tc.result=="success"&&(status.Bulk.Phase!="done"||status.Bulk.RankDaysRemaining!=0){t.Fatal("durable publish not reported as completed")}
  })
 }
}
func TestTaskRepairPendingAfterEarlierFrozenWindow(t *testing.T){
 m:=Manifest{CoverageStart:1000,DataAsOf:5000,Progress:map[string]Progress{"task":{Repair:Cursor{Stamp:4000},RepairEnd:0}}}
 if !taskRepairPending(m){t.Fatal("completed old frozen window hid remaining update backlog")}
 m.Progress["task"]=Progress{Repair:Cursor{Stamp:5000}}
 if taskRepairPending(m){t.Fatal("up-to-date task repair triggered a needless fast retry")}
 m.Progress["task"]=Progress{Repair:Cursor{Stamp:5500,ID:4},RepairEnd:6000}
 if !taskRepairPending(m){t.Fatal("in-progress repair not recognized")}
}
