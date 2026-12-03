// P1 offline physical experiment: bounded authoritative change batches, narrow
// facts and immutable Parquet day versions. Not a PG connector, online writer,
// complete metric implementation or production I/O guarantee.
package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

const factColumns = "site, source_id, log_id, created_at, business_day, log_type, request_id, user_id, token_id, group_name, model_name, channel_id, quota, prompt_tokens, completion_tokens, cache_tokens, cache_creation_tokens"
const factSchema = "site VARCHAR NOT NULL, source_id BIGINT NOT NULL, log_id BIGINT NOT NULL, created_at BIGINT NOT NULL, business_day VARCHAR NOT NULL, log_type INTEGER NOT NULL, request_id VARCHAR NOT NULL, user_id BIGINT NOT NULL, token_id BIGINT NOT NULL, group_name VARCHAR NOT NULL, model_name VARCHAR NOT NULL, channel_id BIGINT NOT NULL, quota BIGINT NOT NULL, prompt_tokens BIGINT NOT NULL, completion_tokens BIGINT NOT NULL, cache_tokens BIGINT NOT NULL, cache_creation_tokens BIGINT NOT NULL"
var candidateID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")

// Fact deliberately excludes wide log content and credentials. It only covers
// ranking type 2/5 fixtures, not yet the complete production fact contract.
type Fact struct {
	Site string
	SourceID, LogID, CreatedAt int64
	Type int
	RequestID string
	UserID, TokenID int64
	GroupName, ModelName string
	ChannelID, Quota, PromptTokens, CompletionTokens, CacheTokens, CacheCreationTokens int64
}

type DeltaReport struct {
	ChangedRows int64
	DirtyDays []string
	ReusedFiles int
	WrittenFiles int
	WrittenRows int64
	KeyLookupFiles int
	NoChanges bool
}

func (f Fact) normalized(localSite string, tz *time.Location) (Fact,string,error) {
	f.Site = strings.TrimSpace(f.Site)
	if f.LogID<=0 || f.SourceID<0 || f.CreatedAt<=0 || (f.Type!=2 && f.Type!=5) {
		return f,"",errors.New("invalid narrow fact")
	}
	if f.SourceID==0 {
		f.SourceID=f.LogID
		if f.Site=="" { f.Site=localSite }
	}
	if f.Site=="" {return f,"",errors.New("archive source site missing")}
	f.RequestID=strings.TrimSpace(f.RequestID)
	if f.PromptTokens<0 || f.CompletionTokens<0 || f.CacheTokens<0 || f.CacheCreationTokens<0 {return f,"",errors.New("negative token count")}
	return f,time.Unix(f.CreatedAt,0).In(tz).Format("2006-01-02"),nil
}

func configureDB(ctx context.Context, root string, memoryMB int)(*sql.DB,error) {
	if memoryMB<128 || memoryMB>500 {return nil,errors.New("memory budget outside P1")}
	spill:=filepath.Join(root,"spill")
	if err:=os.MkdirAll(spill,0700);err!=nil{return nil,err}
	db,err:=sql.Open("duckdb","");if err!=nil{return nil,err}
	db.SetMaxOpenConns(1);db.SetMaxIdleConns(1)
	for _,q:=range []string{"SET threads=1",fmt.Sprintf("SET memory_limit='%dMB'",memoryMB),"SET temp_directory="+literal(spill),"SET max_temp_directory_size='256MB'","SET autoinstall_known_extensions=false","SET autoload_known_extensions=false"} {
		if _,err=db.ExecContext(ctx,q);err!=nil{db.Close();return nil,err}
	}
	return db,nil
}

func count(ctx context.Context, db *sql.DB, query string)(int64,error){
	var n int64
	err:=db.QueryRowContext(ctx,query).Scan(&n)
	return n,err
}

// BuildDelta creates a candidate, never switches CURRENT. root is an isolated
// local fixture directory owned by one caller; input is an authoritative batch
// with at most one row version per event. Deletions and source-version conflict
// resolution are not implemented. Key discovery currently scans old Parquet
// files with a narrow join, so it is not the production latency strategy.
func BuildDelta(ctx context.Context, root,id,localSite string, changes []Fact,memoryMB int)(snapshot.Manifest,DeltaReport,error){
	var report DeltaReport
	var empty snapshot.Manifest
	if !filepath.IsAbs(root) || filepath.Clean(root)!=root || !candidateID.MatchString(id) || strings.TrimSpace(localSite)=="" || len(changes)==0 || len(changes)>1000 {
		return empty,report,errors.New("invalid offline candidate arguments or batch size")
	}
	localSite=strings.TrimSpace(localSite)
	var prior snapshot.Manifest
	if _,err:=os.Stat(filepath.Join(root,"CURRENT"));err==nil{
		prior,err=snapshot.Load(root);if err!=nil{return empty,report,err}
		if prior.ID==id{return empty,report,errors.New("candidate ID already active")}
	}else if !errors.Is(err,os.ErrNotExist){return empty,report,err}
	tz,err:=time.LoadLocation("Asia/Shanghai");if err!=nil{return empty,report,err}
	db,err:=configureDB(ctx,root,memoryMB);if err!=nil{return empty,report,err};defer db.Close()
	if _,err=db.ExecContext(ctx,"CREATE TEMP TABLE incoming ("+factSchema+", PRIMARY KEY(site,source_id))");err!=nil{return empty,report,err}
	checkpoint:=prior.Checkpoint
	for _,input:=range changes{
		f,day,e:=input.normalized(localSite,tz);if e!=nil{return empty,report,e}
		_,e=db.ExecContext(ctx,"INSERT INTO incoming VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",f.Site,f.SourceID,f.LogID,f.CreatedAt,day,f.Type,f.RequestID,f.UserID,f.TokenID,f.GroupName,f.ModelName,f.ChannelID,f.Quota,f.PromptTokens,f.CompletionTokens,f.CacheTokens,f.CacheCreationTokens)
		if e!=nil{return empty,report,e}
		if f.CreatedAt>checkpoint.CreatedAt || (f.CreatedAt==checkpoint.CreatedAt && f.LogID>checkpoint.LogID){checkpoint=snapshot.Checkpoint{CreatedAt:f.CreatedAt,LogID:f.LogID}}
	}
	if _,err=db.ExecContext(ctx,"CREATE TEMP TABLE old_selected ("+factSchema+")");err!=nil{return empty,report,err}
	oldByDay:=map[string]snapshot.File{}
	for _,file:=range prior.Files{
		day:=strings.TrimSuffix(filepath.Base(file.Path),".parquet")
		if _,e:=time.Parse("2006-01-02",day);e!=nil{return empty,report,errors.New("prior is not a P1 day partition")}
		if _,ok:=oldByDay[day];ok{return empty,report,errors.New("duplicate prior day partition")}
		oldByDay[day]=file
		oldPath:=literal(filepath.Join(root,file.Path))
		// Preserve only matched old events. DuckDB projects and filters the
		// read; the old history is never copied to a Go heap slice.
		q:="INSERT INTO old_selected SELECT p.* FROM read_parquet("+oldPath+") p WHERE EXISTS (SELECT 1 FROM incoming i WHERE i.site=p.site AND i.source_id=p.source_id)"
		if _,err=db.ExecContext(ctx,q);err!=nil{return empty,report,err}
		report.KeyLookupFiles++
	}
	n,err:=count(ctx,db,"SELECT count(*) FROM (SELECT site,source_id FROM old_selected GROUP BY site,source_id HAVING count(*)>1)");if err!=nil{return empty,report,err};if n!=0{return empty,report,errors.New("duplicate existing event identity")}
	if _,err=db.ExecContext(ctx,"CREATE TEMP TABLE changed AS SELECT * FROM incoming EXCEPT SELECT * FROM old_selected");err!=nil{return empty,report,err}
	report.ChangedRows,err=count(ctx,db,"SELECT count(*) FROM changed");if err!=nil{return empty,report,err}
	if report.ChangedRows==0 {
		report.NoChanges=true;report.ReusedFiles=len(prior.Files)
		return prior,report,nil
	}
	rows,err:=db.QueryContext(ctx,"SELECT DISTINCT business_day FROM changed UNION SELECT DISTINCT o.business_day FROM old_selected o JOIN changed c ON o.site=c.site AND o.source_id=c.source_id ORDER BY business_day");if err!=nil{return empty,report,err}
	for rows.Next(){var day string;if err=rows.Scan(&day);err!=nil{rows.Close();return empty,report,err};report.DirtyDays=append(report.DirtyDays,day)}
	err=rows.Err();rows.Close();if err!=nil{return empty,report,err}
	outDir:=filepath.Join(root,"immutable",id)
	if err=os.MkdirAll(filepath.Dir(outDir),0700);err!=nil{return empty,report,err}
	if err=os.Mkdir(outDir,0700);err!=nil{return empty,report,err}
	success:=false
	defer func(){if !success{_ = os.RemoveAll(outDir)}}()
	m:=snapshot.Manifest{ID:id,Parent:prior.ID,SchemaVersion:1,RuleVersion:"ranking-v1",Timezone:"Asia/Shanghai",Checkpoint:checkpoint}
	for _,day:=range report.DirtyDays{
		if _,e:=time.Parse("2006-01-02",day);e!=nil{return empty,report,e}
		q:="SELECT "+factColumns+" FROM changed WHERE business_day="+literal(day)
		if old,ok:=oldByDay[day];ok{
			q="SELECT p.* FROM read_parquet("+literal(filepath.Join(root,old.Path))+") p WHERE NOT EXISTS (SELECT 1 FROM changed c WHERE c.site=p.site AND c.source_id=p.source_id) UNION ALL "+q
			delete(oldByDay,day)
		}
		if _,err=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE candidate_day AS "+q);err!=nil{return empty,report,err}
		n,err=count(ctx,db,"SELECT count(*) FROM candidate_day");if err!=nil{return empty,report,err}
		if n==0 {continue}
		bad,e:=count(ctx,db,"SELECT count(*) FROM (SELECT site,source_id FROM candidate_day GROUP BY site,source_id HAVING count(*)>1)");if e!=nil{return empty,report,e};if bad!=0{return empty,report,errors.New("candidate duplicate identity")}
		rel:=filepath.Join("immutable",id,day+".parquet")
		path:=filepath.Join(root,rel)
		copyQ:="COPY (SELECT "+factColumns+" FROM candidate_day ORDER BY created_at,log_id,site,source_id) TO "+literal(path)+" (FORMAT PARQUET, COMPRESSION ZSTD)"
		if _,err=db.ExecContext(ctx,copyQ);err!=nil{return empty,report,err}
		left:="SELECT "+factColumns+" FROM candidate_day"
		right:="SELECT "+factColumns+" FROM read_parquet("+literal(path)+")"
		diff,e:=count(ctx,db,"SELECT count(*) FROM (("+left+" EXCEPT ALL "+right+") UNION ALL ("+right+" EXCEPT ALL "+left+"))");if e!=nil{return empty,report,e};if diff!=0{return empty,report,errors.New("candidate Parquet read-back differs")}
		sum,e:=snapshot.Digest(path);if e!=nil{return empty,report,e}
		m.Files=append(m.Files,snapshot.File{Path:rel,SHA256:sum,Rows:n})
		report.WrittenFiles++;report.WrittenRows+=n
	}
	for _,file:=range oldByDay{m.Files=append(m.Files,file);report.ReusedFiles++}
	sort.Slice(m.Files,func(i,j int)bool{return m.Files[i].Path<m.Files[j].Path})
	success=true
	return m,report,nil
}

// DeltaSmoke verifies actual Parquet COW, old manifest retention, no-op
// replay and exact fixture rows. All data is synthetic, under a caller-owned
// temporary directory; no PG connection.
func DeltaSmoke(ctx context.Context,root string,memoryMB int)(DeltaReport,error){
	var report DeltaReport
	tz,err:=time.LoadLocation("Asia/Shanghai");if err!=nil{return report,err}
	day:=time.Date(2026,11,26,0,0,0,0,tz).Unix()
	a:=Fact{LogID:1,CreatedAt:day+86399,Type:5,RequestID:"r",UserID:1,ChannelID:1}
	b:=Fact{LogID:2,CreatedAt:day+86401,Type:2,RequestID:"r",Quota:10,UserID:1,ChannelID:2,CacheTokens:5}
	c:=Fact{LogID:3,CreatedAt:day+172801,Type:2,Quota:7,UserID:1}
	m,_,err:=BuildDelta(ctx,root,"s1","local",[]Fact{a,b,c},memoryMB);if err!=nil{return report,err}
	if err=snapshot.Publish(root,m);err!=nil{return report,err}
	b.Quota=15;b.CreatedAt=day+86398;b.CacheTokens=6
	candidate,report,err:=BuildDelta(ctx,root,"s2","local",[]Fact{b},memoryMB);if err!=nil{return report,err}
	if report.ChangedRows!=1||len(report.DirtyDays)!=2||report.ReusedFiles!=1||report.WrittenRows!=2||report.WrittenFiles!=1{return report,fmt.Errorf("unexpected delta report: %+v",report)}
	before,err:=snapshot.Load(root);if err!=nil||before.ID!="s1"{return report,errors.New("candidate exposed before publish")}
	if err=snapshot.Publish(root,candidate);err!=nil{return report,err}
	after,err:=snapshot.Load(root);if err!=nil||after.ID!="s2"{return report,errors.New("candidate not active")}
	db,err:=configureDB(ctx,root,memoryMB);if err!=nil{return report,err};defer db.Close()
	verify:=func(man snapshot.Manifest,expected []Fact)error{
		paths:=[]string{}
		for _,file:=range man.Files{paths=append(paths,literal(filepath.Join(root,file.Path)))}
		actual,err:=db.QueryContext(ctx,"SELECT "+factColumns+" FROM read_parquet(["+strings.Join(paths,",")+"]) ORDER BY log_id");if err!=nil{return err}
		defer actual.Close()
		i:=0
		for actual.Next(){
			if i>=len(expected){return errors.New("unexpected extra row")}
			var got Fact;var gotDay string
			if err=actual.Scan(&got.Site,&got.SourceID,&got.LogID,&got.CreatedAt,&gotDay,&got.Type,&got.RequestID,&got.UserID,&got.TokenID,&got.GroupName,&got.ModelName,&got.ChannelID,&got.Quota,&got.PromptTokens,&got.CompletionTokens,&got.CacheTokens,&got.CacheCreationTokens);err!=nil{return err}
			want,wantDay,err:=expected[i].normalized("local",tz);if err!=nil{return err}
			if got!=want||gotDay!=wantDay{return fmt.Errorf("row %d mismatch",i)}
			i++
		}
		if err=actual.Err();err!=nil{return err}
		if i!=len(expected){return errors.New("missing rows")}
		return nil
	}
	oldB:=b;oldB.Quota=10;oldB.CreatedAt=day+86401;oldB.CacheTokens=5
	if err=verify(before,[]Fact{a,oldB,c});err!=nil{return report,err}
	if err=verify(after,[]Fact{a,b,c});err!=nil{return report,err}
	if err=db.Close();err!=nil{return report,err}
	same,noop,err:=BuildDelta(ctx,root,"s3","local",[]Fact{b},memoryMB);if err!=nil{return report,err}
	if !noop.NoChanges||noop.WrittenFiles!=0||same.ID!="s2"{return report,errors.New("duplicate replay rewrites data")}
	return report,nil
}
