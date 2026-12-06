package mirror

import (
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "os"
 "path/filepath"
 "sort"
 "strconv"
 "strings"
 "time"
)

// The transaction journal and history serve different purposes. Keep only
// the active/awaiting-confirmation task in the durable journal. Completed
// audit entries are immutable small files, so batches never rewrite a
// growing seven-day history and polling returns only a bounded page.
const errorCleanupAuditDir="error-log-audit-v2"
const errorCleanupAuditRetention int64=7*86400
const errorCleanupAuditPageLimit=100
const errorCleanupAuditFileLimit=16*1024

type errorCleanupAuditEntry struct{
 ID,Name string
 Stamp int64
 Proof bool
}

func cleanupAuditStamp(r errorCleanupRecord)int64{
 if r.Finished>0{return r.Finished}
 return max(r.Started,r.Created)
}
func cleanupAuditEligible(r errorCleanupRecord,now int64)bool{
 if errorCleanupActive(r.State)||r.State=="ready"{return false}
 // An uncertain commit is not a confirmed zero. Keep this diagnostic
 // evidence as well as tasks that actually deleted rows.
 if r.Deleted<=0&&!r.InFlight{return false}
 stamp:=cleanupAuditStamp(r)
 return stamp>0&&stamp>=now-errorCleanupAuditRetention&&stamp<=now
}
func cleanupAuditProof(r errorCleanupRecord)bool{
 return r.State=="success"&&r.ReceiptScope==""&&!r.InFlight&&r.Count>0&&
 r.Count==r.CandidateCount&&r.Count==r.Scanned&&r.Count==r.Processed&&
 r.Count==r.Deleted&&r.Skipped==0&&validPGMaintenanceSourceID(r.PlanSHA256)
}
func(g *errorGovernance) cleanupAuditRoot()string{return filepath.Join(g.dir,errorCleanupAuditDir)}
func(g *errorGovernance) ensureCleanupAuditDir()error{
 if g.dir==""{return errors.New("missing audit directory")}
 root:=g.cleanupAuditRoot()
 if e:=os.Mkdir(root,0700);e!=nil&&!errors.Is(e,os.ErrExist){return e}
 st,e:=os.Lstat(root);if e!=nil||!st.IsDir()||st.Mode().Perm()&0077!=0{return errors.New("unsafe cleanup audit directory")}
 return nil
}
func parseCleanupAuditEntry(name string)(errorCleanupAuditEntry,bool){
 var a errorCleanupAuditEntry
 if !strings.HasSuffix(name,".json"){return a,false}
 p:=strings.Split(strings.TrimSuffix(name,".json"),"-")
 if len(p)!=2&&len(p)!=3{return a,false}
 stamp,e:=strconv.ParseInt(p[0],10,64)
 if e!=nil||stamp<=0||len(p[0])!=20||!validPGMaintenanceID(p[1])||len(p[1])!=32{return a,false}
 if len(p)==3&&p[2]!="proof"{return a,false}
 a=errorCleanupAuditEntry{ID:p[1],Name:name,Stamp:stamp,Proof:len(p)==3}
 return a,true
}
func(g *errorGovernance) loadCleanupAuditLocked(now int64)error{
 if e:=g.ensureCleanupAuditDir();e!=nil{return e}
 files,e:=os.ReadDir(g.cleanupAuditRoot());if e!=nil{return e}
 g.auditEntries=nil;g.auditIDs=map[string]bool{}
 for _,f:=range files{
  if strings.HasPrefix(f.Name(),".settings-"){continue}
  a,ok:=parseCleanupAuditEntry(f.Name());if !ok||!f.Type().IsRegular()||g.auditIDs[a.ID]{return errors.New("invalid cleanup audit entry")}
  g.auditEntries=append(g.auditEntries,a);g.auditIDs[a.ID]=true
 }
 sort.Slice(g.auditEntries,func(i,j int)bool{return g.auditEntries[i].Name>g.auditEntries[j].Name})
 return g.pruneCleanupAuditLocked(now)
}
func(g *errorGovernance) pruneCleanupAuditLocked(now int64)error{
 if len(g.auditEntries)==0{return nil}
 changed:=false
 for len(g.auditEntries)>0{
  i:=len(g.auditEntries)-1;a:=g.auditEntries[i]
  if a.Stamp>=now-errorCleanupAuditRetention{break}
  if e:=os.Remove(filepath.Join(g.cleanupAuditRoot(),a.Name));e!=nil&&!errors.Is(e,os.ErrNotExist){return e}
  delete(g.auditIDs,a.ID);g.auditEntries=g.auditEntries[:i];changed=true
 }
 if changed{d,e:=os.Open(g.cleanupAuditRoot());if e!=nil{return e};defer d.Close();return d.Sync()}
 return nil
}
func(g *errorGovernance) archiveCleanupRecordLocked(r errorCleanupRecord,now int64)error{
 if !cleanupAuditEligible(r,now){return nil}
 if !validPGMaintenanceID(r.ID)||!validPGMaintenanceSourceID(r.Source){return errors.New("invalid cleanup audit identity")}
 if g.auditIDs==nil{if e:=g.loadCleanupAuditLocked(now);e!=nil{return e}}
 if g.auditIDs[r.ID]{return nil}
 stamp:=cleanupAuditStamp(r);proof:=cleanupAuditProof(r)
 name:=fmt.Sprintf("%020d-%s",stamp,r.ID);if proof{name+="-proof"};name+=".json"
 if e:=durableJSON(filepath.Join(g.cleanupAuditRoot(),name),r);e!=nil{return e}
 a:=errorCleanupAuditEntry{ID:r.ID,Name:name,Stamp:stamp,Proof:proof}
 i:=sort.Search(len(g.auditEntries),func(i int)bool{return g.auditEntries[i].Name<=name})
 g.auditEntries=append(g.auditEntries,errorCleanupAuditEntry{})
 copy(g.auditEntries[i+1:],g.auditEntries[i:]);g.auditEntries[i]=a;g.auditIDs[a.ID]=true
 return nil
}
func(g *errorGovernance) readCleanupAuditLocked(a errorCleanupAuditEntry)(r errorCleanupRecord,err error){
 path:=filepath.Join(g.cleanupAuditRoot(),a.Name)
 st,e:=os.Lstat(path)
 if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()>errorCleanupAuditFileLimit{return r,errors.New("unsafe cleanup audit file")}
 raw,e:=readSmallBackupFile(path,errorCleanupAuditFileLimit)
 if e!=nil||json.Unmarshal(raw,&r)!=nil||r.ID!=a.ID||cleanupAuditStamp(r)!=a.Stamp||!validPGMaintenanceSourceID(r.Source)||a.Proof!=cleanupAuditProof(r){return r,errors.New("invalid cleanup audit file")}
 return r,nil
}
func(g *errorGovernance) legacyCleanupProofRecordsLocked(now int64)[]errorCleanupRecord{
 out:=append([]errorCleanupRecord(nil),g.records...)
 for _,a:=range g.auditEntries{
  if a.Stamp<now-errorCleanupAuditRetention{break}
  if a.Proof{if r,e:=g.readCleanupAuditLocked(a);e==nil{out=append(out,r)}}
 }
 return out
}
func(g *errorGovernance) cleanupAuditPageLocked(now int64,offset,limit int)([]errorCleanupRecord,int,error){
 out:=[]errorCleanupRecord{}
 if e:=g.pruneCleanupAuditLocked(now);e!=nil{return out,0,e}
 n:=len(g.auditEntries)
 for i:=min(offset,n);i<min(offset+limit,n);i++{
  r,e:=g.readCleanupAuditLocked(g.auditEntries[i]);if e!=nil{return nil,n,e}
  out=append(out,r)
 }
 return out,n,nil
}
func(s *Server) errorCleanupAuditPage(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs;if g==nil{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 offset,limit:=0,50
 var e error
 if raw:=r.URL.Query().Get("offset");raw!=""{offset,e=strconv.Atoi(raw);if e!=nil||offset<0||offset>10000000{fail(w,400,"ERROR_CLEANUP_INVALID_CONTROL");return}}
 if raw:=r.URL.Query().Get("limit");raw!=""{limit,e=strconv.Atoi(raw);if e!=nil||limit<1||limit>errorCleanupAuditPageLimit{fail(w,400,"ERROR_CLEANUP_INVALID_CONTROL");return}}
 g.mu.Lock();defer g.mu.Unlock()
 items,total,e:=g.cleanupAuditPageLocked(time.Now().Unix(),offset,limit)
 if e!=nil{fail(w,500,"ERROR_CLEANUP_AUDIT_FAILED");return}
 writeJSON(w,200,map[string]any{"items":items,"total":total,"offset":offset,"limit":limit,"retention_days":7})
}
