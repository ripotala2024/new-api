package mirror

import (
 "archive/tar"
 "bytes"
 "compress/gzip"
 "context"
 "encoding/hex"
 "encoding/json"
 "errors"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestBackupConfigRejectsUnsafePrefix(t *testing.T) {
 cfg := BackupConfig{Target:"s3",S3Endpoint:"https://minio.example",S3Bucket:"bucket",S3Prefix:"../escape",S3Region:"us-east-1",S3AccessKey:"access",S3SecretKey:"secret"}
 if err:=cfg.Validate();err==nil{t.Fatal("unsafe S3 prefix accepted")}
}

func backupFixture(t *testing.T)(Manifest,[]backupSource){
 t.Helper()
 id:=newID(1)
 data:=[]byte("immutable fixture")
 rel:="immutable/"+id+"/common/2026-11-27/rows.parquet"
 m:=Manifest{Manifest:snapshot.Manifest{ID:id,SchemaVersion:1,RuleVersion:RuleVersion,Timezone:"Asia/Shanghai",Files:[]snapshot.File{{Path:rel,SHA256:hex.EncodeToString(sha256Bytes(data)),Rows:1}}},Sequence:1,Progress:map[string]Progress{}}
 raw,e:=json.Marshal(m);if e!=nil{t.Fatal(e)}
 return m,[]backupSource{{ArchivePath:"CURRENT",Role:"current",Data:[]byte(id+"\n")},{ArchivePath:"manifests/"+id+".json",Role:"manifest",Data:raw},{ArchivePath:rel,Role:"snapshot",Data:data}}
}
func TestBackupArchiveRoundTrip(t *testing.T){
 m,sources:=backupFixture(t)
 archive,index,e:=createBackupArchive(context.Background(),BackupConfig{Target:"s3",StagingDir:t.TempDir()},"backup-test",m.ID,sources)
 if e!=nil{t.Fatal(e)};defer os.Remove(archive)
 if len(index.Files)!=3{t.Fatalf("files=%d",len(index.Files))}
 verified,e:=VerifyBackupArchive(archive);if e!=nil||verified.SnapshotID!=m.ID||len(verified.Files)!=3{t.Fatalf("%+v %v",verified,e)}
 // The create path must also reject an external modification before upload.
 bad:=append([]backupSource(nil),sources...);bad[2].Data=[]byte("corrupted")
 if _,_,e=createBackupArchive(context.Background(),BackupConfig{Target:"s3",StagingDir:t.TempDir()},"bad",m.ID,bad);e==nil{t.Fatal("corrupted original snapshot accepted on creation")}
}

// Deliberately bypass createBackupArchive to test independently forged,
// self-consistent outer indexes. Verification must reject against the inner
// original snapshot inventory, not trust checksums supplied by the uploader.
func testArchiveBytes(t *testing.T,id string,sources []backupSource)[]byte{
 t.Helper()
 index:=BackupManifest{FormatVersion:backupManifestVersion,SnapshotID:id,BackupID:"test",Compression:"gzip",CreatedAt:1}
 for _,src:=range sources{index.Files=append(index.Files,BackupFile{Path:src.ArchivePath,Role:src.Role,Size:int64(len(src.Data)),SHA256:hex.EncodeToString(sha256Bytes(src.Data))})}
 raw,e:=json.Marshal(index);if e!=nil{t.Fatal(e)}
 var buf bytes.Buffer
 gz:=gzip.NewWriter(&buf);tw:=tar.NewWriter(gz)
 if e=writeTarBytes(tw,"backup-manifest.json",raw);e!=nil{t.Fatal(e)}
 for _,src:=range sources{if e=writeTarBytes(tw,src.ArchivePath,src.Data);e!=nil{t.Fatal(e)}}
 if e=tw.Close();e!=nil{t.Fatal(e)};if e=gz.Close();e!=nil{t.Fatal(e)}
 return buf.Bytes()
}
func TestBackupArchiveRejectsMismatchedOriginalManifest(t *testing.T){
 m,sources:=backupFixture(t)
 ctx:=context.Background()
 good:=testArchiveBytes(t,m.ID,sources)
 if _,e:=VerifyBackupStream(ctx,bytes.NewReader(good));e!=nil{t.Fatal(e)}
 for _,kind:=range []string{"digest","missing","extra","duplicate","current","manifest","metadata"}{
  t.Run(kind,func(t *testing.T){
   bad:=append([]backupSource(nil),sources...)
   switch kind{
   case "digest":bad[2].Data=[]byte("outer checksum recalculated after corruption")
   case "missing":bad=bad[:2]
   case "extra":bad=append(bad,backupSource{ArchivePath:"immutable/"+m.ID+"/common/2026-11-28/rows.parquet",Role:"snapshot",Data:[]byte("extra")})
   case "duplicate":bad=append(bad,bad[2])
   case "current":bad[0].Data=[]byte(newID(2)+"\n")
   case "manifest":bad[1].Data=[]byte("{}")
   case "metadata":bad=append(bad,backupSource{ArchivePath:"untrusted.env",Role:"metadata",Data:[]byte("secret")})
   }
   if _,e:=VerifyBackupStream(ctx,bytes.NewReader(testArchiveBytes(t,m.ID,bad)));e==nil{t.Fatal("invalid archive accepted")}
  })
 }
 crc:=append([]byte(nil),good...);crc[len(crc)-8]^=0xff
 for _,bad:=range [][]byte{crc,good[:len(good)-4],append(append([]byte(nil),good...),good...)}{
  if _,e:=VerifyBackupStream(ctx,bytes.NewReader(bad));e==nil{t.Fatal("invalid gzip footer or trailing member accepted")}
 }
}
func TestBackupSharedGateAndStreamingVerify(t *testing.T){
 m,sources:=backupFixture(t)
 data:=testArchiveBytes(t,m.ID,sources)
 s:=&Server{opt:Options{Backup:BackupConfig{Target:"local"}}}
 if !s.backups.tryAcquire(backupOperationCreate){t.Fatal("备份门禁未空闲")}
 for _,kind:=range []string{"create","verify"}{
  w:=httptest.NewRecorder()
  if kind=="create"{s.backupCreate(w,httptest.NewRequest(http.MethodPost,"/",strings.NewReader(`{"snapshot_id":"latest"}`)))}else{s.backupVerify(w,httptest.NewRequest(http.MethodPost,"/",bytes.NewReader(data)))}
  if w.Code!=http.StatusConflict||!strings.Contains(w.Body.String(),"BACKUP_BUSY"){t.Fatalf("%s: %d %s",kind,w.Code,w.Body.String())}
 }
 s.backups.release()
 // No Store or staging directory supplied: verification must not use disk.
 w:=httptest.NewRecorder();s.backupVerify(w,httptest.NewRequest(http.MethodPost,"/",bytes.NewReader(data)))
 if w.Code!=http.StatusOK{t.Fatalf("%d %s",w.Code,w.Body.String())}
 var result struct{RestoreReady *bool `json:"restore_ready"`;Scope string `json:"verification_scope"`}
 if e:=json.Unmarshal(w.Body.Bytes(),&result);e!=nil||result.RestoreReady==nil||*result.RestoreReady||result.Scope!="archive-and-original-snapshot-manifest"{t.Fatalf("%+v %v",result,e)}
}
func TestBackupDiskBudgetWriter(t *testing.T){
 var b bytes.Buffer
 free:=backupMinimumReserve+10
 w:=&backupBudgetWriter{ctx:context.Background(),w:&b,remaining:8,free:func()(uint64,bool){return free,true}}
 if n,e:=w.Write([]byte("1234"));e!=nil||n!=4{t.Fatal(n,e)}
 if _,e:=w.Write([]byte("12345"));!errors.Is(e,errBackupDisk){t.Fatalf("total budget: %v",e)}
 free=backupMinimumReserve+2
 if _,e:=w.Write([]byte("123"));!errors.Is(e,errBackupDisk){t.Fatalf("reserve: %v",e)}
 if b.String()!="1234"{t.Fatal("guard wrote rejected bytes")}
 dir:=t.TempDir()
 if e:=os.WriteFile(filepath.Join(dir,"orphan.tar.gz"),make([]byte,1024*1024),0600);e!=nil{t.Fatal(e)}
 if _,e:=backupStageBudget(dir,BackupConfig{Target:"s3",StagingLimitMB:1});!errors.Is(e,errBackupDisk){t.Fatalf("stale staging not counted: %v",e)}
}
