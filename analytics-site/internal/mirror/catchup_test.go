package mirror

import (
 "context"
 "errors"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestCatchupWindowUsesExactWatermark(t *testing.T){
 start:=int64(1700000000)
 m:=Manifest{Manifest:snapshot.Manifest{ID:newID(1)},CoverageStart:start,DataAsOf:start+7201}
 from,to,e:=catchupWindow(m,start+7*86400)
 if e!=nil||from!=start+3601||to!=start+7*86400-2{t.Fatalf("window %d %d %v",from,to,e)}
 if _,_,e=catchupWindow(m,m.DataAsOf+30);!errors.Is(e,errCatchupNotNeeded){t.Fatal(e)}
 _,to,e=catchupWindow(m,start+400*86400)
 if e!=nil||to!=from+365*86400{t.Fatalf("cap %d %v",to,e)}
}

func TestCatchupCheckpointFenceAndResume(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 mid,end:=start+86400,start+2*86400
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 progress:=map[string]Progress{}
 for _,k:=range kinds{progress[k]=Progress{New:Cursor{Stamp:mid*specs[k].Scale},AsOf:mid,HandoffFrom:mid-3600}}
 m,e:=store.Apply(ctx,map[string][]Row{"common":{fixtureRow(t,"common",start+1,1).row}},progress,mid,nil)
 if e!=nil{t.Fatal(e)}
 s:=NewSyncer(store,Source{},config.Config{},30);s.Pause(true)
 source:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{fixtureRow(t,"common",mid+1,2),fixtureRow(t,"common",mid+2,3)}}}
 source.onPull=func(kind,mode string,after Cursor,cutoff int64,limit int)error{if kind=="common"&&after.ID==2{return errors.New("fixture interrupted")};return nil}
 opt:=bulkRunOptions{Catchup:true,ExpectedSnapshot:m.ID,IOBytesPerSecond:4000000,AutoResume:true}
 work,_,e:=s.reserveBulk(ctx,mid-3600,end,1,true,opt);if e!=nil{t.Fatal(e)}
 if n,e:=s.runBulk(work,source,mid-3600,end,1);e==nil||n!=1{t.Fatalf("partial %d %v",n,e)}
 current:=store.Current()
 cp:=current.Bulk
 if cp==nil||!cp.Catchup||cp.IOBytesPerSecond!=4000000||cp.Cursor.ID!=2||current.DataAsOf!=mid{t.Fatalf("checkpoint %+v",cp)}
 if s.Resume(){t.Fatal("resumed ordinary sync despite unfinished catchup")}
 if _,_,e=s.reserveBulk(ctx,cp.From,cp.To,1,true,bulkRunOptions{ResumeID:cp.ID});!errors.Is(e,errBulkCheckpoint){t.Fatalf("unlimited resume accepted %v",e)}
 source.onPull=nil
 opt.ExpectedSnapshot=current.ID;opt.ResumeID=cp.ID
 work,_,e=s.reserveBulk(ctx,cp.From,cp.To,1,true,opt);if e!=nil{t.Fatal(e)}
 if n,e:=s.runBulk(work,source,cp.From,cp.To,1);e!=nil||n!=2{t.Fatalf("resume %d %v",n,e)}
 current=store.Current()
 if current.Bulk!=nil||current.DataAsOf!=end||s.Status().Paused{t.Fatalf("not finalized: %+v %+v",current.Bulk,s.Status())}
 for _,k:=range kinds{p:=current.Progress[k];if p.AsOf!=end{t.Fatalf("lost coverage %s %+v",k,p)};if k=="task"{if p.HandoffFrom!=0||p.Repair!=(Cursor{Stamp:end})||p.RepairEnd!=0{t.Fatalf("task repair not certified %+v",p)}}else if p.HandoffFrom!=mid-3600{t.Fatalf("lost correction %s %+v",k,p)}}
}
