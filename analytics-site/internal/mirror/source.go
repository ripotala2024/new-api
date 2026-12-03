package mirror

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type tableSpec struct { Table, Stamp, Projection string; Scale int64 }

// Only fixed relations and columns. Never SELECT * or read task private_data.
// PG identifiers are constants; all boundaries are parameters.
var specs=map[string]tableSpec{
	"common":{"logs","created_at",
		"id, created_at, user_id, username, token_id, token_name, \"group\" AS group_name, model_name, channel_id, COALESCE((SELECT name FROM public.channels c WHERE c.id=t.channel_id),'') AS channel_name, type, quota, prompt_tokens, completion_tokens, use_time, frt_ms, is_stream, stream_error, ip, request_id, upstream_request_id, site, source_id, COALESCE(usage_backfill_status,'') AS usage_backfill_status, left(other,65536) AS other, left(content,8000) AS content",1},
	"login":{"login_logs","created_at","id, created_at, user_id, username, login_method, ip, left(other,16000) AS other, left(content,8000) AS content",1},
	"drawing":{"midjourneys","submit_time","id, submit_time, user_id, channel_id, COALESCE((SELECT name FROM public.channels c WHERE c.id=t.channel_id),'') AS channel_name, mj_id, action, status, quota, jsonb_build_object('code',code,'progress',progress,'start_time',start_time,'finish_time',finish_time,'state',state,'image_url',left(image_url,2048),'video_url',left(video_url,2048),'prompt',left(prompt,4000),'description',left(description,4000),'fail_reason',left(fail_reason,4000)) AS raw_detail",1000},
	"task":{"tasks","submit_time","id, submit_time, created_at, updated_at, user_id, COALESCE((SELECT username FROM public.users u WHERE u.id=t.user_id),'') AS username, channel_id, COALESCE((SELECT name FROM public.channels c WHERE c.id=t.channel_id),'') AS channel_name, task_id, platform, action, status, quota, \"group\" AS group_name, jsonb_build_object('progress',progress,'start_time',start_time,'finish_time',finish_time,'fail_reason',left(fail_reason,4000),'origin_model_name',properties->>'origin_model_name','upstream_model_name',properties->>'upstream_model_name') AS raw_detail",1},
}

type Source struct{
	DSN string
	LocalSite string
	IncludeText bool
}

type Page struct{Rows []Row; Positions []Cursor; Next Cursor; Exhausted bool; Bytes int; StopReason string}
func (s Source) connect(ctx context.Context)(*pgx.Conn,error){
	cfg,err:=pgx.ParseConfig(s.DSN)
	if err!=nil{return nil,errors.New("invalid mirror PG connection configuration")}
	cfg.ConnectTimeout=5*time.Second
	if cfg.RuntimeParams==nil{cfg.RuntimeParams=map[string]string{}}
	cfg.RuntimeParams["application_name"]="analytics-site-mirror-readonly"
	cfg.RuntimeParams["default_transaction_read_only"]="on"
	cfg.RuntimeParams["statement_timeout"]=fmt.Sprint(sourceTimeoutSeconds(ctx)*1000)
	cfg.RuntimeParams["lock_timeout"]="750"
	conn,err:=pgx.ConnectConfig(ctx,cfg)
	if err!=nil{return nil,errors.New("mirror PG connection failed")}
	return conn,nil
}

func (s Source) Inventory(ctx context.Context)(map[string]bool,error){
	conn,err:=s.connect(ctx);if err!=nil{return nil,err};defer conn.Close(context.Background())
	result:=map[string]bool{}
	for _,k:=range kinds{
		spec:=specs[k]
		var ok bool
		err=conn.QueryRow(ctx,"SELECT to_regclass($1) IS NOT NULL AND has_table_privilege(current_user, to_regclass($1), 'SELECT')","public."+spec.Table).Scan(&ok)
		if err!=nil{return nil,errors.New("mirror schema inventory failed")}
		result[k]=ok
	}
	for _,table:=range []string{"channels","users"}{
		var ok bool
		if err=conn.QueryRow(ctx,"SELECT to_regclass($1) IS NOT NULL AND has_table_privilege(current_user,to_regclass($1),'SELECT')","public."+table).Scan(&ok);err!=nil{return nil,errors.New("mirror dimension inventory failed")}
		result[table]=ok
	}
	return result,nil
}

// Pull reads a single bounded page in a short repeatable-read transaction.
// It never waits for application disk pacing while a PG transaction is open.
// cutoff is exclusive; cursor uses the native source time unit.
func(s Source) Pull(ctx context.Context,kind,mode string,after Cursor,cutoff int64,limit int)(Page,error){
	spec,ok:=specs[kind];if !ok||limit<=0||limit>MaxBatchRows{return Page{},errors.New("invalid source page")}
	stamp:=spec.Stamp
	if mode=="updated"&&kind=="task"{stamp="updated_at"}else if mode!="created"{return Page{},errors.New("unsupported cursor mode")}
	// Bound the whole page, including connection, decode and commit.
	ctx,cancel:=context.WithTimeout(ctx,time.Duration(sourceTimeoutSeconds(ctx)+10)*time.Second);defer cancel()
	conn,err:=s.connect(ctx);if err!=nil{return Page{},sourceReadFailure(ctx,"source connection",err)};defer conn.Close(context.Background())
	tx,err:=conn.BeginTx(ctx,pgx.TxOptions{IsoLevel:pgx.RepeatableRead,AccessMode:pgx.ReadOnly});if err!=nil{return Page{},sourceReadFailure(ctx,"read-only transaction begin",err)}
	defer func(){cleanup,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel();_ = tx.Rollback(cleanup)}()
	where:="(t."+stamp+",t.id) > ($1,$2) AND t."+stamp+" < $3"
	if kind=="common"{where+=" AND t.type <> 7"}
	q:=fmt.Sprintf("SELECT q.cursor_stamp,q.id,to_jsonb(q)-'cursor_stamp' FROM (SELECT t.%s AS cursor_stamp,%s FROM public.%s t WHERE %s ORDER BY t.%s,t.id LIMIT $4) q ORDER BY q.cursor_stamp,q.id",stamp,spec.Projection,spec.Table,where,stamp)
	rows,err:=tx.Query(ctx,q,after.Stamp,after.ID,cutoff,limit+1)
	if err!=nil{return Page{},sourceReadFailure(ctx,"source projection",err)}
	defer rows.Close()
	page:=Page{Next:after,Exhausted:true,StopReason:"exhausted"}
	maxBytes:=sourceBatchBytes(ctx)
	for rows.Next(){
		if len(page.Rows)>=limit{page.Exhausted=false;page.StopReason="rows";break}
		var pos Cursor;var raw []byte
		if err=rows.Scan(&pos.Stamp,&pos.ID,&raw);err!=nil{return Page{},sourceReadFailure(ctx,"source row decode",err)}
		if sourcePageExceedsBytes(page.Bytes,len(raw),maxBytes) {
			if len(page.Rows)==0{return Page{},errors.New("single source row exceeds batch byte limit")}
			page.Exhausted=false;page.StopReason="bytes";break
		}
		row,decodeErr:=decodeSourceRow(raw,kind)
		if decodeErr!=nil{return Page{},fmt.Errorf("%s source row type mismatch",kind)}
		if err=row.Normalize(kind,s.LocalSite,s.IncludeText);err!=nil{return Page{},fmt.Errorf("%s source identity/time validation failed",kind)}
		page.Rows=append(page.Rows,row);page.Positions=append(page.Positions,pos);page.Next=pos;page.Bytes+=len(raw)
	}
	// Close drains the remaining result, including the lookahead row. Inspect
	// Err AFTER Close to catch late server errors before attempting COMMIT.
	rows.Close()
	if err=rows.Err();err!=nil{return Page{},sourceReadFailure(ctx,"source read",err)}
	if err=tx.Commit(ctx);err!=nil{return Page{},sourceReadFailure(ctx,"source read transaction commit",err)}
	if page.Exhausted{page.Next=Cursor{Stamp:cutoff,ID:0}}
	return page,nil
}
func (s Source) Validate()error{
	if strings.TrimSpace(s.DSN)==""||strings.TrimSpace(s.LocalSite)==""||len(s.LocalSite)>64{return errors.New("explicit mirror DSN and stable local site required")}
	return nil
}

// Identity binds a data directory to a stable source endpoint/database and
// origin site without persisting or logging the DSN or password.
func(s Source) Identity()(string,error){
 cfg,e:=pgx.ParseConfig(s.DSN);if e!=nil{return "",errors.New("invalid source configuration")}
 value:=fmt.Sprintf("%s:%d/%s|%s",cfg.Host,cfg.Port,cfg.Database,s.LocalSite)
 h:=sha256.Sum256([]byte(value));return hex.EncodeToString(h[:]),nil
}

const defaultBulkSourceTimeoutSeconds=60
const maxBulkSourceTimeoutSeconds=120
type sourceTimeoutKey struct{}
func validBulkSourceTimeout(n int)bool{return n>=5&&n<=maxBulkSourceTimeoutSeconds}
func sourceTimeoutSeconds(ctx context.Context)int{
 if n,ok:=ctx.Value(sourceTimeoutKey{}).(int);ok&&validBulkSourceTimeout(n){return n}
 return 5
}
func bulkSourceTimeout(n int)int{if validBulkSourceTimeout(n){return n};return defaultBulkSourceTimeoutSeconds}
var errSourceStatementTimeout=errors.New("PG statement_timeout (SQLSTATE 57014)")
var errSourceLockTimeout=errors.New("PG lock unavailable/timeout (SQLSTATE 55P03)")
var errSourceReadDeadline=errors.New("PG page read deadline exceeded")
var errSourceReadRollback=errors.New("PG read-only transaction rolled back (cause not available)")
var errSourceQueryCanceled=errors.New("PG query canceled (SQLSTATE 57014)")
// Never expose DSN, source SQL, row contents or raw server error details.
func sourceReadFailure(ctx context.Context,stage string,err error)error{
 if errors.Is(ctx.Err(),context.Canceled)||errors.Is(err,context.Canceled){return context.Canceled}
 var pg *pgconn.PgError
 if errors.As(err,&pg){
  switch pg.Code{
  case "57014":
   if strings.Contains(strings.ToLower(pg.Message),"statement timeout"){return fmt.Errorf("%s: %w",stage,errSourceStatementTimeout)}
   return fmt.Errorf("%s: %w",stage,errSourceQueryCanceled)
  case "55P03":return fmt.Errorf("%s: %w",stage,errSourceLockTimeout)
  default:return fmt.Errorf("%s failed (PG SQLSTATE %s); check source schema/permissions",stage,pg.Code)
  }
 }
 if errors.Is(ctx.Err(),context.DeadlineExceeded)||errors.Is(err,context.DeadlineExceeded)||pgconn.Timeout(err){return fmt.Errorf("%s: %w",stage,errSourceReadDeadline)}
 if errors.Is(err,pgx.ErrTxCommitRollback){return fmt.Errorf("%s: %w",stage,errSourceReadRollback)}
 return fmt.Errorf("%s failed; check PG connection and schema",stage)
}
func retryableSourceRead(err error)bool{
 return errors.Is(err,errSourceStatementTimeout)||errors.Is(err,errSourceLockTimeout)||errors.Is(err,errSourceReadDeadline)||errors.Is(err,errSourceReadRollback)
}
