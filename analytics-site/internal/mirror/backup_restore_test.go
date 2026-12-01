package mirror

import (
 "bytes"
 "context"
 "encoding/json"
 "fmt"
 "io"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"
)

func TestCloudBackupListAndRead(t *testing.T){
 id:=newID(123)
 cfg:=BackupConfig{Target:"s3",S3Bucket:"bucket",S3Prefix:"analytics-site",S3Region:"ap-guangzhou",S3AccessKey:"fixture",S3SecretKey:"fixture-secret",S3PathStyle:true}
 key:=s3BackupKey(cfg.S3Prefix,id,fmt.Sprintf("analytics-site-%s-backup-%019d.tar.gz",id,123))
 calls:=0
 srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  calls++
  if r.Header.Get("x-amz-content-sha256")==""||!strings.HasPrefix(r.Header.Get("Authorization"),"AWS4-HMAC-SHA256 Credential=fixture/"){t.Error("unsigned cloud request")}
  if r.URL.Query().Get("prefix")!=""{
   if r.URL.Query().Get("prefix")!="analytics-site/snapshots/"||r.URL.Query().Get("max-keys")!="100"{t.Error("listing not bounded")}
   if r.URL.Query().Get("marker")==key{fmt.Fprint(w,"<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>");return}
   fmt.Fprintf(w,"<ListBucketResult><IsTruncated>true</IsTruncated><Contents><Key>outside/private.tar.gz</Key><Size>10</Size></Contents><Contents><Key>%s</Key><Size>4</Size><LastModified>2026-11-28T00:00:00Z</LastModified></Contents></ListBucketResult>",key)
   return
  }
  if r.URL.Path!="/bucket/"+key{t.Errorf("invalid object path %s",r.URL.Path);w.WriteHeader(404);return}
  fmt.Fprint(w,"data")
 }));defer srv.Close();cfg.S3Endpoint=srv.URL
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
 list,e:=listCloudBackups(ctx,cfg,"")
 if e!=nil||len(list.Objects)!=1||list.Objects[0].SnapshotID!=id||list.NextMarker!=key{t.Fatalf("list %+v %v",list,e)}
 next,e:=listCloudBackups(ctx,cfg,list.NextMarker);if e!=nil||len(next.Objects)!=0||next.NextMarker!=""{t.Fatalf("next %+v %v",next,e)}
 rc,snapshot,e:=openCloudBackup(ctx,cfg,key);if e!=nil{t.Fatal(e)}
 data,e:=io.ReadAll(rc);rc.Close();if e!=nil||snapshot!=id||string(data)!="data"{t.Fatal("wrong object")}
 if _,_,e=openCloudBackup(ctx,cfg,"outside/private.tar.gz");e==nil{t.Fatal("outside prefix accepted")}
 if _,e=listCloudBackups(ctx,cfg,"outside");e==nil{t.Fatal("outside marker accepted")}
 if calls!=3{t.Fatalf("unexpected requests %d",calls)}
 cfg.S3PathStyle=false;cfg.S3Endpoint="https://cos.ap-guangzhou.myqcloud.com"
 u,e:=backupS3URL(cfg,key);if e!=nil||u.Host!="bucket.cos.ap-guangzhou.myqcloud.com"||u.Path!="/"+key{t.Fatalf("COS virtual host: %v %v",u,e)}
}

func TestRestoreArchiveStagesWithoutActivation(t *testing.T){
 m,sources:=backupFixture(t)
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 m.CoverageStart=from;m.DataAsOf=from+86400
 for _,k:=range kinds{m.Progress[k]=Progress{New:Cursor{Stamp:m.DataAsOf*specs[k].Scale},AsOf:m.DataAsOf}}
 b,e:=json.Marshal(m);if e!=nil{t.Fatal(e)};sources[1].Data=b
 bound:=strings.Repeat("a",64)
 sources=append(sources,
  backupSource{ArchivePath:"MODE",Role:"metadata",Data:[]byte("mirror\n")},
  backupSource{ArchivePath:"SOURCE_IDENTITY",Role:"metadata",Data:[]byte(bound+"\n")},
  backupSource{ArchivePath:"settings.json",Role:"metadata",Data:[]byte(`{"DuckDBMemoryMB":99999}`)},
  backupSource{ArchivePath:"currency.json",Role:"metadata",Data:[]byte(`{"usd_to_cny":999}`)},
  backupSource{ArchivePath:"sync-runs.json",Role:"metadata",Data:[]byte(`[]`)})
 data:=testArchiveBytes(t,m.ID,sources)
 ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
 root:=t.TempDir()
 existing:=filepath.Join(root,"existing")
 if e=os.Mkdir(existing,0700);e!=nil{t.Fatal(e)}
 sentinel:=filepath.Join(existing,"keep");if e=os.WriteFile(sentinel,[]byte("keep"),0600);e!=nil{t.Fatal(e)}
 if _,e=restoreBackupStream(ctx,bytes.NewReader(data),existing,m.ID,nil);e==nil{t.Fatal("existing directory overwritten")}
 if v,e:=os.ReadFile(sentinel);e!=nil||string(v)!="keep"{t.Fatal("existing directory damaged")}
 staged:=filepath.Join(root,"staged")
 out,e:=restoreBackupStream(ctx,bytes.NewReader(data),staged,m.ID,nil)
 if e!=nil{t.Fatal(e)}
 if out.Prepared||out.SourceIdentity!=bound||out.DataAsOf!=m.DataAsOf{t.Fatalf("out %+v",out)}
 for _,name:=range []string{"settings.json","currency.json","sync-runs.json"}{if _,e=os.Stat(filepath.Join(staged,name));!os.IsNotExist(e){t.Fatal("test machine runtime metadata restored: "+name)}}
 if e=checkBootstrapFiles(staged);e==nil{t.Fatal("unprepared restore allowed startup")}
 loaded,e:=NewStore(staged,400,0);if e!=nil||loaded.Current().ID!=m.ID||loaded.Current().DataAsOf!=m.DataAsOf{t.Fatalf("restored snapshot %v",e)}
 for name,blob:=range map[string][]byte{"truncated":data[:len(data)-4],"trailing":append(append([]byte(nil),data...),data...)}{
  dest:=filepath.Join(root,name)
  if _,e=restoreBackupStream(ctx,bytes.NewReader(blob),dest,m.ID,nil);e==nil{t.Fatalf("bad archive %s",name)}
  if _,e=os.Stat(dest);!os.IsNotExist(e){t.Fatalf("failed stage remains %s",name)}
 }
 bad:=filepath.Join(root,"wrong-snapshot")
 if _,e=restoreBackupStream(ctx,bytes.NewReader(data),bad,newID(999),nil);e==nil{t.Fatal("object identity mismatch accepted")}
 if _,e=os.Stat(bad);!os.IsNotExist(e){t.Fatal("wrong snapshot stage remains")}
 canceled,c:=context.WithCancel(ctx);c()
 dest:=filepath.Join(root,"canceled")
 if _,e=restoreBackupStream(canceled,bytes.NewReader(data),dest,m.ID,nil);e==nil{t.Fatal("canceled restore accepted")}
 if _,e=os.Stat(dest);!os.IsNotExist(e){t.Fatal("canceled stage remains")}
}
func TestRestoreAnchorOrdering(t *testing.T){
 a:=restoreAnchor{ID:1,CreatedAt:10};b:=restoreAnchor{ID:2,CreatedAt:10}
 if !restoreAnchorBefore(a,b,false)||restoreAnchorBefore(a,b,true)||!restoreAnchorBefore(b,a,true){t.Fatal("incorrect edge tie break")}
}
