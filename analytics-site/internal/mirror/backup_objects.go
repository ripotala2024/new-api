package mirror

import (
 "bytes"
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "net/http"
 "os"
 "path"
 "strings"
 "time"
)

// Content-addressed objects are immutable by convention. Publishing the
// small snapshot marker is the last step; incomplete uploads are not listed.
func objectBlobKey(c BackupConfig,digest string)string{return path.Join(c.S3Prefix,"objects-v1","sha256",digest)}
func validateObjectBackupIndex(index BackupManifest)error{
 if index.Compression!="none"{return errors.New("invalid object backup format")}
 legacy:=index;legacy.Compression="gzip"
 if e:=validateBackupIndex(legacy);e!=nil{return e}
 required:=map[string]bool{"MODE":false,"SOURCE_IDENTITY":false,sourceSiteFile:false}
 for _,f:=range index.Files{
  if f.Size>maxBackupArchiveSize{return errBackupArchiveLimit}
  switch f.Path{case "settings.json","currency.json","sync-runs.json":return errors.New("runtime metadata excluded from object backups")}
  if _,ok:=required[f.Path];ok{required[f.Path]=true}
 }
 for _,ok:=range required{if !ok{return errors.New("object backup requires current source metadata")}}
 return nil
}
func verifyObjectMetadata(f BackupFile,b []byte)error{
 switch f.Path{
 case "MODE":if strings.TrimSpace(string(b))!="mirror"{return errors.New("mirror mode required")}
 case "SOURCE_IDENTITY":if !validBackupDigest(strings.TrimSpace(string(b))){return errors.New("invalid source identity")}
 case sourceSiteFile:
  var m sourceSiteMetadata
  if json.Unmarshal(b,&m)!=nil||m.Version!=1||strings.TrimSpace(m.LocalSite)==""{return errors.New("invalid stable source site")}
 }
 return nil
}
func objectBackupIndex(ctx context.Context,id,backupID string,sources []backupSource)(BackupManifest,error){
 index:=BackupManifest{FormatVersion:backupManifestVersion,BackupID:backupID,SnapshotID:id,CreatedAt:time.Now().Unix(),Compression:"none"}
 progress := backupProgress{TotalFiles: len(sources), RemainingFiles: len(sources), UnclassifiedFiles: len(sources)}
 reportBackupProgress(ctx, "hashing", progress)
 for _,src:=range sources{
  if e:=ctx.Err();e!=nil{return index,e}
  size,hash,e:=sourceBytes(ctx, src);if e!=nil{return index,e}
  index.Files=append(index.Files,BackupFile{Path:src.ArchivePath,Role:src.Role,Size:size,SHA256:hash})
  progress.HashedFiles++
  reportBackupProgress(ctx, "hashing", progress)
 }
 if e:=validateObjectBackupIndex(index);e!=nil{return index,e}
 var original Manifest
 for i,f:=range index.Files{
  if f.Path!="CURRENT"&&f.Role!="manifest"&&f.Path!="MODE"&&f.Path!="SOURCE_IDENTITY"&&f.Path!=sourceSiteFile{continue}
  b,e:=readBackupSourceSmall(sources[i],maxBackupManifestSize);if e!=nil{return index,e}
  if e=verifyObjectMetadata(f,b);e!=nil{return index,e}
  if f.Path=="CURRENT"&&strings.TrimSpace(string(b))!=id{return index,errors.New("CURRENT mismatch")}
  if f.Role=="manifest"{if e=json.Unmarshal(b,&original);e!=nil{return index,e}}
 }
 if e:=validateBackupSnapshot(index,original);e!=nil{return index,e}
 return index,validateRestoreProgress(original)
}
func readBackupSourceSmall(src backupSource,limit int64)([]byte,error){
 if src.Data!=nil{if int64(len(src.Data))>limit{return nil,errBackupArchiveLimit};return src.Data,nil}
 return readSmallBackupFile(src.FilePath,limit)
}
func objectRequest(ctx context.Context,c BackupConfig,method,key string,body io.Reader,size int64,digest string)(*http.Response,error){
 u,e:=backupS3URL(c,key);if e!=nil{return nil,e}
 if body!=nil&&size==0{body=http.NoBody}
 req,e:=http.NewRequestWithContext(ctx,method,u.String(),body);if e!=nil{return nil,e}
 if method==http.MethodPut{req.ContentLength=size;req.Header.Set("Content-Type","application/octet-stream")}
 req.Header.Set("x-amz-content-sha256",digest);signAWSRequest(req,c,digest,time.Now().UTC())
 resp,e:=backupS3Client.Do(req);if e!=nil{return nil,errors.New("cloud object request failed")}
 return resp,nil
}
func getBackupObject(ctx context.Context,c BackupConfig,key string)(*http.Response,error){
 return objectRequest(ctx,c,http.MethodGet,key,nil,0,hex.EncodeToString(sha256Bytes(nil)))
}
func verifyObjectPayload(ctx context.Context,resp *http.Response,f BackupFile,consume func(io.Reader)error)error{
 defer resp.Body.Close()
 if resp.StatusCode!=http.StatusOK{return fmt.Errorf("cloud object HTTP %d",resp.StatusCode)}
 if resp.ContentLength>=0&&resp.ContentLength!=f.Size{return errors.New("object length mismatch")}
 h:=sha256.New();raw:=backupContextReader{ctx:ctx,r:resp.Body}
 lr:=&io.LimitedReader{R:io.TeeReader(raw,h),N:f.Size}
 if consume==nil{consume=func(r io.Reader)error{_,e:=io.Copy(io.Discard,r);return e}}
 if e:=consume(lr);e!=nil{return e};if lr.N!=0{return io.ErrUnexpectedEOF}
 var tail [1]byte
 if n,e:=io.ReadFull(raw,tail[:]);n!=0||e!=io.EOF{return errors.New("cloud object length or stream mismatch")}
 if hex.EncodeToString(h.Sum(nil))!=f.SHA256{return errors.New("cloud object SHA-256 mismatch")}
 return nil
}
func verifyOrUploadBlob(ctx context.Context,c BackupConfig,f BackupFile,src backupSource,report func(string))(bool,error){
 key:=objectBlobKey(c,f.SHA256)
 resp,e:=getBackupObject(ctx,c,key);if e!=nil{return false,e}
 if resp.StatusCode==http.StatusOK{
  report("verifying_object")
  return true,verifyObjectPayload(ctx,resp,f,nil)
 }
 status:=resp.StatusCode;resp.Body.Close()
 // A missing object may be created. A damaged or inaccessible one is not
 // overwritten, and no existing marker or blob is deleted.
 if status!=http.StatusNotFound{return false,fmt.Errorf("cloud object lookup HTTP %d",status)}
 report("uploading_object")
 var reader io.Reader
 if src.Data!=nil{reader=bytes.NewReader(src.Data)}else{
  file,e:=os.Open(src.FilePath);if e!=nil{return false,e};defer file.Close();st,e:=file.Stat();if e!=nil||!st.Mode().IsRegular()||st.Size()!=f.Size{return false,errors.New("backup source changed")};reader=file
 }
 resp,e=objectRequest(ctx,c,http.MethodPut,key,backupContextReader{ctx:ctx,r:reader},f.Size,f.SHA256)
 if e!=nil{return false,e};status=resp.StatusCode;resp.Body.Close()
 if status<200||status>=300{return false,fmt.Errorf("cloud object upload HTTP %d",status)}
 report("verifying_upload")
 resp,e=getBackupObject(ctx,c,key);if e!=nil{return false,e}
 return false,verifyObjectPayload(ctx,resp,f,nil)
}
func publishObjectBackup(ctx context.Context,c BackupConfig,id string,sources []backupSource)(BackupRecord,error){
 backupID:=fmt.Sprintf("backup-%019d",time.Now().UnixNano())
 index,e:=objectBackupIndex(ctx,id,backupID,sources);if e!=nil{return BackupRecord{},e}
 raw,e:=json.Marshal(index);if e!=nil||int64(len(raw))>maxBackupManifestSize{return BackupRecord{},errBackupArchiveLimit}
 result:=BackupRecord{BackupID:backupID,SnapshotID:id,CreatedAt:index.CreatedAt,Target:"s3",Format:"objects",Files:len(index.Files),SHA256:hex.EncodeToString(sha256Bytes(raw))}
 progress := backupProgress{TotalFiles: len(index.Files), HashedFiles: len(index.Files), RemainingFiles: len(index.Files), UnclassifiedFiles: len(index.Files)}
 reportObject := func(phase string) {
  view := progress
  view.UnclassifiedFiles-- // 当前对象的 GET 已确认存在或不存在，其他对象尚未检查。
  if phase == "uploading_object" {
   view.PendingUploadFiles = 1
  }
  reportBackupProgress(ctx, phase, view)
 }
 for i,f:=range index.Files{
  if e=ctx.Err();e!=nil{return BackupRecord{},e}
  reportBackupProgress(ctx, "checking_objects", progress)
  reused,e:=verifyOrUploadBlob(ctx,c,f,sources[i],reportObject);if e!=nil{return BackupRecord{},e}
  progress.ProcessedFiles++
  progress.RemainingFiles--
  progress.UnclassifiedFiles--
  if reused {
   progress.ReusedFiles++
   progress.ReusedBytes += f.Size
  } else {
   progress.UploadedFiles++
   progress.UploadedBytes += f.Size
  }
 }
 result.UploadedBytes = progress.UploadedBytes
 result.ReusedBytes = progress.ReusedBytes
 result.Bytes = progress.UploadedBytes + progress.ReusedBytes
 reportBackupProgress(ctx, "checking_objects", progress)
 if e=beginBackupPublish(ctx);e!=nil{return BackupRecord{},e}
 key:=s3BackupKey(c.S3Prefix,id,"analytics-site-"+id+"-"+backupID+".objects.json")
 resp,e:=objectRequest(ctx,c,http.MethodPut,key,bytes.NewReader(raw),int64(len(raw)),result.SHA256)
 if e!=nil{return BackupRecord{},e};status:=resp.StatusCode;resp.Body.Close()
 if status<200||status>=300{return BackupRecord{},fmt.Errorf("cloud manifest HTTP %d",status)}
 resp,e=getBackupObject(ctx,c,key);if e!=nil{return BackupRecord{},e}
 if e=verifyObjectPayload(ctx,resp,BackupFile{Size:int64(len(raw)),SHA256:result.SHA256},nil);e!=nil{return BackupRecord{},e}
 result.Object=key;return result,nil
}
func(s *Store) BackupObjects(ctx context.Context,c BackupConfig,snapshotID string)(BackupRecord,error){
 m,e:=s.pinBackupManifest(ctx,snapshotID);if e!=nil{return BackupRecord{},e}
 if m.ID!=s.Current().ID{return BackupRecord{},errors.New("object backup requires current complete snapshot")}
 return s.backupObjectSnapshot(ctx,c,m)
}

func(s *Store) backupObjectSnapshot(ctx context.Context,c BackupConfig,m Manifest)(BackupRecord,error){
 if c.Target!="s3"{return BackupRecord{},errors.New("object backup requires S3-compatible storage")}
 if e:=c.Validate();e!=nil{return BackupRecord{},e}
 if m.Bulk!=nil{return BackupRecord{},errors.New("object backup requires current complete snapshot")}
 sources,e:=collectBackupSources(ctx,s.Root,m,true);if e!=nil{return BackupRecord{},e}
 result,e:=publishObjectBackup(ctx,c,m.ID,sources);if e!=nil{return BackupRecord{},e}
 if e=appendBackupRecord(s.Root,result);e!=nil{return BackupRecord{},e};return result,nil
}
func processObjectBackup(ctx context.Context,c BackupConfig,key string,onIndex func(BackupManifest)error,consume func(BackupFile,io.Reader)error)(BackupManifest,error){
 var index BackupManifest
 id,backupID,format,ok:=cloudBackupKind(c,key)
 if !ok||format!="objects"||path.Clean(key)!=key{return index,errors.New("invalid object backup key")}
 resp,e:=getBackupObject(ctx,c,key);if e!=nil{return index,e}
 raw,e:=func()([]byte,error){
  defer resp.Body.Close()
  if resp.StatusCode!=http.StatusOK{return nil,fmt.Errorf("cloud manifest HTTP %d",resp.StatusCode)}
  return io.ReadAll(io.LimitReader(backupContextReader{ctx:ctx,r:resp.Body},maxBackupManifestSize+1))
 }()
 if e!=nil||int64(len(raw))>maxBackupManifestSize||json.Unmarshal(raw,&index)!=nil{return index,errors.New("invalid cloud object manifest")}
 if index.SnapshotID!=id||index.BackupID!=backupID{return index,errors.New("object backup identity mismatch")}
 if e=validateObjectBackupIndex(index);e!=nil{return index,e}
 var original Manifest
 // Validate CURRENT, original manifest and source metadata before large
 // downloads. Retain the exact verified bytes for the restore consumer.
 small:=map[string][]byte{}
 for _,f:=range index.Files{
  if f.Path!="CURRENT"&&f.Role!="manifest"&&f.Path!="MODE"&&f.Path!="SOURCE_IDENTITY"&&f.Path!=sourceSiteFile{continue}
  resp,e:=getBackupObject(ctx,c,objectBlobKey(c,f.SHA256));if e!=nil{return index,e}
  if e=verifyObjectPayload(ctx,resp,f,func(r io.Reader)error{b,e:=io.ReadAll(r);if e!=nil{return e};small[f.Path]=b;return verifyObjectMetadata(f,b)});e!=nil{return index,e}
  if f.Path=="CURRENT"&&strings.TrimSpace(string(small[f.Path]))!=id{return index,errors.New("CURRENT mismatch")}
  if f.Role=="manifest"{if e=json.Unmarshal(small[f.Path],&original);e!=nil{return index,e}}
 }
 if e=validateBackupSnapshot(index,original);e!=nil{return index,e}
 if e=validateRestoreProgress(original);e!=nil{return index,e}
 if onIndex!=nil{if e=onIndex(index);e!=nil{return index,e}}
 for _,f:=range index.Files{
  if e=ctx.Err();e!=nil{return index,e}
  if b,ok:=small[f.Path];ok{if consume!=nil{if e=consume(f,bytes.NewReader(b));e!=nil{return index,e}};continue}
  resp,e:=getBackupObject(ctx,c,objectBlobKey(c,f.SHA256));if e!=nil{return index,e}
  var sink func(io.Reader)error
  if consume!=nil{sink=func(r io.Reader)error{return consume(f,r)}}
  if e=verifyObjectPayload(ctx,resp,f,sink);e!=nil{return index,e}
 }
 return index,nil
}
