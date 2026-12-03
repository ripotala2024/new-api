//go:build linux

package snapshotgc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fixture struct{
	t *testing.T
	root string
	now time.Time
	base int64
	shared,obsolete,orphan,link File
	known map[string][]File
}
func newFixture(t *testing.T,n int)*fixture{
	t.Helper()
	root:=t.TempDir();now:=time.Now().Add(2*Grace)
	f:=&fixture{t:t,root:root,now:now,base:time.Now().Add(-24*time.Hour).UnixNano(),known:map[string][]File{}}
	f.mkdir("manifests");f.mkdir("immutable")
	f.shared=f.file(1,"common","rows.parquet","")
	f.obsolete=f.file(1,"rank-state","state.parquet","")
	f.orphan=f.file(0,"overview-state","orphan.parquet","")
	f.link=f.file(2,"common","link.parquet",f.shared.Path)
	for i:=1;i<=n;i++{
		files:=[]File{f.shared}
		if i==1{files=append(files,f.obsolete)}
		if i==2{files=append(files,f.link)}
		f.publish(i,files)
		if i>n-Keep{f.known[f.id(i)]=files}
	}
	f.write("CURRENT",[]byte(f.id(n)+"\n"))
	return f
}
func(f *fixture) id(n int)string{return fmt.Sprintf("mirror-%019d",f.base+int64(n))}
func(f *fixture) mkdir(rel string){f.t.Helper();if e:=os.MkdirAll(filepath.Join(f.root,rel),0700);e!=nil{f.t.Fatal(e)}}
func(f *fixture) write(rel string,b []byte){f.t.Helper();f.mkdir(filepath.Dir(rel));if e:=os.WriteFile(filepath.Join(f.root,rel),b,0600);e!=nil{f.t.Fatal(e)}}
func(f *fixture) file(n int,kind,name,link string)File{
	f.t.Helper();rel:=filepath.Join("immutable",f.id(n),kind,"2026-12-02",name)
	if link!=""{f.mkdir(filepath.Dir(rel));if e:=os.Link(filepath.Join(f.root,link),filepath.Join(f.root,rel));e!=nil{f.t.Fatal(e)}}else{f.write(rel,[]byte(strings.Repeat("fixture",2048)))}
	return File{Path:rel,SHA256:strings.Repeat("a",64),Rows:1}
}
func(f *fixture) publish(n int,files []File){
	f.t.Helper();seq,_:=Sequence(f.id(n));parent:="";if n>1{parent=f.id(n-1)}
	m:=manifest{ID:f.id(n),Parent:parent,SchemaVersion:1,RuleVersion:"mirror-test-v1",Timezone:"Asia/Shanghai",Files:files,Sequence:seq,GeneratedAt:seq/1e9,Progress:map[string]json.RawMessage{}}
	b,e:=json.Marshal(m);if e!=nil{f.t.Fatal(e)}
	f.write(filepath.Join("manifests",m.ID+".json"),b)
}
func(f *fixture) roots(n,floor int)Roots{seq,_:=Sequence(f.id(floor));return Roots{Current:f.id(n),Known:f.known,Floor:seq}}
func(f *fixture) exists(rel string)bool{_,e:=os.Stat(filepath.Join(f.root,rel));return e==nil}
func(f *fixture) build(r Roots)*Plan{f.t.Helper();p,e:=Build(context.Background(),f.root,r,f.now);if e!=nil{f.t.Fatal(e)};return p}

func TestSweepSharedFilesAndHardLinks(t *testing.T){
	f:=newFixture(t,10);r:=f.roots(10,3);p:=f.build(r)
	if p.Stats.RetainedManifests!=8||p.Stats.ExpiredManifests!=2||p.Stats.UnreferencedParquet!=3{t.Fatalf("%+v",p.Stats)}
	var expected int64
	for _,rel:=range []string{f.obsolete.Path,f.orphan.Path,"manifests/"+f.id(1)+".json","manifests/"+f.id(2)+".json"}{
		st,e:=os.Stat(filepath.Join(f.root,rel));if e!=nil{t.Fatal(e)};fm,e:=metadata(st);if e!=nil{t.Fatal(e)};expected+=fm.Blocks*512
	}
	if p.Stats.ReclaimableBytes!=expected{t.Fatalf("reclaim=%d want=%d",p.Stats.ReclaimableBytes,expected)}
	out,e:=p.Sweep(context.Background(),r,512);if e!=nil{t.Fatal(e)}
	if out.RemovedManifests!=2||out.RemovedParquet!=3||!f.exists(f.shared.Path)||f.exists(f.obsolete.Path)||f.exists(f.link.Path)||f.exists(f.orphan.Path){t.Fatalf("%+v",out)}
	p=f.build(r);if p.Stats.ExpiredManifests!=0||p.Stats.UnreferencedParquet!=0{t.Fatalf("%+v",p.Stats)}
}
func TestLeaseSurvivesLongerThanEightVersionsAndGrace(t *testing.T){
	f:=newFixture(t,20);r:=f.roots(20,1);p:=f.build(r)
	if p.Stats.RetainedManifests!=20{t.Fatalf("%+v",p.Stats)}
	if _,ok:=p.files[f.obsolete.Path];ok{t.Fatal("live generation lost")}
	if _,e:=p.Sweep(context.Background(),r,512);e!=nil{t.Fatal(e)}
	if !f.exists(f.obsolete.Path){t.Fatal("removed live file")}
	r=f.roots(20,13);p=f.build(r)
	if _,ok:=p.files[f.obsolete.Path];!ok{t.Fatal("released generation not reclaimable")}
}
func TestNewOlderLeaseInvalidatesPlan(t *testing.T){
	f:=newFixture(t,10);r:=f.roots(10,3);p:=f.build(r)
	r=f.roots(10,1);if _,e:=p.Sweep(context.Background(),r,512);e==nil{t.Fatal("stale plan accepted")}
	if !f.exists(f.obsolete.Path)||!f.exists("manifests/"+f.id(1)+".json"){t.Fatal("stale plan deleted files")}
}
func TestCurrentAdvanceInvalidatesPlan(t *testing.T){
	f:=newFixture(t,10);r:=f.roots(10,3);p:=f.build(r)
	f.publish(11,[]File{f.shared});f.write("CURRENT",[]byte(f.id(11)))
	if _,e:=p.Sweep(context.Background(),r,512);e==nil{t.Fatal("stale CURRENT accepted")}
	if !f.exists(f.obsolete.Path){t.Fatal("stale plan removed data")}
}
func TestBoundedManifestFirstSweep(t *testing.T){
	f:=newFixture(t,15);r:=f.roots(15,8);p:=f.build(r)
	out,e:=p.Sweep(context.Background(),r,3);if e!=nil{t.Fatal(e)}
	if out.RemovedManifests!=3||out.RemovedParquet!=0||!out.More||!f.exists(f.obsolete.Path){t.Fatalf("%+v",out)}
	p=f.build(r);out,e=p.Sweep(context.Background(),r,512);if e!=nil{t.Fatal(e)}
	if out.RemovedParquet==0||f.exists(f.obsolete.Path){t.Fatalf("%+v",out)}
}
func TestInvalidKnownManifestAndMissingFilesRefuse(t *testing.T){
	f:=newFixture(t,10);r:=f.roots(10,3)
	f.publish(10,[]File{f.shared,f.obsolete})
	if _,e:=Build(context.Background(),f.root,r,f.now);e==nil{t.Fatal("memory/disk divergence accepted")}
	f.publish(10,[]File{f.shared});if e:=os.Remove(filepath.Join(f.root,f.shared.Path));e!=nil{t.Fatal(e)}
	if _,e:=Build(context.Background(),f.root,r,f.now);e==nil{t.Fatal("missing protected file accepted")}
}
func TestSymlinkAndPendingRestoreRefuse(t *testing.T){
	f:=newFixture(t,10);r:=f.roots(10,3)
	p:=filepath.Join(f.root,"immutable","unsafe")
	if e:=os.Symlink(f.root,p);e!=nil{t.Fatal(e)}
	if _,e:=Build(context.Background(),f.root,r,f.now);e==nil{t.Fatal("symlink accepted")}
	if e:=os.Remove(p);e!=nil{t.Fatal(e)}
	f.write("RESTORE_PENDING",[]byte("incomplete"))
	if _,e:=Build(context.Background(),f.root,r,f.now);e==nil{t.Fatal("pending restore accepted")}
}
func TestFreshCandidatesAndUnknownFilesNotRemoved(t *testing.T){
	f:=newFixture(t,10);r:=f.roots(10,3)
	f.now=time.Now()
	unknown:=filepath.Join("immutable",f.id(0),"foreign","2026-12-02","x.parquet");f.write(unknown,[]byte("foreign"))
	p:=f.build(r)
	if p.Stats.ExpiredManifests!=0||p.Stats.UnreferencedParquet!=0{t.Fatalf("%+v",p.Stats)}
	f.now=f.now.Add(2*Grace);p=f.build(r)
	if _,ok:=p.files[unknown];ok{t.Fatal("unknown file selected")}
}
func TestCandidateChangedRefusesBeforeDeletion(t *testing.T){
	f:=newFixture(t,10);r:=f.roots(10,3);p:=f.build(r)
	f.write(f.obsolete.Path,[]byte("changed"))
	if _,e:=p.Sweep(context.Background(),r,512);e==nil{t.Fatal("changed candidate accepted")}
	if !f.exists("manifests/"+f.id(1)+".json"){t.Fatal("manifest removed before candidate validation")}
}
func Test5300VersionInventory(t *testing.T){
	f:=newFixture(t,5300);r:=f.roots(5300,5293)
	ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
	p,e:=Build(ctx,f.root,r,f.now);if e!=nil{t.Fatal(e)}
	if p.Stats.ExpiredManifests!=5292||p.Stats.RetainedManifests!=8{t.Fatalf("%+v",p.Stats)}
	out,e:=p.Sweep(ctx,r,512);if e!=nil{t.Fatal(e)}
	if out.RemovedManifests!=512||out.RemovedParquet!=0||!out.More{t.Fatalf("%+v",out)}
}

func TestBulkAuthorizationRebuildsAfterPublicationWithoutExpanding(t *testing.T){
 f:=newFixture(t,15);r:=f.roots(15,8);ctx:=context.Background()
 preview:=f.build(r);a:=preview.Authorize()
 first,e:=preview.Sweep(ctx,r,3);if e!=nil||first.RemovedManifests!=3||!first.More{t.Fatalf("first: %+v %v",first,e)}
 late:=f.file(0,"common","late.parquet","")
 // New CURRENT may reference a previously authorized orphan. The oldest
 // now-eligible manifest (8) was not approved and must also survive.
 f.publish(16,[]File{f.shared,f.orphan})
 f.write("CURRENT",[]byte(f.id(16)+"\n"))
 delete(f.known,f.id(8));f.known[f.id(16)]=[]File{f.shared,f.orphan}
 r=f.roots(16,9)
 removed:=first.RemovedManifests
 for i:=0;i<10;i++{
  p,e:=BuildAuthorized(ctx,f.root,r,f.now,a);if e!=nil{t.Fatal(e)}
  if _,ok:=p.manifests["manifests/"+f.id(8)+".json"];ok{t.Fatal("unapproved manifest selected")}
  if _,ok:=p.files[late.Path];ok{t.Fatal("unapproved file selected")}
  if _,ok:=p.files[f.orphan.Path];ok{t.Fatal("new CURRENT reference selected")}
  v,e:=p.Sweep(ctx,r,3);if e!=nil{t.Fatal(e)}
  removed+=v.RemovedManifests
  if !v.More{break}
 }
 if removed!=preview.Stats.ExpiredManifests||!f.exists(f.shared.Path)||!f.exists(f.orphan.Path)||!f.exists(late.Path)||!f.exists("manifests/"+f.id(8)+".json"){t.Fatalf("removed=%d preview=%+v",removed,preview.Stats)}
}
func TestBulkAuthorizationKeepsChangedIdentityAndManifestReferences(t *testing.T){
 f:=newFixture(t,10);r:=f.roots(10,3);a:=f.build(r).Authorize()
 f.publish(1,[]File{f.shared,f.orphan})
 f.write(f.obsolete.Path,[]byte("changed"))
 p,e:=BuildAuthorized(context.Background(),f.root,r,f.now,a);if e!=nil{t.Fatal(e)}
 if _,ok:=p.manifests["manifests/"+f.id(1)+".json"];ok{t.Fatal("changed manifest selected")}
 for _,rel:=range []string{f.orphan.Path,f.obsolete.Path}{if _,ok:=p.files[rel];ok{t.Fatalf("protected or changed file selected: %s",rel)}}
 if _,e=p.Sweep(context.Background(),r,512);e!=nil{t.Fatal(e)}
 if !f.exists(f.orphan.Path)||!f.exists(f.obsolete.Path)||!f.exists("manifests/"+f.id(1)+".json"){t.Fatal("changed or protected entry removed")}
}
func TestBulkAuthorizationDoesNotBypassNewLease(t *testing.T){
 f:=newFixture(t,10);a:=f.build(f.roots(10,3)).Authorize();r:=f.roots(10,1)
 p,e:=BuildAuthorized(context.Background(),f.root,r,f.now,a);if e!=nil{t.Fatal(e)}
 if p.Stats.ExpiredManifests!=0{t.Fatalf("leased manifest selected: %+v",p.Stats)}
 if _,ok:=p.files[f.obsolete.Path];ok{t.Fatal("leased reference selected")}
}
func TestBulkAuthorization5300Versions(t *testing.T){
 f:=newFixture(t,5300);r:=f.roots(5300,5293);ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 preview:=f.build(r);a:=preview.Authorize()
 manifests,parquet,batches:=0,0,0
 for i:=0;i<100;i++{
  p,e:=BuildAuthorized(ctx,f.root,r,f.now,a);if e!=nil{t.Fatal(e)}
  v,e:=p.Sweep(ctx,r,512);if e!=nil{t.Fatal(e)}
  if v.RemovedManifests+v.RemovedParquet+v.RemovedDirs>512{t.Fatal("batch bound exceeded")}
  manifests+=v.RemovedManifests;parquet+=v.RemovedParquet;batches++
  if !v.More{break}
 }
 if manifests!=preview.Stats.ExpiredManifests||parquet!=preview.Stats.UnreferencedParquet||batches<2||!f.exists(f.shared.Path){t.Fatalf("removed manifests=%d parquet=%d batches=%d preview=%+v",manifests,parquet,batches,preview.Stats)}
}
