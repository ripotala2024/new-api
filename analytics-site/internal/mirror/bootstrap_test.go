//go:build linux

package mirror

import (
 "context"
 "errors"
 "os"
 "path/filepath"
 "testing"
 "time"
)

func TestOfflineBootstrapAndSourceHandoff(t *testing.T) {
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2024,10,1,23,59,58,0,tz).Unix()
 to:=from+10
 a:=fixtureRow(t,"drawing",from+1,1)
 a.cursor.Stamp+=123
 f:=&bulkFixture{rows:map[string][]bulkTestRow{
  "common":{fixtureRow(t,"common",from,1),fixtureRow(t,"common",from,2),fixtureRow(t,"common",from+2,3),fixtureRow(t,"common",to,4)},
  "login":{fixtureRow(t,"login",from+1,1)},
  "drawing":{a},
  "task":{fixtureRow(t,"task",from+3,1)},
 }}
 root:=t.TempDir()
 opts:=BootstrapOptions{From:from,To:to,BatchSize:1,MemoryMB:400,Threads:1,SpillMB:256,OverlapSeconds:3600}
 meta,e:=buildBootstrap(ctx,root,f,"backup-id","bulk-test",false,opts,nil)
 if e!=nil{t.Fatal(e)}
 if meta.SourceRows["common"]!=3||meta.LogicalRows["common"]!=3||len(meta.Anchors)!=5{t.Fatalf("%+v",meta)}
 for _,a:=range meta.Anchors{if a.Kind=="drawing"&&a.Stamp%1000!=123{t.Fatal("native drawing cursor lost")}}
 if _,e=verifyBootstrap(root);e!=nil{t.Fatal(e)}
 s,e:=NewStore(root,400,from-86400);if e!=nil{t.Fatal(e)}
 m:=s.Current()
 if m.CoverageStart!=from||m.DataAsOf!=to||!handoffPending(m){t.Fatalf("%+v",m)}
 for _,k:=range kinds{if p:=m.Progress[k];p.New.Stamp!=to*specs[k].Scale||p.AsOf!=to||p.HandoffFrom!=from{t.Fatalf("%s %+v",k,p)}}
 q:=Query{Category:"common",Start:from,End:to}
 page,e:=s.List(ctx,m,q,20,"");if e!=nil||page.Total!=3{t.Fatalf("%+v %v",page,e)}
 if _,e=rebindBootstrap(ctx,root,f,"target-id","bulk-test","wrong");e==nil{t.Fatal("wrong source accepted")}
 missing:=&bulkFixture{rows:map[string][]bulkTestRow{}}
 if _,e=rebindBootstrap(ctx,root,missing,"target-id","bulk-test","backup-id");e==nil{t.Fatal("missing anchors accepted")}
 if id,_:=readBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"));id!="backup-id"{t.Fatal("failed bind changed identity")}
 // Mutable accounting values do not alter the stable source identity.
 f.rows["common"][0].row.Quota=17
 bound,e:=rebindBootstrap(ctx,root,f,"target-id","bulk-test","backup-id")
 if e!=nil||bound.CheckedAnchors!=5{t.Fatalf("%+v %v",bound,e)}
 if _,e=verifyBootstrap(root);e!=nil{t.Fatal(e)}
 if id,_:=readBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"));id!="target-id"{t.Fatal("target binding missing")}
 if _,e=buildBootstrap(ctx,root,f,"target-id","bulk-test",false,opts,nil);e==nil{t.Fatal("overwrote initialized directory")}
 // A single changed file must prevent initial verification.
 path:=filepath.Join(root,m.Files[0].Path)
 file,e:=os.OpenFile(path,os.O_WRONLY|os.O_APPEND,0600);if e!=nil{t.Fatal(e)}
 _,e=file.WriteString("corrupt");file.Close();if e!=nil{t.Fatal(e)}
 if _,e=verifyBootstrap(root);e==nil{t.Fatal("corrupt Parquet accepted")}
}

func TestBootstrapFailureIsNotBootable(t *testing.T){
 root:=t.TempDir()
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 f:=&bulkFixture{rows:map[string][]bulkTestRow{},onPull:func(string,string,Cursor,int64,int)error{return errors.New("synthetic source failure")}}
 opts:=BootstrapOptions{From:from,To:from+60,BatchSize:1,MemoryMB:400,Threads:1,SpillMB:256,OverlapSeconds:3600}
 if _,e:=buildBootstrap(context.Background(),root,f,"backup-id","bulk-test",false,opts,nil);e==nil{t.Fatal("expected failure")}
 if e:=checkBootstrapFiles(root);e==nil{t.Fatal("incomplete bootstrap allowed")}
 if _,e:=os.Stat(filepath.Join(root,"CURRENT"));!errors.Is(e,os.ErrNotExist){t.Fatal("partial snapshot published")}
}
func TestBootstrapTimesAndCatchup(t *testing.T){
 a,e:=parseBootstrapTime("2026-10-01 22:00:00");if e!=nil{t.Fatal(e)}
 b,e:=parseBootstrapTime("2026-10-01T14:00:00Z");if e!=nil||a!=b{t.Fatal(a,b,e)}
 if _,e=parseBootstrapTime("bad");e==nil{t.Fatal("invalid date")}
 if catchupBatch(0,100000)!=500||catchupBatch(10000,10001)!=500||catchupBatch(10000,13600)!=1000||catchupBatch(10000,31600)!=5000{t.Fatal("unexpected catchup budget")}
}
