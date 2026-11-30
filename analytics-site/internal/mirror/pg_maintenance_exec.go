package mirror

import (
 "context"
 "encoding/json"
 "errors"
 "time"

 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgconn"
 "github.com/jackc/pgx/v5/pgconn/ctxwatch"
)

func readPGMaintenanceTarget(ctx context.Context,conn *pgx.Conn)(v pgMaintenanceTarget,e error){
 // Ordinary logs table only; partitioned/shared/system relations are not
 // covered by the verified maintenance script.
 e=conn.QueryRow(ctx,`SELECT current_database(),COALESCE(inet_server_addr()::text,'local'),
 d.oid::text,c.oid::text,extract(epoch FROM pg_postmaster_start_time())::text,
 COALESCE(inet_server_port(),0),current_setting('server_version_num')::int,NOT pg_is_in_recovery(),
 EXISTS(SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='request_id' AND NOT a.attisdropped)
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_database d ON d.datname=current_database()
 WHERE n.nspname='public' AND c.relname='logs' AND c.relkind='r' AND NOT c.relisshared`).Scan(&v.Database,&v.Address,&v.DatabaseOID,&v.LogsOID,&v.PostmasterStarted,&v.Port,&v.Version,&v.Primary,&v.RequestID)
 if e!=nil||!v.Primary||v.Version<150000||!v.RequestID{return pgMaintenanceTarget{},errors.New("PG_MAINTENANCE_TARGET_INVALID")}
 return v,nil
}
// pgMaintenanceEndpoint is the target shown to the operator. It always comes
// from the configured source DSN; the request cannot name another server.
type pgMaintenanceEndpoint struct{
 Host string `json:"host"`
 Port int `json:"port"`
 Database string `json:"database"`
}
func readPGMaintenanceEndpoint(source Source)(pgMaintenanceEndpoint,error){
 cfg,e:=pgx.ParseConfig(source.DSN)
 if e!=nil{return pgMaintenanceEndpoint{},errors.New("PG_MAINTENANCE_TARGET_INVALID")}
 // A multi-host DSN could fail over to a different server between the
 // read-only probe and the maintenance login.
 for _,f:=range cfg.Fallbacks{if f.Host!=cfg.Host||f.Port!=cfg.Port{return pgMaintenanceEndpoint{},errors.New("PG_MAINTENANCE_MULTIPLE_TARGETS")}}
 return pgMaintenanceEndpoint{Host:cfg.Host,Port:int(cfg.Port),Database:cfg.Database},nil
}
// Verify on the read-only source connection before the hold is recorded, so a
// wrong or unsupported target is rejected without a maintenance login.
func probePGMaintenanceSource(ctx context.Context,source Source, action string, previousAnalyze *pgMaintenanceRecord)(pgMaintenanceTarget,error){
 c,e:=source.connect(ctx)
 if e!=nil{return pgMaintenanceTarget{},errors.New("PG_MAINTENANCE_SOURCE_UNAVAILABLE")}
 defer closePGMaintenanceConn(c)
 if _,e=c.Exec(ctx,"SET search_path=pg_catalog");e!=nil{return pgMaintenanceTarget{},errors.New("PG_MAINTENANCE_TARGET_INVALID")}
 if e=pgMaintenanceDirectBackend(ctx,c);e!=nil{return pgMaintenanceTarget{},e}
 target,e:=readPGMaintenanceTarget(ctx,c)
 if e!=nil||action==""{return target,e}
 // 每次确认执行均读取新鲜统计，不能用 UI 或 30 秒缓存替代。
 sections:=map[string]pgHealthSection{}
 for _,q:=range pgHealthQueries{if q.name=="logs"||q.name=="settings"{sections[q.name]=queryPGHealthSection(ctx,c,q.sql)}}
 if code:=assessPGMaintenance(sections["logs"],sections["settings"],time.Now(),previousAnalyze).mayRun(action);code!=""{return target,errors.New(code)}
 return target,nil
}
// The maintenance login reuses the source DSN's host, port, database and TLS
// settings and replaces only the credentials with the fixed superuser. The
// endpoint check leaves only same-address fallbacks, which differ in TLS alone
// (sslmode=prefer), so the login connects the same way the source does.
func usesSharedPGMaintenanceCredentials(source Source) bool {
 cfg,e:=pgx.ParseConfig(source.DSN)
 return e==nil&&cfg.User==pgMaintenanceUser&&cfg.Password!=""
}

func connectPGMaintenance(ctx context.Context,source Source,body *pgMaintenanceRequest,warning *bool)(*pgx.Conn,error){
 if _,e:=readPGMaintenanceEndpoint(source);e!=nil{return nil,e}
 cfg,e:=pgx.ParseConfig(source.DSN);if e!=nil{return nil,errors.New("PG_MAINTENANCE_TARGET_INVALID")}
 password:=body.Password
 if cfg.User==pgMaintenanceUser&&cfg.Password!=""{password=cfg.Password}
 cfg.User=pgMaintenanceUser;cfg.Password=password;cfg.ConnectTimeout=5*time.Second
 body.Password=""
 cfg.OnNotice=func(_ *pgconn.PgConn,n *pgconn.Notice){if n.Severity=="WARNING"||n.SeverityUnlocalized=="WARNING"{*warning=true}}
 cfg.BuildContextWatcherHandler=func(c *pgconn.PgConn) ctxwatch.Handler{return &pgconn.CancelRequestContextWatcherHandler{Conn:c,CancelRequestDelay:0,DeadlineDelay:2*time.Second}}
 cfg.RuntimeParams=map[string]string{"application_name":pgMaintenanceApp,"default_transaction_read_only":"on","statement_timeout":"5000","lock_timeout":"750","search_path":"pg_catalog","client_min_messages":"warning"}
 conn,e:=pgx.ConnectConfig(ctx,cfg)
 if e!=nil{return nil,errors.New("PG_MAINTENANCE_LOGIN_FAILED")}
 return conn,nil
}
func closePGMaintenanceConn(c *pgx.Conn){
 ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel()
 _=c.Close(ctx)
}
func pgMaintenanceDirectBackend(ctx context.Context,c *pgx.Conn)error{
 var pid int64
 if e:=c.QueryRow(ctx,"SELECT pg_backend_pid()::bigint").Scan(&pid);e!=nil||pid!=int64(c.PgConn().PID()){return errors.New("PG_MAINTENANCE_DIRECT_CONNECTION_REQUIRED")}
 return nil
}
func pgMaintenanceRoleAllowed(ctx context.Context,c *pgx.Conn,version int)error{
 if e:=pgMaintenanceDirectBackend(ctx,c);e!=nil{return e}
 var identity,visibility,allowed,canInspect bool
 e:=c.QueryRow(ctx,`SELECT current_user=session_user AND current_user::text=$1,
 pg_has_role(current_user,'pg_read_all_stats','USAGE'),
 (pg_has_role(current_user,t.relowner,'USAGE') OR pg_has_role(current_user,d.datdba,'USAGE')),
 (has_column_privilege(t.oid,'request_id','SELECT') AND NOT row_security_active(t.oid))
 FROM pg_class t JOIN pg_namespace n ON n.oid=t.relnamespace JOIN pg_database d ON d.datname=current_database()
 WHERE n.nspname='public' AND t.relname='logs'`,pgMaintenanceUser).Scan(&identity,&visibility,&allowed,&canInspect)
 if e!=nil||!identity||!visibility||!canInspect{return errors.New("PG_MAINTENANCE_ROLE_INSUFFICIENT")}
 if !allowed&&version>=170000{
  if e=c.QueryRow(ctx,"SELECT has_table_privilege('public.logs','MAINTAIN')").Scan(&allowed);e!=nil{return errors.New("PG_MAINTENANCE_ROLE_INSUFFICIENT")}
 }
 if !allowed{return errors.New("PG_MAINTENANCE_ROLE_INSUFFICIENT")}
 return nil
}
// Normal business reads and writes are compatible with SHARE UPDATE
// EXCLUSIVE. Only conflicting locks on this table (including queued DDL)
// are admission blockers; other-table autovacuum is not a blocker.
func pgMaintenanceQuiet(ctx context.Context,c *pgx.Conn)error{
 var quiet bool
 e:=c.QueryRow(ctx,`SELECT pg_has_role(current_user,'pg_read_all_stats','USAGE') AND
 NOT EXISTS(SELECT 1 FROM pg_locks
  WHERE pid IS DISTINCT FROM pg_backend_pid()
    AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
    AND relation=to_regclass('public.logs')
    AND mode IN ('ShareUpdateExclusiveLock','ShareLock','ShareRowExclusiveLock','ExclusiveLock','AccessExclusiveLock'))`).Scan(&quiet)
 if e!=nil||!quiet{return errors.New("PG_MAINTENANCE_NOT_QUIET")}
 return nil
}
func pgMaintenanceLogs(ctx context.Context,c *pgx.Conn)(json.RawMessage,error){
 for _,q:=range pgHealthQueries{if q.name=="logs"{
  section:=queryPGHealthSection(ctx,c,q.sql)
  if section.OK&&string(section.Data)!="null"{return section.Data,nil}
 }}
 return nil,errors.New("PG_MAINTENANCE_VERIFY_FAILED")
}
func(s *Server) executePGMaintenance(ctx context.Context,body *pgMaintenanceRequest)(result error){
 m:=s.pgMaint
 // Recheck the read-only target after asynchronous admission; never
 // replace the recorded identity if the endpoint was redirected meanwhile.
 probeCtx,done:=context.WithTimeout(ctx,8*time.Second)
 target,e:=probePGMaintenanceSource(probeCtx,s.opt.Source,"",nil)
 done()
 if e!=nil{return e}
 m.mu.Lock()
 recorded:=m.ledger.Records[0].TargetFingerprint
 m.mu.Unlock()
 if recorded!=target.fingerprint(){return errors.New("PG_MAINTENANCE_SOURCE_CHANGED")}
 if e=m.phase("authorization");e!=nil{return e}
 loginCtx,done:=context.WithTimeout(ctx,8*time.Second)
 warning:=false
 monitorBody:=*body
 defer func(){monitorBody.Password=""}()
 c,e:=connectPGMaintenance(loginCtx,s.opt.Source,body,&warning)
 done()
 // Do not retain the submitted secret in the request/audit/job state.
 action:=body.Action;body.Password=""
 if e!=nil{return e}
 // Close the maintenance connection before verifying backend disappearance.
 defer closePGMaintenanceConn(c)
 // The superuser session must land on the same backend generation, database
 // and logs table that the read-only probe verified.
 current,e:=readPGMaintenanceTarget(ctx,c)
 if e!=nil||current!=target{return errors.New("PG_MAINTENANCE_SOURCE_CHANGED")}
 if e=pgMaintenanceRoleAllowed(ctx,c,target.Version);e!=nil{return e}
 var locked bool
 if e=c.QueryRow(ctx,"SELECT pg_try_advisory_lock($1)",int64(761955330078911124)).Scan(&locked);e!=nil||!locked{return errors.New("PG_MAINTENANCE_LOCK_BUSY")}
 if e=pgMaintenanceQuiet(ctx,c);e!=nil{return e}
 // A second, read-only session is used only for catalog monitoring. It
 // cannot execute arbitrary SQL and is verified against the exact backend.
 monitorWarning:=false
 monitorCtx,done:=context.WithTimeout(ctx,8*time.Second)
 monitor,e:=connectPGMaintenance(monitorCtx,s.opt.Source,&monitorBody,&monitorWarning);done()
 if e!=nil{return errors.New("PG_MAINTENANCE_MONITOR_LOST")}
 defer closePGMaintenanceConn(monitor)
 observed,e:=readPGMaintenanceTarget(ctx,monitor)
 if e!=nil||observed!=target||pgMaintenanceRoleAllowed(ctx,monitor,target.Version)!=nil{return errors.New("PG_MAINTENANCE_MONITOR_LOST")}
 pid:=int32(c.PgConn().PID())
 var backendStart string
 if e=c.QueryRow(ctx,"SELECT backend_start::text FROM pg_stat_activity WHERE pid=pg_backend_pid()").Scan(&backendStart);e!=nil{return errors.New("PG_MAINTENANCE_MONITOR_LOST")}
 // Confirm monitoring works before any maintenance write statement.
 initial,e:=readPGOnlineProgress(ctx,monitor,pid,backendStart)
 if e!=nil||!initial.BackendPresent{return errors.New("PG_MAINTENANCE_MONITOR_LOST")}
 parent:=ctx
 work,cancelWork:=context.WithCancel(parent)
 monitorDone:=make(chan string,1)
 go s.monitorPGOnline(work,monitor,pid,backendStart,cancelWork,monitorDone)
 defer func(){
  cancelWork()
  reason:=<-monitorDone
  closePGMaintenanceConn(c)
  if reason!=""&&result!=nil{result=errors.New(reason)}
  if result!=nil&&parent.Err()==nil&&confirmPGMaintenanceExit(monitor,pid,backendStart){result=&pgMaintenanceExitedError{result}}
 }()
 ctx=work
 before,e:=pgMaintenanceLogs(ctx,c);if e!=nil{return e}
 if e=m.update(func(r *pgMaintenanceRecord){r.Before=before;r.Phase="preflight_complete"});e!=nil{return e}
 commands:=pgMaintenanceCommands(action)
 if len(commands)==0{return errors.New("INVALID_PG_MAINTENANCE_REQUEST")}
 for _,phase:=range commands{
  if ctx.Err()!=nil{return errors.New("PG_MAINTENANCE_CANCELED")}
  // Recheck on the SAME backend before every allowed operation. Never
  // reconnect after a lost session or try another server.
  current,e=readPGMaintenanceTarget(ctx,c)
  if e!=nil||current!=target{return errors.New("PG_MAINTENANCE_SOURCE_CHANGED")}
  if e=pgMaintenanceRoleAllowed(ctx,c,target.Version);e!=nil{return e}
  if e=pgMaintenanceQuiet(ctx,c);e!=nil{return e}
  if e=m.phase(phase);e!=nil{return e}
  if _,e=c.Exec(ctx,"SET default_transaction_read_only = off");e!=nil{return errors.New("PG_MAINTENANCE_WRITE_SESSION_FAILED")}
  sql:=pgMaintenanceSQL(phase)
  warning=false
  for _,statement:=range sql{
   if ctx.Err()!=nil{return errors.New("PG_MAINTENANCE_CANCELED")}
   if _,e=c.Exec(ctx,statement);e!=nil||warning{
    if phase=="vacuum"{return errors.New("PG_MAINTENANCE_VACUUM_UNCONFIRMED")}
    return errors.New("PG_MAINTENANCE_ANALYZE_UNCONFIRMED")
   }
  }
  if e=m.update(func(r *pgMaintenanceRecord){if phase=="vacuum"{r.VacuumComplete=true}else{r.AnalyzeComplete=true}});e!=nil{return e}
  if _,e=c.Exec(ctx,"SET statement_timeout = '5000ms'");e!=nil{return errors.New("PG_MAINTENANCE_VERIFY_FAILED")}
  if _,e=c.Exec(ctx,"SET default_transaction_read_only = on");e!=nil{return errors.New("PG_MAINTENANCE_VERIFY_FAILED")}
 }
 if e=m.phase("verify");e!=nil{return e}
 after,e:=pgMaintenanceLogs(ctx,c);if e!=nil{return e}
 if e=m.update(func(r *pgMaintenanceRecord){r.After=after});e!=nil{return e}
 if action!="vacuum"{
  var v struct{RequestIDStats *bool `json:"request_id_stats"`}
  if json.Unmarshal(after,&v)!=nil||v.RequestIDStats==nil||!*v.RequestIDStats{return errors.New("PG_MAINTENANCE_VERIFY_FAILED")}
 }
 return nil
}
