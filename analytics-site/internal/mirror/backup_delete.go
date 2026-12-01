package mirror

import(
 "context"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "os"
 "path"
 "path/filepath"
 "strings"
 "time"
)

var errBackupDeleteChanged=errors.New("backup deletion target changed")
var errBackupDeleteDenied=errors.New("backup deletion denied")
var errBackupDeleteMissing=errors.New("backup object missing")

// Bind confirmation to the configured destination without disclosing keys.
func backupDeleteTargetID(c BackupConfig)string{
 raw,_:=json.Marshal([]any{c.Target,c.LocalDir,c.S3Endpoint,c.S3Bucket,c.S3Prefix,c.S3Region,c.S3PathStyle})
 return hex.EncodeToString(sha256Bytes(raw))
}
type backupDeleteRequest struct{
 TargetID string `json:"target_id"`
 Target string `json:"target"`
 Key string `json:"key"`
 ETag string `json:"etag,omitempty"`
 Bytes int64 `json:"bytes"`
 SHA256 string `json:"sha256,omitempty"`
 Ack string `json:"ack"`
}
func safeBackupETag(v string)bool{
 if len(v)<3||len(v)>256||v[0]!='"'||v[len(v)-1]!='"'{return false}
 for _,r:=range v[1:len(v)-1]{if r<=32||r>=127||r=='"'||r=='\\'{return false}}
 return true
}
func deleteCloudBackup(ctx context.Context,c BackupConfig,req backupDeleteRequest)error{
 // Only the exact published archive/manifest key is eligible. Never
 // recurse a prefix or remove content-addressed objects shared by backups.
 if _,_,_,ok:=cloudBackupKind(c,req.Key);!ok||path.Clean(req.Key)!=req.Key||!safeBackupETag(req.ETag)||req.Bytes<=0{return errBackupDeleteChanged}
 empty:=hex.EncodeToString(sha256Bytes(nil))
 resp,e:=objectRequest(ctx,c,http.MethodHead,req.Key,nil,0,empty)
 if e!=nil{return e}
 status,tag,size:=resp.StatusCode,resp.Header.Get("ETag"),resp.ContentLength
 resp.Body.Close()
 switch status{case 404:return errBackupDeleteMissing;case 401,403:return errBackupDeleteDenied;case 200:default:return fmt.Errorf("backup HEAD HTTP %d",status)}
 if tag!=req.ETag||size!=req.Bytes{return errBackupDeleteChanged}
 u,e:=backupS3URL(c,req.Key);if e!=nil{return e}
 r,e:=http.NewRequestWithContext(ctx,http.MethodDelete,u.String(),nil);if e!=nil{return e}
 r.Header.Set("If-Match",tag);r.Header.Set("x-amz-content-sha256",empty)
 signAWSRequest(r,c,empty,time.Now().UTC())
 resp,e=backupS3Client.Do(r);if e!=nil{return errors.New("cloud delete request not confirmed")}
 defer resp.Body.Close()
 switch resp.StatusCode{case 200,204:return nil;case 401,403:return errBackupDeleteDenied;case 404:return errBackupDeleteMissing;case 409,412:return errBackupDeleteChanged;default:return fmt.Errorf("cloud delete HTTP %d",resp.StatusCode)}
}
func loadDeleteHistory(root string)(backupHistory,error){
 var h backupHistory
 raw,e:=os.ReadFile(filepath.Join(root,backupHistoryFile))
 if errors.Is(e,os.ErrNotExist){h.Version=backupHistoryVersion;return h,nil}
 if e!=nil{return h,e}
 if json.Unmarshal(raw,&h)!=nil||h.Version!=backupHistoryVersion{return h,errors.New("invalid backup history")}
 return h,nil
}
func deleteLocalBackup(ctx context.Context,c BackupConfig,root string,req backupDeleteRequest,h backupHistory)error{
 if c.Target!="local"||filepath.Base(req.Key)!=req.Key||!validBackupDigest(req.SHA256)||req.Bytes<=0{return errBackupDeleteChanged}
 // Local archive must be a managed history entry in the CURRENT local
 // destination. No caller-supplied absolute path, symlink or live file.
 fake:=BackupConfig{S3Prefix:"local"}
 const suffix=".tar.gz"
 if !strings.HasPrefix(req.Key,"analytics-site-")||!strings.HasSuffix(req.Key,suffix){return errBackupDeleteChanged}
 parts:=strings.SplitN(strings.TrimPrefix(req.Key,"analytics-site-"),"-backup-",2)
 if len(parts)!=2{return errBackupDeleteChanged}
 if _,_,format,ok:=cloudBackupKind(fake,"local/snapshots/"+parts[0]+"/"+req.Key);!ok||format!="archive"{return errBackupDeleteChanged}
 dest:=filepath.Join(c.LocalDir,req.Key)
 found:=false
 for _,record:=range h.Records{
  if record.Target=="local"&&record.Object==req.Key&&record.ArchivePath==dest&&record.SHA256==req.SHA256&&record.Bytes==req.Bytes{found=true;break}
 }
 if !found{return errBackupDeleteChanged}
 real,e:=filepath.EvalSymlinks(c.LocalDir);if e!=nil||real!=filepath.Clean(c.LocalDir){return errBackupDeleteChanged}
 dataRoot,e:=filepath.EvalSymlinks(root);if e!=nil{return e}
 if real==dataRoot{return errBackupDeleteChanged}
 for _,part:=range []string{"immutable","manifests",".restore-staging",".restore-previous",".runtime-config"}{
  if promotionPathInside(filepath.Join(dataRoot,part),real){return errBackupDeleteChanged}
 }
 before,e:=os.Lstat(dest);if errors.Is(e,os.ErrNotExist){return errBackupDeleteMissing};if e!=nil{return e}
 if !before.Mode().IsRegular()||before.Size()!=req.Bytes{return errBackupDeleteChanged}
 digest,e:=fileSHA256(ctx,dest);if e!=nil{return e};if digest!=req.SHA256{return errBackupDeleteChanged}
 after,e:=os.Lstat(dest);if e!=nil||!os.SameFile(before,after)||before.Size()!=after.Size()||!before.ModTime().Equal(after.ModTime())||!after.Mode().IsRegular(){return errBackupDeleteChanged}
 if e=ctx.Err();e!=nil{return e}
 if e=os.Remove(dest);e!=nil{return e}
 return syncBootstrapDir(c.LocalDir)
}
func(s *Server) deleteBackup(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"EMBED_READ_ONLY");return}
 var req backupDeleteRequest
 if decode(w,r,&req)!=nil||req.Ack!="delete-backup"||len(req.Key)>1024||req.Target!="s3"&&req.Target!="local"{fail(w,400,"INVALID_BACKUP_REQUEST");return}
 if !s.backups.tryAcquire(backupOperationDelete){fail(w,409,"BACKUP_BUSY");return};defer s.backups.release()
 // Configuration commits use the same backup admission gate. Snapshot
 // the target after acquiring it; never delete against stale UI settings.
 c:=s.opt.Backup
 if req.Target!=c.Target||req.TargetID!=backupDeleteTargetID(c)||s.activationBlocked(){fail(w,409,"BACKUP_DELETE_CHANGED");return}
 if e:=c.Validate();e!=nil{fail(w,409,"BACKUP_NOT_CONFIGURED");return}
 h,e:=loadDeleteHistory(s.store.Root);if e!=nil{fail(w,409,"BACKUP_HISTORY_INVALID");return}
 if e=http.NewResponseController(w).SetWriteDeadline(time.Time{});e!=nil&&!errors.Is(e,http.ErrNotSupported){fail(w,500,"BACKUP_DELETE_FAILED");return}
 ctx,cancel:=context.WithTimeout(r.Context(),5*time.Minute);defer cancel()
 if req.Target=="s3"{e=deleteCloudBackup(ctx,c,req)}else{e=deleteLocalBackup(ctx,c,s.store.Root,req,h)}
 if e!=nil{
  switch{case errors.Is(e,errBackupDeleteChanged):fail(w,409,"BACKUP_DELETE_CHANGED")
  case errors.Is(e,errBackupDeleteMissing):fail(w,404,"BACKUP_DELETE_MISSING")
  case errors.Is(e,errBackupDeleteDenied):fail(w,403,"BACKUP_DELETE_DENIED")
  default:fail(w,502,"BACKUP_DELETE_UNCONFIRMED")}
  return
 }
 // History is not a cloud inventory. Remove only the matching local
 // record after storage confirms deletion; preserve the rest.
 kept:=make([]BackupRecord,0,len(h.Records))
 for _,record:=range h.Records{
  if record.Target==req.Target&&record.Object==req.Key{continue}
  kept=append(kept,record)
 }
 warning:=""
 if len(kept)!=len(h.Records){h.Records=kept;if e=durableJSON(filepath.Join(s.store.Root,backupHistoryFile),h);e!=nil{warning="BACKUP_HISTORY_UPDATE_FAILED"}}
 writeJSON(w,200,map[string]any{"deleted":true,"key":req.Key,"history_warning":warning})
}
