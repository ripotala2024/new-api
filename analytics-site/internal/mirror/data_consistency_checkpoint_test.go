package mirror

import("context";"errors";"testing";"time")
func TestConsistencyCheckpointResume(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix();to:=from+86400
 s,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 a:=fixtureRow(t,"common",from+1,1)
 m,e:=s.Apply(ctx,map[string][]Row{"common":{a.row}},nil,to,nil);if e!=nil{t.Fatal(e)}
 cp,e:=s.beginConsistencyCheckpoint(m,"source",false,day(from),day(to),"");if e!=nil{t.Fatal(e)}
 src:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{a}}}
 src.onPull=func(kind,mode string,c Cursor,u int64,n int)error{if kind=="login"{return context.Canceled};return nil}
 save:=func(r consistencyReport)error{cp.Report=r;return s.saveConsistencyCheckpoint(cp)}
 if _,e=s.auditDataConsistencyResume(ctx,m,src,from,to,nil,&cp.Report,save);!errors.Is(e,context.Canceled){t.Fatalf("expected interruption: %v",e)}
 loaded,e:=NewStore(s.Root,400,0);if e!=nil{t.Fatal(e)}
 saved,e:=loaded.consistencyCheckpoint();if e!=nil||len(saved.Report.Days)!=1{t.Fatalf("checkpoint %+v %v",saved,e)}
 if _,e=loaded.beginConsistencyCheckpoint(m,"other",false,day(from),day(to),saved.Report.AuditID);!errors.Is(e,errConsistencyChanged){t.Fatal("source mismatch accepted")}
 cp,e=loaded.beginConsistencyCheckpoint(m,"source",false,day(from),day(to),saved.Report.AuditID);if e!=nil{t.Fatal(e)}
 src.onPull=func(kind,mode string,c Cursor,u int64,n int)error{if kind=="common"{t.Fatal("completed category rescanned")};return nil}
 out,e:=loaded.auditDataConsistencyResume(ctx,m,src,from,to,nil,&cp.Report,func(r consistencyReport)error{cp.Report=r;cp.Updated=time.Now().Unix();return loaded.saveConsistencyCheckpoint(cp)})
 if e!=nil||!out.AllMatched||!out.Resumed||len(out.Days)!=4{t.Fatalf("resume %+v %v",out,e)}
}
