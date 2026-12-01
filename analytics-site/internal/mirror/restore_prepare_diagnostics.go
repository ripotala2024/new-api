package mirror

import (
 "errors"
 "fmt"
 "strings"
 "time"
)

var errRestoreAnchorMissing=errors.New("no certified restore anchor")
var errRestoreAnchorMismatch=errors.New("target anchor missing or mismatched")
var errRestoreTargetConnection=errors.New("target connection failed")

type restorePrepareFailure struct{
 stage,kind,day string
 bucket,parts int
 anchorID,anchorCreatedAt,targetCreatedAt int64
 mismatchFields []string
 cause error
}
func(e *restorePrepareFailure) Error()string{return e.stage+": "+e.cause.Error()}
func(e *restorePrepareFailure) Unwrap()error{return e.cause}

// Only known categories and internally selected kind/day/bucket are emitted.
// Do not echo DuckDB/PG messages; they can contain row values and credentials.
func restorePrepareDiagnostic(err error,phase string)(string,string){
 code:=queryError(err)
 var detail *restorePrepareFailure
 if errors.As(err,&detail){phase=detail.stage;err=detail.cause;code=queryError(err)}
 if phase=="engine"||phase=="engine_wait"{phase="restore_anchor_open"}
 switch{
 case errors.Is(err,errRestoreAnchorMissing):code="RESTORE_ANCHOR_MISSING"
 case errors.Is(err,errRestoreAnchorMismatch):code="RESTORE_ANCHOR_MISMATCH"
 case errors.Is(err,errRestoreTargetConnection):code="RESTORE_TARGET_CONNECTION_FAILED"
 case errors.Is(err,errSourceStatementTimeout),errors.Is(err,errSourceReadDeadline):code="RESTORE_PG_TIMEOUT"
 case errors.Is(err,errSourceLockTimeout):code="RESTORE_PG_LOCK_TIMEOUT"
 }
 if code=="QUERY_EXECUTION_FAILED"{
  raw:=strings.ToLower(err.Error())
  switch{
  case strings.Contains(raw,"binder error")||strings.Contains(raw,"referenced column")||strings.Contains(raw,"column")&&strings.Contains(raw,"not found"):code="RESTORE_SCHEMA_MISMATCH"
  case strings.Contains(raw,"scan error")||strings.Contains(raw,"conversion error")||strings.Contains(raw,"cannot cast"):code="RESTORE_COLUMN_DECODE_FAILED"
  case strings.Contains(raw,"parquet")&&(strings.Contains(raw,"invalid")||strings.Contains(raw,"corrupt")||strings.Contains(raw,"failed")||strings.Contains(raw,"could not")):code="RESTORE_PARQUET_READ_FAILED"
  case strings.Contains(raw,"permission denied")||strings.Contains(raw,"read-only file system"):code="RESTORE_STORAGE_PERMISSION"
  case strings.Contains(raw,"out of memory")||strings.Contains(raw,"cannot allocate memory"):code="QUERY_MEMORY_LIMIT"
  case strings.Contains(raw,"temp directory")||strings.Contains(raw,"temporary directory")||strings.Contains(raw,"spill"):code="QUERY_SPILL_LIMIT"
  case strings.Contains(raw,"i/o error")||strings.Contains(raw,"io error"):code="RESTORE_STORAGE_IO_FAILED"
  default:
   switch phase{
   case "restore_inventory":code="RESTORE_SOURCE_INVENTORY_FAILED"
   case "restore_retention":code="RESTORE_RETENTION_QUERY_FAILED"
   case "restore_manifest","restore_bind":code="RESTORE_MANIFEST_OR_BINDING_FAILED"
   case "restore_anchor_open":code="RESTORE_ENGINE_OPEN_FAILED"
   case "restore_anchor":code="RESTORE_ANCHOR_QUERY_FAILED"
   case "restore_target_anchor":code="RESTORE_TARGET_ANCHOR_QUERY_FAILED"
   case "restore_tail":code="RESTORE_TAIL_PROBE_FAILED"
   case "restore_publish":code="RESTORE_PUBLISH_FAILED"
   }
  }
 }
 // phases are internal fixed constants, never arbitrary input.
 switch phase{case "waiting","cache","restore_inventory","restore_retention","restore_overlap","restore_manifest","restore_bind","restore_anchor_open","restore_anchor","restore_target_anchor","restore_tail","restore_publish":default:phase="restore_prepare"}
 message:=phase
 if detail!=nil&&kindValid(detail.kind){message+=" / "+detail.kind}
 if detail!=nil&&len(detail.day)==10{if _,e:=time.Parse("2006-01-02",detail.day);e==nil{message+=" / "+detail.day}}
 if detail!=nil&&detail.parts>0{message+=fmt.Sprintf(" / bucket %d/%d",detail.bucket+1,detail.parts)}
 if detail!=nil&&phase=="restore_target_anchor"{
  if detail.anchorID>0{message+=fmt.Sprintf(" / id=%d",detail.anchorID)}
  if detail.anchorCreatedAt>0{message+=" / expected_created_at="+time.Unix(detail.anchorCreatedAt,0).In(tz).Format(time.RFC3339)}
  if detail.targetCreatedAt>0&&detail.targetCreatedAt!=detail.anchorCreatedAt{message+=" / target_created_at="+time.Unix(detail.targetCreatedAt,0).In(tz).Format(time.RFC3339)}
  fields:=[]string{}
  for _,name:=range detail.mismatchFields{
   switch name{case "id_not_found","id","created_at","source_id","site","request_id":fields=append(fields,name)}
  }
  if len(fields)>0{message+=" / mismatch="+strings.Join(fields,",")}
 }
 return code,message
}
