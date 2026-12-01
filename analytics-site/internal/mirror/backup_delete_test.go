package mirror

import(
 "context"
 "errors"
 "fmt"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
)
func TestDeleteCloudBackupOnlySelectedPublishedKey(t *testing.T){
 id:=newID(123)
 c:=BackupConfig{Target:"s3",S3Bucket:"bucket",S3Prefix:"analytics-site",S3Region:"test",S3AccessKey:"fixture",S3SecretKey:"fixture-secret",S3PathStyle:true}
 key:=s3BackupKey(c.S3Prefix,id,fmt.Sprintf("analytics-site-%s-backup-%019d.objects.json",id,123))
 tag:=`"fixture-etag"`
 calls:=[]string{}
 srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  calls=append(calls,r.Method)
  if r.URL.Path!="/bucket/"+key{t.Errorf("unexpected key %s",r.URL.Path)}
  switch r.Method{
  case "HEAD":w.Header().Set("ETag",tag);w.Header().Set("Content-Length","100");w.WriteHeader(200)
  case "DELETE":
   if r.Header.Get("If-Match")!=tag||!strings.Contains(r.Header.Get("Authorization"),"SignedHeaders=host;if-match;"){t.Error("conditional delete not signed")}
   w.WriteHeader(204)
  default:t.Error("unexpected request");w.WriteHeader(400)
  }
 }));defer srv.Close();c.S3Endpoint=srv.URL
 req:=backupDeleteRequest{Key:key,ETag:tag,Bytes:100}
 if e:=deleteCloudBackup(context.Background(),c,req);e!=nil{t.Fatal(e)}
 if strings.Join(calls,",")!="HEAD,DELETE"{t.Fatalf("calls %v",calls)}
 calls=nil;req.ETag=`"old"`
 if e:=deleteCloudBackup(context.Background(),c,req);!errors.Is(e,errBackupDeleteChanged){t.Fatal(e)}
 if strings.Join(calls,",")!="HEAD"{t.Fatal("stale object deleted")}
 calls=nil;req.Key=objectBlobKey(c,strings.Repeat("a",64))
 if e:=deleteCloudBackup(context.Background(),c,req);!errors.Is(e,errBackupDeleteChanged)||len(calls)!=0{t.Fatal("shared blob eligible for deletion")}
}
func TestDeleteLocalBackupChecksDigestAndHistory(t *testing.T){
 root,dir:=t.TempDir(),t.TempDir()
 id:=newID(123)
 name:=fmt.Sprintf("analytics-site-%s-backup-%019d.tar.gz",id,123)
 filename:=filepath.Join(dir,name)
 if e:=os.WriteFile(filename,[]byte("archive"),0600);e!=nil{t.Fatal(e)}
 digest,e:=fileSHA256(context.Background(),filename);if e!=nil{t.Fatal(e)}
 c:=BackupConfig{Target:"local",LocalDir:dir}
 h:=backupHistory{Version:backupHistoryVersion,Records:[]BackupRecord{{Target:"local",Object:name,ArchivePath:filename,SHA256:digest,Bytes:7}}}
 req:=backupDeleteRequest{Key:name,SHA256:digest,Bytes:7}
 if e=deleteLocalBackup(context.Background(),c,root,req,backupHistory{});!errors.Is(e,errBackupDeleteChanged){t.Fatal("untracked file accepted")}
 if e=os.WriteFile(filename,[]byte("changed"),0600);e!=nil{t.Fatal(e)}
 if e=deleteLocalBackup(context.Background(),c,root,req,h);!errors.Is(e,errBackupDeleteChanged){t.Fatal("changed file accepted")}
 if e=os.WriteFile(filename,[]byte("archive"),0600);e!=nil{t.Fatal(e)}
 if e=deleteLocalBackup(context.Background(),c,root,req,h);e!=nil{t.Fatal(e)}
 if _,e=os.Stat(filename);!os.IsNotExist(e){t.Fatal("archive not deleted")}
}
