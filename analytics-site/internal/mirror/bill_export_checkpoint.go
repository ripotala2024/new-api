package mirror

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const billResumeVersion = 1
const maxBillResumeRestarts = 3
const billResumeWindow = 24 * time.Hour
const billResumeIndexBytes int64 = 4 << 20
const billResumeRollupBytes int64 = 128 << 20
const billResumeEntryBytes = 1 << 20

var errBillResumeCheckpoint = errors.New("BILL_CHECKPOINT_INVALID")

type billResumeEntry struct {
	Kind string
	Level int
	User, Token int64
	Name, Group, Model string
	Value AnalyticsBillModel
}
type billPublication struct {
	Artifacts []AnalyticsBillArtifact
	ExcelWarning string
}
type billResumeIndex struct {
	Version int
	Fingerprint string
	NextDate string
	Totals analyticsBillTotals
	Details []AnalyticsBillArtifact
	Rollup AnalyticsBillArtifact
	Publication *billPublication `json:",omitempty"`
}
type billResumeCheckpoint struct {
	stage, dir string
	job AnalyticsBillJob
	index billResumeIndex
	budget *analyticsBillBudget
}

func billResumeFingerprint(job AnalyticsBillJob) (string,error) {
	return exportFingerprint(struct{Version int; ID,SnapshotHash string; Scope AnalyticsBillScope}{billResumeVersion,job.ID,job.SnapshotHash,job.Scope})
}
func billResumable(job AnalyticsBillJob) bool {
	return job.ResumeVersion==billResumeVersion && job.PreviewConfirmed && job.Scope.PreviewConfirmed && validExportDigest(job.SnapshotHash)
}
func billCheckpointDate(s string)(time.Time,error){
	t,e:=time.ParseInLocation(time.DateOnly,s,tz)
	if e!=nil||t.Format(time.DateOnly)!=s{return t,errBillResumeCheckpoint}
	return t,nil
}
func billCheckpointPath(id,name string)string{
	return filepath.ToSlash(filepath.Join("exports","bills",id,name))
}
func validBillTotals(t analyticsBillTotals)bool{
	return t.Rows>=0&&t.ConsumeQuota>=0&&t.RefundQuota>=0&&t.NetQuota==t.ConsumeQuota-t.RefundQuota
}

// Each level independently covers the full bill. Validate raw integers,
// including Token totals; never reconstruct them from rounded CSV amounts.
func validateBillRollup(b billBreakdown,t analyticsBillTotals)error{
	if len(b)>maxBillBreakdownRows||!validBillTotals(t){return errBillResumeCheckpoint}
	var sums [5]AnalyticsBillModel
	for k,v:=range b{
		slot:=-1
		switch k.kind{
		case billGroupSummary:
			if k.level>=0&&k.level<=1&&k.user==0&&k.token==0&&k.name==""&&(k.level!=0||k.model==""){slot=k.level}
		case billTokenSummary:
			if k.level>=0&&k.level<=2&&(k.level>=1||k.group=="")&&(k.level>=2||k.model==""){slot=2+k.level}
		}
		if slot<0||v.Rows<=0||v.Consume<0||v.Refund<0||v.Net!=v.Consume-v.Refund{return errBillResumeCheckpoint}
		if e:=mergeBillPreviewModel(&sums[slot],v);e!=nil{return errBillResumeCheckpoint}
	}
	for _,v:=range sums{
		if v.Rows!=t.Rows||v.Consume!=t.ConsumeQuota||v.Refund!=t.RefundQuota||v.Net!=t.NetQuota||v!=sums[0]{return errBillResumeCheckpoint}
	}
	return nil
}

func(cp *billResumeCheckpoint)saveIndex()error{
	raw,e:=json.Marshal(cp.index);if e!=nil{return e}
	if int64(len(raw))>billResumeIndexBytes{return errBillResumeCheckpoint}
	path:=filepath.Join(cp.dir,".checkpoint.tmp")
	f,e:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return e}
	defer os.Remove(path);defer f.Close()
	if _,e=f.Write(raw);e!=nil{return e}
	if e=f.Sync();e!=nil{return e}
	if e=f.Close();e!=nil{return e}
	if e=os.Rename(path,filepath.Join(cp.dir,"checkpoint.json"));e!=nil{return e}
	return syncBillDir(cp.dir)
}

func(cp *billResumeCheckpoint)writeRollup(ctx context.Context,next string,b billBreakdown)(artifact AnalyticsBillArtifact,err error){
	name:="rollup-"+next+".jsonl"
	path:=filepath.Join(cp.dir,name)
	if e:=checkFree(cp.dir);e!=nil{return artifact,e}
	w,e:=newAnalyticsBillBudgetWriter(path,billResumeRollupBytes,cp.budget);if e!=nil{return artifact,e}
	ok:=false
	defer func(){if !ok{w.discard();_ = os.Remove(path)}}()
	buf:=bufio.NewWriterSize(w,64<<10)
	for k,v:=range b{
		if e:=ctx.Err();e!=nil{return artifact,e}
		raw,e:=json.Marshal(billResumeEntry{k.kind,k.level,k.user,k.token,k.name,k.group,k.model,v})
		if e!=nil{return artifact,e}
		if len(raw)>=billResumeEntryBytes{return artifact,errBillResumeCheckpoint}
		if _,e=buf.Write(raw);e!=nil{return artifact,e}
		if e=buf.WriteByte('\n');e!=nil{return artifact,e}
	}
	if e=buf.Flush();e!=nil{return artifact,e}
	size,digest,e:=w.finish();if e!=nil{return artifact,e}
	ok=true
	return AnalyticsBillArtifact{Name:name,Rows:int64(len(b)),Bytes:size,SHA256:digest},nil
}
func(cp *billResumeCheckpoint)readRollup(ctx context.Context)(billBreakdown,error){
	a:=cp.index.Rollup
	b:=make(billBreakdown)
	if a.Name==""{
		if a.Rows!=0||a.Bytes!=0||a.SHA256!=""||cp.index.Totals!=(analyticsBillTotals{}){return nil,errBillResumeCheckpoint}
		return b,nil
	}
	if a.Name!="rollup-"+cp.index.NextDate+".jsonl"||a.Rows<0||a.Rows>maxBillBreakdownRows||a.Bytes<0||a.Bytes>billResumeRollupBytes{return nil,errBillResumeCheckpoint}
	path:=filepath.Join(cp.dir,a.Name)
	if e:=cp.budget.reserve(a.Bytes);e!=nil{return nil,e}
	if e:=verifyExportRun(ctx,path,exportCheckpointNode{Rows:a.Rows,Bytes:a.Bytes,SHA256:a.SHA256});e!=nil{return nil,e}
	f,e:=os.Open(path);if e!=nil{return nil,e};defer f.Close()
	scanner:=bufio.NewScanner(f);scanner.Buffer(make([]byte,64<<10),billResumeEntryBytes)
	for scanner.Scan(){
		if e=ctx.Err();e!=nil{return nil,e}
		if len(b)>=maxBillBreakdownRows{return nil,errBillResumeCheckpoint}
		var r billResumeEntry
		if json.Unmarshal(scanner.Bytes(),&r)!=nil{return nil,errBillResumeCheckpoint}
		k:=billBreakdownKey{kind:r.Kind,level:r.Level,user:r.User,token:r.Token,name:r.Name,group:r.Group,model:r.Model}
		if _,ok:=b[k];ok{return nil,errBillResumeCheckpoint}
		b[k]=r.Value
	}
	if e=scanner.Err();e!=nil{return nil,e}
	if int64(len(b))!=a.Rows{return nil,errBillResumeCheckpoint}
	if e=validateBillRollup(b,cp.index.Totals);e!=nil{return nil,e}
	return b,nil
}

func(cp *billResumeCheckpoint)validateDetails(ctx context.Context,start,next time.Time)error{
	var rows int64
	previous:=""
	part:=0
	for _,a:=range cp.index.Details{
		if !validBillDetailArtifact(a)||a.Path!=billCheckpointPath(cp.job.ID,a.Name)||a.Rows<=0||a.Rows>analyticsBillDetailPartLimit||a.Bytes<=0{return errBillResumeCheckpoint}
		date:=a.Name[:10]
		d,e:=billCheckpointDate(date)
		if e!=nil||d.Before(start)||!d.Before(next)||date<previous{return errBillResumeCheckpoint}
		if date!=previous{part=0;previous=date}
		part++
		if a.Name!=billPartStem(date,part)+".csv"{return errBillResumeCheckpoint}
		if e=addBillPreviewInt(&rows,a.Rows);e!=nil{return errBillResumeCheckpoint}
		if e=cp.budget.reserve(a.Bytes);e!=nil{return e}
		if e=verifyExportRun(ctx,filepath.Join(cp.stage,a.Name),exportCheckpointNode{Rows:a.Rows,Bytes:a.Bytes,SHA256:a.SHA256});e!=nil{return e}
	}
	if !validBillTotals(cp.index.Totals)||rows!=cp.index.Totals.Rows{return errBillResumeCheckpoint}
	return nil
}

// Only recognized files inside this private staging tree are removed.
// Retain committed detail files and the rollup referenced by the index.
func(cp *billResumeCheckpoint)cleanUncommitted()error{
	keep:=map[string]bool{".resume":true}
	for _,a:=range cp.index.Details{keep[a.Name]=true}
	entries,e:=os.ReadDir(cp.stage);if e!=nil{return e}
	for _,entry:=range entries{
		name:=entry.Name()
		if keep[name]{continue}
		path:=filepath.Join(cp.stage,name)
		if entry.IsDir()&&isExportTempName(name,".export-runs-"){
			if e=os.RemoveAll(path);e!=nil{return e}
			continue
		}
		detail:=AnalyticsBillArtifact{ID:"detail-"+strings.TrimSuffix(name,".csv"),Kind:"detail",Name:name}
		known:=validBillDetailArtifact(detail)||name=="汇总.csv"||name=="分组汇总.csv"||name=="令牌汇总.csv"||name=="manifest.json"||name=="bill.zip"||name=="账单.xlsx"||strings.HasPrefix(name,"账单-part-")&&strings.HasSuffix(name,".xlsx")
		if !known||!entry.Type().IsRegular(){return errBillResumeCheckpoint}
		if e=os.Remove(path);e!=nil{return e}
	}
	entries,e=os.ReadDir(cp.dir);if e!=nil{return e}
	for _,entry:=range entries{
		name:=entry.Name()
		if name=="checkpoint.json"||name==cp.index.Rollup.Name{continue}
		orphan:=name==".checkpoint.tmp"
		if date,ok:=strings.CutPrefix(name,"rollup-");ok&&strings.HasSuffix(date,".jsonl"){
			_,e:=billCheckpointDate(strings.TrimSuffix(date,".jsonl"));orphan=e==nil
		}
		if !orphan||!entry.Type().IsRegular(){return errBillResumeCheckpoint}
		if e=os.Remove(filepath.Join(cp.dir,name));e!=nil{return e}
	}
	if e=syncBillDir(cp.dir);e!=nil{return e}
	return syncBillDir(cp.stage)
}

func openBillResume(ctx context.Context,stage string,job AnalyticsBillJob,start,end time.Time,budget *analyticsBillBudget,published bool)(*billResumeCheckpoint,billBreakdown,time.Time,error){
	if !billResumable(job){return nil,nil,start,errBillResumeCheckpoint}
	fingerprint,e:=billResumeFingerprint(job);if e!=nil{return nil,nil,start,e}
	dir:=filepath.Join(stage,".resume")
	if !published{
		if e=os.Mkdir(stage,0700);e!=nil&&!errors.Is(e,os.ErrExist){return nil,nil,start,e}
		if ok,e:=realExportDir(stage);e!=nil||!ok{return nil,nil,start,errBillResumeCheckpoint}
		if e=os.Mkdir(dir,0700);e!=nil&&!errors.Is(e,os.ErrExist){return nil,nil,start,e}
		if e=syncBillDir(filepath.Dir(stage));e!=nil{return nil,nil,start,e}
		if e=syncBillDir(stage);e!=nil{return nil,nil,start,e}
	}
	for _,p:=range []string{stage,dir}{
		st,e:=os.Lstat(p);if e!=nil{return nil,nil,start,e}
		if !st.IsDir()||st.Mode().Perm()&0077!=0{return nil,nil,start,errBillResumeCheckpoint}
	}
	cp:=&billResumeCheckpoint{stage:stage,dir:dir,job:job,budget:budget,index:billResumeIndex{Version:billResumeVersion,Fingerprint:fingerprint,NextDate:start.Format(time.DateOnly)}}
	e=readExportJSON(filepath.Join(dir,"checkpoint.json"),billResumeIndexBytes,&cp.index)
	fresh:=errors.Is(e,os.ErrNotExist)
	if e!=nil&&(!fresh||published){return nil,nil,start,e}
	next,e:=billCheckpointDate(cp.index.NextDate)
	if e!=nil||next.Before(start)||next.After(end)||cp.index.Version!=billResumeVersion||cp.index.Fingerprint!=fingerprint{return nil,nil,start,errBillResumeCheckpoint}
	if next.After(start)&&cp.index.Rollup.Name==""{return nil,nil,start,errBillResumeCheckpoint}
	if published&&(cp.index.Publication==nil||!next.Equal(end)){return nil,nil,start,errBillResumeCheckpoint}
	if e=budget.reserve(2*billResumeIndexBytes);e!=nil{return nil,nil,start,e}
	if e=cp.validateDetails(ctx,start,next);e!=nil{return nil,nil,start,e}
	breakdown,e:=cp.readRollup(ctx);if e!=nil{return nil,nil,start,e}
	if !published{
		if e=cp.cleanUncommitted();e!=nil{return nil,nil,start,e}
		cp.index.Publication=nil
		if fresh{if e=cp.saveIndex();e!=nil{return nil,nil,start,e}}
	}
	return cp,breakdown,next,nil
}

// Commit a complete natural day, including empty days. The previous rollup
// stays charged and intact until the new file and index are durable.
func(cp *billResumeCheckpoint)commitDay(ctx context.Context,next time.Time,totals analyticsBillTotals,details []AnalyticsBillArtifact,b billBreakdown)error{
	if e:=ctx.Err();e!=nil{return e}
	if e:=validateBillRollup(b,totals);e!=nil{return e}
	date:=next.Format(time.DateOnly)
	a,e:=cp.writeRollup(ctx,date,b);if e!=nil{return e}
	old:=cp.index.Rollup
	if e=syncBillDir(cp.stage);e!=nil{return e}
	if e=syncBillDir(cp.dir);e!=nil{return e}
	cp.index.NextDate,cp.index.Totals,cp.index.Rollup=date,totals,a
	cp.index.Details=details
	cp.index.Publication=nil
	if e=cp.saveIndex();e!=nil{return e}
	if old.Name!=""{
		if e=os.Remove(filepath.Join(cp.dir,old.Name));e!=nil{return e}
		cp.budget.release(old.Bytes)
		if e=syncBillDir(cp.dir);e!=nil{return e}
	}
	return nil
}
func(cp *billResumeCheckpoint)preparePublication(artifacts []AnalyticsBillArtifact,warning string)error{
	cp.index.Publication=&billPublication{Artifacts:artifacts,ExcelWarning:warning}
	if e:=syncBillDir(cp.stage);e!=nil{return e}
	return cp.saveIndex()
}

// Accept only a complete, durable publication receipt for this exact
// confirmed scope. Recheck every artifact digest and mandatory kind.
func(cp *billResumeCheckpoint)verifyPublication(ctx context.Context)error{
	p:=cp.index.Publication
	if p==nil{return errBillResumeCheckpoint}
	if p.ExcelWarning!=""&&p.ExcelWarning!="BILL_EXCEL_GENERATION_FAILED"{return errBillResumeCheckpoint}
	seen:=map[string]bool{}
	kinds:=map[string]int{}
	detail,excel:=0,0
	for _,a:=range p.Artifacts{
		if seen[a.ID]||a.Path!=billCheckpointPath(cp.job.ID,a.Name)||a.Bytes<=0||a.ExpiresAt<=0{return errBillResumeCheckpoint}
		seen[a.ID]=true
		kinds[a.Kind]++
		switch a.Kind{
		case "detail":
			if detail>=len(cp.index.Details)||!validBillDetailArtifact(a){return errBillResumeCheckpoint}
			expected:=cp.index.Details[detail];expected.ExpiresAt=a.ExpiresAt
			if a!=expected{return errBillResumeCheckpoint};detail++
			continue
		case "summary":if a.ID!="summary"||a.Name!="汇总.csv"{return errBillResumeCheckpoint}
		case billGroupSummary:if a.ID!=billGroupSummary||a.Name!="分组汇总.csv"{return errBillResumeCheckpoint}
		case billTokenSummary:if a.ID!=billTokenSummary||a.Name!="令牌汇总.csv"{return errBillResumeCheckpoint}
		case "manifest":if a.ID!="manifest"||a.Name!="manifest.json"{return errBillResumeCheckpoint}
		case "archive":if a.ID!="archive"||a.Name!="bill.zip"{return errBillResumeCheckpoint}
		case "excel":
			excel++
			id,name:="excel","账单.xlsx"
			if excel>1{id=fmt.Sprintf("excel-part-%03d",excel);name=fmt.Sprintf("账单-part-%03d.xlsx",excel)}
			if a.ID!=id||a.Name!=name{return errBillResumeCheckpoint}
		default:return errBillResumeCheckpoint
		}
		if e:=cp.budget.reserve(a.Bytes);e!=nil{return e}
		if e:=verifyExportRun(ctx,filepath.Join(cp.stage,a.Name),exportCheckpointNode{Bytes:a.Bytes,SHA256:a.SHA256});e!=nil{return e}
	}
	if detail!=len(cp.index.Details)||(excel==0)!=(p.ExcelWarning!=""){return errBillResumeCheckpoint}
	for _,kind:=range []string{"summary",billGroupSummary,billTokenSummary,"manifest","archive"}{if kinds[kind]!=1{return errBillResumeCheckpoint}}
 // Check that the ZIP's external manifest describes the exact confirmed
 // scope, totals and CSV membership, not merely a file of the right size.
 var manifest analyticsBillManifest
 if e:=readExportJSON(filepath.Join(cp.stage,"manifest.json"),billResumeIndexBytes,&manifest);e!=nil{return e}
 if manifest.Version!=1||manifest.JobID!=cp.job.ID||manifest.SnapshotID!=cp.job.Scope.SnapshotID||manifest.Scope!=cp.job.Scope||manifest.Totals!=cp.index.Totals{return errBillResumeCheckpoint}
 csv:=0
 for _,a:=range p.Artifacts{
  if a.Kind!="detail"&&a.Kind!="summary"&&a.Kind!=billGroupSummary&&a.Kind!=billTokenSummary{continue}
  if csv>=len(manifest.Artifacts)||manifest.Artifacts[csv]!=a{return errBillResumeCheckpoint}
  csv++
 }
 if csv!=len(manifest.Artifacts){return errBillResumeCheckpoint}
 return nil
}
