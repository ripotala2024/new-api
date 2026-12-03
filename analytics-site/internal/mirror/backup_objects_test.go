package mirror

import (
 "bytes"
 "context"
 "encoding/hex"
 "encoding/json"
 "io"
 "net/http"
 "net/http/httptest"
 "strings"
 "sync"
 "testing"
 "time"
)

func TestObjectBackupPublicationReuseAndCorruption(t *testing.T){
 m,sources:=backupFixture(t)
 from:=time.Now().Add(-48*time.Hour).Unix()
 to:=from+86400
 m.CoverageStart=from;m.DataAsOf=to
 for _,kind:=range kinds{m.Progress[kind]=Progress{AsOf:to,New:Cursor{Stamp:to*specs[kind].Scale}}}
 raw,e:=json.Marshal(m);if e!=nil{t.Fatal(e)};sources[1].Data=raw
 sources=append(sources,
  backupSource{ArchivePath:"MODE",Role:"metadata",Data:[]byte("mirror\n")},
  backupSource{ArchivePath:"SOURCE_IDENTITY",Role:"metadata",Data:[]byte(strings.Repeat("a",64)+"\n")},
  backupSource{ArchivePath:sourceSiteFile,Role:"metadata",Data:[]byte(`{"version":1,"local_site":"fixture"}`)})
 var mu sync.Mutex
 blobs:=map[string][]byte{};blobPuts:=0;markers:=0
 srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  mu.Lock();defer mu.Unlock()
  key:=strings.TrimPrefix(r.URL.Path,"/bucket/")
  switch r.Method{
  case http.MethodGet:
   b,ok:=blobs[key];if !ok{w.WriteHeader(404);return};_,_=w.Write(b)
  case http.MethodPut:
   b,e:=io.ReadAll(r.Body);if e!=nil{w.WriteHeader(500);return}
   if hex.EncodeToString(sha256Bytes(b))!=r.Header.Get("x-amz-content-sha256"){w.WriteHeader(400);return}
   if strings.HasSuffix(key,".objects.json"){
    var idx BackupManifest
    if json.Unmarshal(b,&idx)!=nil{w.WriteHeader(400);return}
    for _,f:=range idx.Files{if _,ok:=blobs["analytics/objects-v1/sha256/"+f.SHA256];!ok{w.WriteHeader(409);return}}
    markers++
   }else{blobPuts++}
   blobs[key]=b;w.WriteHeader(200)
  default:w.WriteHeader(405)
  }
 }));defer srv.Close()
 cfg:=BackupConfig{Target:"s3",S3Endpoint:srv.URL,S3Bucket:"bucket",S3Prefix:"analytics",S3Region:"us-east-1",S3PathStyle:true,S3AccessKey:"fixture",S3SecretKey:"secret"}
 ctx:=context.Background()
 first,e:=publishObjectBackup(ctx,cfg,m.ID,sources);if e!=nil{t.Fatal(e)}
 if first.UploadedBytes<=0||first.Format!="objects"{t.Fatal(first)}
 mu.Lock();initialPuts:=blobPuts;mu.Unlock()
 second,e:=publishObjectBackup(ctx,cfg,m.ID,sources);if e!=nil{t.Fatal(e)}
 if second.UploadedBytes!=0||second.ReusedBytes!=second.Bytes{t.Fatal(second)}
 mu.Lock();if blobPuts!=initialPuts||markers!=2{t.Error("unexpected upload or marker count")};mu.Unlock()
 got:=map[string][]byte{}
 idx,e:=processObjectBackup(ctx,cfg,second.Object,nil,func(f BackupFile,r io.Reader)error{b,e:=io.ReadAll(r);got[f.Path]=b;return e})
 if e!=nil||idx.SnapshotID!=m.ID||!bytes.Equal(got[sources[2].ArchivePath],sources[2].Data){t.Fatal(idx,e)}
 mu.Lock();blobs[objectBlobKey(cfg,hex.EncodeToString(sha256Bytes(sources[2].Data)))]=[]byte("bad");mu.Unlock()
 if _,e=processObjectBackup(ctx,cfg,second.Object,nil,nil);e==nil{t.Fatal("corruption accepted")}
 if _,e=publishObjectBackup(ctx,cfg,m.ID,sources);e==nil{t.Fatal("corrupt object overwritten")}
 mu.Lock();if markers!=2||blobPuts!=initialPuts{t.Error("failed backup changed cloud")};mu.Unlock()
}
